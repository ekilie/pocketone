package stripe

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"

	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
)

// SignatureTolerance is how old a webhook's signature may be (Stripe's own default).
const SignatureTolerance = 5 * time.Minute

// verify checks a Stripe-Signature header ("t=<unix>,v1=<hex>[,v1=...]") against the body.
func verify(header string, body []byte, secret string, now time.Time) bool {
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 || secret == "" {
		return false
	}
	if d := now.Sub(time.Unix(t, 0)); d > SignatureTolerance || d < -SignatureTolerance {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, s := range sigs {
		got, err := hex.DecodeString(s)
		if err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}

type event struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Created int64  `json:"created"`
	Data    struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// ParseWebhook implements paymentsv1.Processor. Events billing doesn't need come back as none.
func (s *Stripe) ParseWebhook(ctx context.Context, in extkit.RawIn) (paymentsv1.Events, error) {
	set, err := s.settings()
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
	if in.Header == nil || !verify(in.Header.Get("Stripe-Signature"), body, set.WebhookSecret, s.now()) {
		return paymentsv1.Events{}, paymentsv1.ErrBadSignature
	}
	var ev event
	if err := json.Unmarshal(body, &ev); err != nil {
		return paymentsv1.Events{}, paymentsv1.ErrBadSignature
	}
	out, err := s.normalize(ctx, ev)
	if err != nil || out == nil {
		return paymentsv1.Events{Events: []paymentsv1.Event{}}, err
	}
	out.ID, out.Type = ev.ID, ev.Type
	if t := unix(ev.Created); t != nil {
		out.At = *t
	}
	return paymentsv1.Events{Events: []paymentsv1.Event{*out}}, nil
}

// normalize says what one Stripe event is about; nil for events billing doesn't need.
func (s *Stripe) normalize(ctx context.Context, ev event) (*paymentsv1.Event, error) {
	obj := ev.Data.Object
	sub := func(kind, id string) *paymentsv1.Event {
		if id == "" {
			return nil
		}
		return &paymentsv1.Event{Kind: kind, About: paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: id}}
	}
	switch ev.Type {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded":
		var cs checkoutSession
		if err := json.Unmarshal(obj, &cs); err != nil {
			return nil, err
		}
		if cs.PaymentStatus != "paid" && cs.PaymentStatus != "no_payment_required" {
			return nil, nil // a delayed payment: async_payment_succeeded follows
		}
		out := &paymentsv1.Event{Kind: paymentsv1.CheckoutCompleted, Customer: cs.Customer.ID, Email: cs.email(),
			Reference: cs.ClientReferenceID}
		switch {
		case cs.Mode == "subscription" && cs.Subscription.ID != "":
			out.About = paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: cs.Subscription.ID}
		case cs.Mode == "payment" && cs.PaymentIntent.ID != "":
			out.About = paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: cs.PaymentIntent.ID}
		default:
			return nil, nil
		}
		return out, nil

	case "customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted",
		"customer.subscription.paused", "customer.subscription.resumed":
		var o struct{ ID string }
		if err := json.Unmarshal(obj, &o); err != nil {
			return nil, err
		}
		return sub(paymentsv1.SubscriptionChanged, o.ID), nil

	case "invoice.paid", "invoice.payment_failed":
		var inv struct {
			Subscription idOrObject `json:"subscription"` // before basil
			Parent       *struct {
				SubscriptionDetails *struct {
					Subscription idOrObject `json:"subscription"`
				} `json:"subscription_details"`
			} `json:"parent"`
		}
		if err := json.Unmarshal(obj, &inv); err != nil {
			return nil, err
		}
		id := inv.Subscription.ID
		if inv.Parent != nil && inv.Parent.SubscriptionDetails != nil {
			id = inv.Parent.SubscriptionDetails.Subscription.ID
		}
		kind := paymentsv1.PaymentSucceeded
		if ev.Type == "invoice.payment_failed" {
			kind = paymentsv1.PaymentFailed
		}
		return sub(kind, id), nil

	case "charge.refunded", "charge.dispute.created", "charge.dispute.closed":
		var o struct {
			PaymentIntent idOrObject `json:"payment_intent"`
		}
		if err := json.Unmarshal(obj, &o); err != nil {
			return nil, err
		}
		if o.PaymentIntent.ID == "" {
			return nil, nil
		}
		// only one-time purchases are orders; a refund or dispute on a subscription's invoice reaches billing
		// through the subscription's own events
		cs, _, err := s.sessionForPayment(ctx, o.PaymentIntent.ID)
		if err != nil || cs == nil {
			return nil, err
		}
		kind := paymentsv1.OrderRefunded
		switch ev.Type {
		case "charge.dispute.created":
			kind = paymentsv1.DisputeOpened
		case "charge.dispute.closed":
			kind = paymentsv1.DisputeClosed
		}
		return &paymentsv1.Event{Kind: kind, About: paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: o.PaymentIntent.ID},
			Reference: cs.ClientReferenceID, Email: cs.email()}, nil
	}
	return nil, nil
}

// Events lists the Stripe events to send to the webhook, for its endpoint in the Stripe dashboard.
var Events = []string{
	"checkout.session.completed", "checkout.session.async_payment_succeeded",
	"customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted",
	"customer.subscription.paused", "customer.subscription.resumed",
	"invoice.paid", "invoice.payment_failed",
	"charge.refunded", "charge.dispute.created", "charge.dispute.closed",
}
