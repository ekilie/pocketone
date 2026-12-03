package paddle

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
)

const testSecret = "pdl_ntfset_test"

// fake is a tiny Paddle API: canned "data" by "METHOD path", recording each request's query and JSON body.
type fake struct {
	mu     sync.Mutex
	resp   map[string]string
	calls  []string
	bodies []map[string]any
	query  []string
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	key := r.Method + " " + r.URL.Path
	f.mu.Lock()
	f.calls = append(f.calls, key)
	f.bodies = append(f.bodies, body)
	f.query = append(f.query, r.URL.RawQuery)
	out, ok := f.resp[key]
	f.mu.Unlock()
	if r.Header.Get("Paddle-Version") != APIVersion || r.Header.Get("Authorization") != "Bearer pdl_sdbx_apikey_123" {
		w.WriteHeader(403)
		return
	}
	if !ok {
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"error":{"type":"request_error","code":"not_found","detail":"Entity %s not found"}}`, key)
		return
	}
	fmt.Fprintf(w, `{"data":%s}`, out)
}

func (f *fake) body(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[i]
}

var configured = Settings{APIKey: "pdl_sdbx_apikey_123", ClientToken: "test_abc", WebhookSecret: testSecret}

func newTest(t *testing.T, set Settings, resp map[string]string) (*Paddle, *fake) {
	t.Helper()
	f := &fake{resp: resp}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &Paddle{apiBase: srv.URL, http: srv.Client(), now: time.Now,
		settings: func() (Settings, error) { return set, nil }}, f
}

func TestCheckoutPage(t *testing.T) {
	p, f := newTest(t, configured, map[string]string{"POST /transactions": `{"id":"txn_1","status":"ready"}`})
	co, err := p.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "pri_1", Quantity: 2, Reference: "chk1",
		Email: "a@example.com", SuccessURL: "https://app/ok", CancelURL: "https://app/no", Recurring: true,
		Metadata: map[string]string{"owner": "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	if co.ID != "txn_1" || co.URL != "" || co.Page == "" {
		t.Fatalf("checkout %+v", co)
	}
	for _, want := range []string{`Paddle.Environment.set("sandbox")`, `"test_abc"`, `"transactionId":"txn_1"`,
		`"email":"a@example.com"`, `"successUrl":"https://app/ok"`, "cdn.paddle.com/paddle/v2/paddle.js"} {
		if !strings.Contains(co.Page, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	b := f.body(0)
	items := b["items"].([]any)[0].(map[string]any)
	custom := b["custom_data"].(map[string]any)
	if items["price_id"] != "pri_1" || items["quantity"] != float64(2) || custom["reference"] != "chk1" || custom["owner"] != "u1" {
		t.Fatalf("body %v", b)
	}
}

func TestCheckoutPageEscapes(t *testing.T) {
	p, _ := newTest(t, configured, map[string]string{"POST /transactions": `{"id":"txn_1"}`})
	co, err := p.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "pri_1", SuccessURL: "https://app/</script><b>"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(co.Page, "</script><b>") {
		t.Fatal("success URL broke out of the script")
	}
}

func TestNeedsClientToken(t *testing.T) {
	set := configured
	set.ClientToken = ""
	p, _ := newTest(t, set, nil)
	if _, err := p.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "pri_1"}); err != paymentsv1.ErrNotConfigured {
		t.Fatalf("err %v", err)
	}
	info, _ := p.Info(context.Background())
	if info.Configured || !info.Sandbox || !info.MerchantOfRecord {
		t.Fatalf("info %+v", info)
	}
}

const subJSON = `{"id":"sub_1","status":%q,"customer_id":"ctm_1","created_at":"2026-11-01T00:00:00Z",
 "next_billed_at":"2026-12-01T00:00:00Z","canceled_at":%s,"custom_data":{"reference":"chk1"},
 "items":[{"quantity":3,"price":{"id":"pri_1"}}],"scheduled_change":%s}`

func TestSubscriptionStatuses(t *testing.T) {
	next := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	eff := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	canceled := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		status, canceledAt, change string
		want                       string
		renews, ends               *time.Time
	}{
		{"active", "null", "null", paymentsv1.Active, &next, nil},
		{"trialing", "null", "null", paymentsv1.Trialing, &next, nil},
		{"active", "null", `{"action":"cancel","effective_at":"2026-12-15T00:00:00Z"}`, paymentsv1.Cancelling, nil, &eff},
		{"active", "null", `{"action":"pause","effective_at":"2026-12-15T00:00:00Z"}`, paymentsv1.Active, &next, nil},
		{"past_due", "null", "null", paymentsv1.PastDue, &next, nil},
		{"paused", "null", "null", paymentsv1.Paused, nil, nil},
		{"canceled", `"2026-11-20T00:00:00Z"`, "null", paymentsv1.Ended, nil, &canceled},
	} {
		p, _ := newTest(t, configured, map[string]string{
			"GET /subscriptions/sub_1": fmt.Sprintf(subJSON, c.status, c.canceledAt, c.change),
			"GET /customers/ctm_1":     `{"id":"ctm_1","email":"a@example.com"}`,
		})
		s, err := p.Subscription(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_1"})
		if err != nil {
			t.Fatal(err)
		}
		same := func(a, b *time.Time) bool { return (a == nil) == (b == nil) && (a == nil || a.Equal(*b)) }
		if s.Status != c.want || !same(s.RenewsAt, c.renews) || !same(s.EndsAt, c.ends) {
			t.Errorf("%s %s: %s renews %v ends %v", c.status, c.change, s.Status, s.RenewsAt, s.EndsAt)
		}
		if s.Price != "pri_1" || s.Quantity != 3 || s.Customer != "ctm_1" || s.Email != "a@example.com" || s.Reference != "chk1" {
			t.Errorf("sub %+v", s)
		}
	}
}

func TestOrder(t *testing.T) {
	p, _ := newTest(t, configured, map[string]string{
		"GET /transactions/txn_9": `{"id":"txn_9","status":"completed","subscription_id":null,"customer_id":"ctm_1",
			"currency_code":"USD","custom_data":{"reference":"chk9"},"created_at":"2026-11-01T00:00:00Z",
			"customer":{"email":"b@example.com"},"items":[{"quantity":1,"price":{"id":"pri_life"}}],
			"details":{"totals":{"grand_total":"4900"}}}`,
		"GET /adjustments": `[{"id":"adj_1","action":"refund","status":"approved","totals":{"total":"1000"}},
			{"id":"adj_2","action":"refund","status":"pending_approval","totals":{"total":"3900"}}]`,
	})
	o, err := p.Order(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "txn_9"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != paymentsv1.PartiallyRefunded || o.Price != "pri_life" || o.Email != "b@example.com" ||
		o.Reference != "chk9" || o.Amount != (paymentsv1.Money{Amount: 4900, Currency: "usd"}) {
		t.Fatalf("order %+v", o)
	}
}

func TestSubscriptionTransactionIsNotAnOrder(t *testing.T) {
	p, _ := newTest(t, configured, map[string]string{"GET /transactions/txn_2": `{"id":"txn_2","subscription_id":"sub_1"}`})
	_, err := p.Order(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "txn_2"})
	if e, ok := err.(*extkit.Error); !ok || e.Status != 404 {
		t.Fatalf("err %v", err)
	}
}

func TestSetQuantityReplacesTheItem(t *testing.T) {
	p, f := newTest(t, configured, map[string]string{
		"GET /subscriptions/sub_1":   fmt.Sprintf(subJSON, "active", "null", "null"),
		"PATCH /subscriptions/sub_1": `{}`,
		"GET /customers/ctm_1":       `{"email":"a@example.com"}`,
	})
	if _, err := p.SetQuantity(context.Background(), paymentsv1.QuantityInput{ID: "sub_1", Quantity: 5, Proration: paymentsv1.ProrateNone}); err != nil {
		t.Fatal(err)
	}
	b := f.body(1)
	it := b["items"].([]any)[0].(map[string]any)
	if it["price_id"] != "pri_1" || it["quantity"] != float64(5) || b["proration_billing_mode"] != "full_next_billing_period" {
		t.Fatalf("body %v", b)
	}
}

func TestResumeClearsScheduledCancel(t *testing.T) {
	p, f := newTest(t, configured, map[string]string{
		"GET /subscriptions/sub_1":   fmt.Sprintf(subJSON, "active", "null", `{"action":"cancel","effective_at":"2026-12-15T00:00:00Z"}`),
		"PATCH /subscriptions/sub_1": `{}`,
		"GET /customers/ctm_1":       `{"email":"a@example.com"}`,
	})
	if _, err := p.Resume(context.Background(), paymentsv1.Ref{ID: "sub_1"}); err != nil {
		t.Fatal(err)
	}
	b := f.body(1)
	if v, ok := b["scheduled_change"]; !ok || v != nil {
		t.Fatalf("body %v", b)
	}
}

func TestRefundPending(t *testing.T) {
	p, f := newTest(t, configured, map[string]string{"POST /adjustments": `{"id":"adj_1","status":"pending_approval"}`})
	r, err := p.Refund(context.Background(), paymentsv1.RefundInput{Ref: paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "txn_9"}})
	if err != nil {
		t.Fatal(err)
	}
	b := f.body(0)
	if r.Status != paymentsv1.RefundPending || b["action"] != "refund" || b["transaction_id"] != "txn_9" || b["type"] != "full" || b["reason"] == "" {
		t.Fatalf("refund %+v body %v", r, b)
	}
}

func TestPrice(t *testing.T) {
	p, _ := newTest(t, configured, map[string]string{
		"GET /prices/pri_1": `{"id":"pri_1","name":"Monthly","status":"active","billing_cycle":{"interval":"month","frequency":1},
			"unit_price":{"amount":"500","currency_code":"USD"},"product":{"name":"Pro"}}`,
	})
	pr, err := p.Price(context.Background(), paymentsv1.PriceRef{Price: "pri_1"})
	if err != nil {
		t.Fatal(err)
	}
	if pr.Name != "Pro Monthly" || !pr.Recurring || pr.Interval != "month" || pr.Amount.Amount != 500 || pr.Amount.Currency != "usd" || !pr.Active {
		t.Fatalf("price %+v", pr)
	}
}

// --- webhooks ----------------------------------------------------------------------------------------------------

func sign(body []byte, secret string, at time.Time) string {
	ts := fmt.Sprint(at.Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + ":"))
	mac.Write(body)
	return "ts=" + ts + ";h1=" + hex.EncodeToString(mac.Sum(nil))
}

func webhook(p *Paddle, body []byte, sig string) (paymentsv1.Events, error) {
	h := http.Header{}
	h.Set("Paddle-Signature", sig)
	return p.ParseWebhook(context.Background(), extkit.RawIn{Body: bytes.NewReader(body), Header: h})
}

func TestWebhookSignature(t *testing.T) {
	p, _ := newTest(t, configured, nil)
	body := []byte(`{"event_id":"evt_1","event_type":"subscription.updated","occurred_at":"2026-11-01T00:00:00Z","data":{"id":"sub_1"}}`)
	for name, sig := range map[string]string{
		"wrong secret": sign(body, "pdl_ntfset_other", time.Now()),
		"too old":      sign(body, testSecret, time.Now().Add(-10*time.Minute)),
		"missing":      "",
	} {
		if _, err := webhook(p, body, sig); err != paymentsv1.ErrBadSignature {
			t.Errorf("%s: err %v", name, err)
		}
	}
	evs, err := webhook(p, body, sign(body, testSecret, time.Now()))
	if err != nil || len(evs.Events) != 1 || evs.Events[0].Kind != paymentsv1.SubscriptionChanged || evs.Events[0].ID != "evt_1" {
		t.Fatalf("evs %+v err %v", evs, err)
	}
}

func TestWebhookEvents(t *testing.T) {
	p, _ := newTest(t, configured, nil)
	sub := func(id string) paymentsv1.Ref { return paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: id} }
	for _, c := range []struct {
		typ, data, kind string
		about           paymentsv1.Ref
		ref             string
	}{
		{"transaction.completed", `{"id":"txn_1","subscription_id":"sub_1","origin":"api","custom_data":{"reference":"chk1"}}`,
			paymentsv1.CheckoutCompleted, sub("sub_1"), "chk1"},
		{"transaction.completed", `{"id":"txn_2","subscription_id":"sub_1","origin":"subscription_recurring"}`,
			paymentsv1.PaymentSucceeded, sub("sub_1"), ""},
		{"transaction.completed", `{"id":"txn_3","subscription_id":null,"origin":"api","custom_data":{"reference":"chk3"}}`,
			paymentsv1.CheckoutCompleted, paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "txn_3"}, "chk3"},
		{"transaction.payment_failed", `{"id":"txn_4","subscription_id":"sub_1"}`, paymentsv1.PaymentFailed, sub("sub_1"), ""},
		{"transaction.payment_failed", `{"id":"txn_5","subscription_id":null}`, "", paymentsv1.Ref{}, ""},
		{"subscription.canceled", `{"id":"sub_1"}`, paymentsv1.SubscriptionChanged, sub("sub_1"), ""},
		{"adjustment.updated", `{"action":"refund","transaction_id":"txn_3","subscription_id":null,"status":"approved"}`,
			paymentsv1.OrderRefunded, paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "txn_3"}, ""},
		{"adjustment.created", `{"action":"chargeback","transaction_id":"txn_3"}`,
			paymentsv1.DisputeOpened, paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "txn_3"}, ""},
		{"adjustment.created", `{"action":"refund","transaction_id":"txn_2","subscription_id":"sub_1"}`, "", paymentsv1.Ref{}, ""},
		{"customer.updated", `{"id":"ctm_1"}`, "", paymentsv1.Ref{}, ""},
	} {
		body, _ := json.Marshal(map[string]any{"event_id": "evt", "event_type": c.typ, "occurred_at": "2026-11-01T00:00:00Z", "data": json.RawMessage(c.data)})
		evs, err := webhook(p, body, sign(body, testSecret, time.Now()))
		if err != nil {
			t.Fatalf("%s: %v", c.typ, err)
		}
		if c.kind == "" {
			if len(evs.Events) != 0 {
				t.Errorf("%s %s: want none, got %+v", c.typ, c.data, evs.Events)
			}
			continue
		}
		if len(evs.Events) != 1 || evs.Events[0].Kind != c.kind || evs.Events[0].About != c.about || evs.Events[0].Reference != c.ref {
			t.Errorf("%s %s: got %+v", c.typ, c.data, evs.Events)
		}
	}
}
