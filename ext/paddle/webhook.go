package paddle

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

// SignatureTolerance is how old a webhook's signature may be. Paddle suggests five seconds; billing re-reads what
// every event names, so a replayed one changes nothing, and five minutes leaves room for a slow clock.
const SignatureTolerance = 5 * time.Minute

// verify checks a Paddle-Signature header ("ts=<unix>;h1=<hex>[;h1=...]"): HMAC-SHA256 of "<ts>:<body>".
func verify(header string, body []byte, secret string, now time.Time) bool {
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "ts":
			ts = v
		case "h1":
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
	mac.Write([]byte(ts + ":"))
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
	EventID    string          `json:"event_id"`
	EventType  string          `json:"event_type"`
	OccurredAt time.Time       `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
}

// ParseWebhook implements paymentsv1.Processor. Events billing doesn't need come back as none.
func (p *Paddle) ParseWebhook(_ context.Context, in extkit.RawIn) (paymentsv1.Events, error) {
	set, err := p.settings()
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
	if in.Header == nil || !verify(in.Header.Get("Paddle-Signature"), body, set.WebhookSecret, p.now()) {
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
	out.ID, out.Type, out.At = ev.EventID, ev.EventType, ev.OccurredAt
	return paymentsv1.Events{Events: []paymentsv1.Event{*out}}, nil
}

// normalize says what one Paddle event is about; nil for events billing doesn't need.
func normalize(ev event) (*paymentsv1.Event, error) {
	sub := func(kind, id string) *paymentsv1.Event {
		return &paymentsv1.Event{Kind: kind, About: paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: id}}
	}
	switch {
	case ev.EventType == "transaction.completed" || ev.EventType == "transaction.payment_failed":
		var tx transaction
		if err := json.Unmarshal(ev.Data, &tx); err != nil {
			return nil, err
		}
		ref := stringMap(tx.CustomData)["reference"]
		if ev.EventType == "transaction.payment_failed" {
			if tx.SubscriptionID == "" {
				return nil, nil // a one-time checkout that failed: nothing was bought
			}
			return sub(paymentsv1.PaymentFailed, tx.SubscriptionID), nil
		}
		switch {
		case tx.SubscriptionID != "" && tx.Origin != "api" && tx.Origin != "web":
			// a renewal, a prorated change or a charge on the subscription, not the checkout that started it
			return sub(paymentsv1.PaymentSucceeded, tx.SubscriptionID), nil
		case tx.SubscriptionID != "":
			e := sub(paymentsv1.CheckoutCompleted, tx.SubscriptionID)
			e.Customer, e.Reference = tx.CustomerID, ref
			return e, nil
		}
		return &paymentsv1.Event{Kind: paymentsv1.CheckoutCompleted, About: paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: tx.ID},
			Customer: tx.CustomerID, Reference: ref}, nil

	case strings.HasPrefix(ev.EventType, "subscription."):
		var s struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(ev.Data, &s); err != nil {
			return nil, err
		}
		if s.ID == "" {
			return nil, nil
		}
		return sub(paymentsv1.SubscriptionChanged, s.ID), nil

	case ev.EventType == "adjustment.created" || ev.EventType == "adjustment.updated":
		var a adjustment
		if err := json.Unmarshal(ev.Data, &a); err != nil {
			return nil, err
		}
		if a.TransactionID == "" || a.SubscriptionID != "" {
			return nil, nil // an adjustment on a subscription's payment reaches billing through the subscription
		}
		kind := ""
		switch a.Action {
		case "refund":
			kind = paymentsv1.OrderRefunded
		case "chargeback":
			kind = paymentsv1.DisputeOpened
		case "chargeback_reverse":
			kind = paymentsv1.DisputeClosed
		default:
			return nil, nil
		}
		return &paymentsv1.Event{Kind: kind, About: paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: a.TransactionID}}, nil
	}
	return nil, nil
}

// Events lists the Paddle events to send to the webhook, for its notification destination in Paddle.
var Events = []string{
	"transaction.completed", "transaction.payment_failed",
	"subscription.created", "subscription.updated", "subscription.activated", "subscription.canceled",
	"subscription.paused", "subscription.resumed", "subscription.past_due", "subscription.trialing",
	"adjustment.created", "adjustment.updated",
}
