package creem

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"

	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
)

// verify checks a creem-signature header: the hex HMAC-SHA256 of the raw body with the webhook secret. Creem's
// signature has no timestamp.
func verify(header string, body []byte, secret string) bool {
	got, err := hex.DecodeString(strings.TrimSpace(header))
	if err != nil || len(got) == 0 || secret == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

type event struct {
	ID        string          `json:"id"`
	EventType string          `json:"eventType"`
	CreatedAt int64           `json:"created_at"` // milliseconds
	Object    json.RawMessage `json:"object"`
}

// ParseWebhook implements paymentsv1.Processor. Events billing doesn't need come back as none.
func (c *Creem) ParseWebhook(_ context.Context, in extkit.RawIn) (paymentsv1.Events, error) {
	set, err := c.settings()
	if err != nil {
		return paymentsv1.Events{}, err
	}
	if set.WebhookSecret == "" {
		return paymentsv1.Events{}, paymentsv1.ErrNotConfigured
	}
	body, err := io.ReadAll(io.LimitReader(in.Body, 1<<20))
	if err != nil {
		return paymentsv1.Events{}, err
	}
	if in.Header == nil || !verify(in.Header.Get("creem-signature"), body, set.WebhookSecret) {
		return paymentsv1.Events{}, paymentsv1.ErrBadSignature
	}
	var ev event
	if err := json.Unmarshal(body, &ev); err != nil {
		return paymentsv1.Events{}, paymentsv1.ErrBadSignature
	}
	out, err := normalize(ev)
	if err != nil || out == nil {
		return paymentsv1.Events{Events: []paymentsv1.Event{}}, err
	}
	out.ID, out.Type = ev.ID, ev.EventType
	if t := millis(ev.CreatedAt); t != nil {
		out.At = *t
	}
	return paymentsv1.Events{Events: []paymentsv1.Event{*out}}, nil
}

// normalize says what one Creem event is about; nil for events billing doesn't need.
func normalize(ev event) (*paymentsv1.Event, error) {
	switch ev.EventType {
	case "checkout.completed":
		var co checkout
		if err := json.Unmarshal(ev.Object, &co); err != nil {
			return nil, err
		}
		out := &paymentsv1.Event{Kind: paymentsv1.CheckoutCompleted, Customer: co.Customer.ID,
			Email: co.Customer.email(), Reference: co.reference()}
		switch {
		case co.Subscription.ID != "":
			out.About = paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: co.Subscription.ID}
		case co.Order != nil && co.Order.Status == "paid":
			out.About = paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: co.ID}
		default:
			return nil, nil
		}
		return out, nil

	case "subscription.active", "subscription.trialing", "subscription.paid", "subscription.update",
		"subscription.scheduled_cancel", "subscription.canceled", "subscription.expired", "subscription.past_due",
		"subscription.unpaid", "subscription.paused":
		var sub subscription
		if err := json.Unmarshal(ev.Object, &sub); err != nil {
			return nil, err
		}
		if sub.ID == "" {
			return nil, nil
		}
		kind := paymentsv1.SubscriptionChanged
		switch ev.EventType {
		case "subscription.paid":
			kind = paymentsv1.PaymentSucceeded
		case "subscription.past_due":
			kind = paymentsv1.PaymentFailed
		}
		return &paymentsv1.Event{Kind: kind, About: paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: sub.ID},
			Customer: sub.Customer.ID, Email: sub.Customer.email(), Reference: sub.Metadata["reference"]}, nil

	case "refund.created", "dispute.created":
		var o struct {
			Checkout     idOrObject `json:"checkout"`
			Subscription idOrObject `json:"subscription"`
			Customer     idOrObject `json:"customer"`
		}
		if err := json.Unmarshal(ev.Object, &o); err != nil {
			return nil, err
		}
		// only one-time purchases are orders; a refund or dispute on a subscription's payment reaches billing
		// through the subscription's own events
		if o.Subscription.ID != "" || o.Checkout.ID == "" {
			return nil, nil
		}
		kind := paymentsv1.OrderRefunded
		if ev.EventType == "dispute.created" {
			kind = paymentsv1.DisputeOpened
		}
		out := &paymentsv1.Event{Kind: kind, About: paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: o.Checkout.ID},
			Customer: o.Customer.ID, Email: o.Customer.email()}
		if o.Checkout.Raw != nil {
			var co checkout
			if json.Unmarshal(o.Checkout.Raw, &co) == nil {
				out.Reference = co.reference()
			}
		}
		return out, nil
	}
	return nil, nil
}

// Events lists the Creem events to send to the webhook, for its endpoint in Creem's dashboard.
var Events = []string{
	"checkout.completed",
	"subscription.active", "subscription.trialing", "subscription.paid", "subscription.update",
	"subscription.scheduled_cancel", "subscription.canceled", "subscription.expired", "subscription.past_due",
	"subscription.unpaid", "subscription.paused",
	"refund.created", "dispute.created",
}
