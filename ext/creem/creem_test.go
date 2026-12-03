package creem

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
	"sync"
	"testing"
	"time"

	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
)

const testSecret = "whsec_creem_test"

// fake is a tiny Creem API: it answers from canned JSON by "METHOD path?query" and records each request's JSON body.
type fake struct {
	mu     sync.Mutex
	resp   map[string]string
	calls  []string
	bodies []map[string]any
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	key := r.Method + " " + r.URL.RequestURI()
	f.mu.Lock()
	f.calls = append(f.calls, key)
	f.bodies = append(f.bodies, body)
	out, ok := f.resp[key]
	f.mu.Unlock()
	if r.Header.Get("x-api-key") != "creem_test_123" {
		w.WriteHeader(403)
		io.WriteString(w, `{"trace_id":"t","status":403,"error":"Forbidden"}`)
		return
	}
	if !ok {
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"trace_id":"t","status":404,"error":"Not Found","message":["No such thing: %s"]}`, key)
		return
	}
	io.WriteString(w, out)
}

func (f *fake) body(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i < 0 {
		i = len(f.bodies) + i
	}
	return f.bodies[i]
}

func newTest(t *testing.T, set Settings, resp map[string]string) (*Creem, *fake) {
	t.Helper()
	f := &fake{resp: resp}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &Creem{base: srv.URL, http: srv.Client(), settings: func() (Settings, error) { return set, nil }}, f
}

var configured = Settings{APIKey: "creem_test_123", WebhookSecret: testSecret}

func TestBaseFromKey(t *testing.T) {
	c := &Creem{}
	if c.baseFor("creem_test_1") != TestAPIBase || c.baseFor("creem_1") != LiveAPIBase {
		t.Fatal("base not picked from the key")
	}
	info, _ := (&Creem{settings: func() (Settings, error) { return configured, nil }}).Info(context.Background())
	if !info.Sandbox || !info.MerchantOfRecord || !info.Configured {
		t.Fatalf("info %+v", info)
	}
}

func TestCheckout(t *testing.T) {
	c, f := newTest(t, configured, map[string]string{
		"POST /v1/checkouts": `{"id":"ch_1","status":"pending","checkout_url":"https://checkout.creem.io/ch_1"}`,
	})
	co, err := c.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "prod_pro", Quantity: 2, Reference: "chk1",
		Email: "a@example.com", SuccessURL: "https://app/ok", CancelURL: "https://app/no", Recurring: true, TrialDays: 7,
		Discount: "LAUNCH20", Metadata: map[string]string{"owner": "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	if co.ID != "ch_1" || co.URL != "https://checkout.creem.io/ch_1" {
		t.Fatalf("checkout %+v", co)
	}
	got := f.body(-1)
	want := `{"customer":{"email":"a@example.com"},"discount_code":"LAUNCH20","metadata":{"owner":"u1","reference":"chk1"},` +
		`"product_id":"prod_pro","request_id":"chk1","success_url":"https://app/ok","trial_period_days":7,"units":2}`
	if b, _ := json.Marshal(got); string(b) != want {
		t.Fatalf("body\n%s\nwant\n%s", b, want)
	}
}

func TestCheckoutWithCustomer(t *testing.T) {
	c, f := newTest(t, configured, map[string]string{"POST /v1/checkouts": `{"id":"ch_2","checkout_url":"u"}`})
	if _, err := c.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "prod_life", Customer: "cust_9",
		Email: "a@example.com"}); err != nil {
		t.Fatal(err)
	}
	cu, _ := f.body(-1)["customer"].(map[string]any)
	if cu["id"] != "cust_9" || cu["email"] != nil || f.body(-1)["units"] != float64(1) {
		t.Fatalf("body %v", f.body(-1))
	}
}

func TestNotConfigured(t *testing.T) {
	c, _ := newTest(t, Settings{}, nil)
	if _, err := c.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "p"}); err != paymentsv1.ErrNotConfigured {
		t.Fatalf("err %v", err)
	}
	info, _ := c.Info(context.Background())
	if info.Configured || info.Sandbox || !info.MerchantOfRecord {
		t.Fatalf("info %+v", info)
	}
}

func TestPortal(t *testing.T) {
	c, f := newTest(t, configured, map[string]string{
		"POST /v1/customers/billing": `{"customer_portal_link":"https://creem.io/my-orders/login/x"}`,
	})
	l, err := c.Portal(context.Background(), paymentsv1.PortalInput{Customer: "cust_1"})
	if err != nil || l.URL != "https://creem.io/my-orders/login/x" || f.body(-1)["customer_id"] != "cust_1" {
		t.Fatalf("link %+v err %v body %v", l, err, f.body(-1))
	}
}

const subJSON = `{"id":"sub_1","object":"subscription","status":%q,"product":"prod_pro",
 "customer":{"id":"cust_1","email":"a@example.com"},"metadata":{"reference":"chk1","n":3},
 "items":[{"id":"sitem_1","product_id":"prod_pro","price_id":"pprice_1","units":3}],
 "last_transaction_id":"tran_9","current_period_end_date":"2023-12-14T22:13:20.000Z",
 "canceled_at":%s,"created_at":"2023-11-14T22:13:20.000Z"}`

func TestSubscriptionStatuses(t *testing.T) {
	period := time.Date(2023, 12, 14, 22, 13, 20, 0, time.UTC)
	canceled := time.Date(2023, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		status   string
		canceled string
		want     string
		renews   bool
		ends     *time.Time
	}{
		{"active", "null", paymentsv1.Active, true, nil},
		{"trialing", "null", paymentsv1.Trialing, true, nil},
		{"scheduled_cancel", "null", paymentsv1.Cancelling, false, &period},
		{"past_due", "null", paymentsv1.PastDue, true, nil},
		{"expired", "null", paymentsv1.PastDue, true, nil},
		{"unpaid", "null", paymentsv1.Unpaid, false, nil},
		{"paused", "null", paymentsv1.Paused, false, nil},
		{"canceled", `"2023-12-01T00:00:00.000Z"`, paymentsv1.Ended, false, &canceled},
	} {
		cr, _ := newTest(t, configured, map[string]string{
			"GET /v1/subscriptions?subscription_id=sub_1": fmt.Sprintf(subJSON, c.status, c.canceled),
		})
		sub, err := cr.Subscription(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_1"})
		if err != nil {
			t.Fatal(err)
		}
		if sub.Status != c.want || (sub.RenewsAt != nil) != c.renews {
			t.Errorf("%s: status %s renews %v", c.status, sub.Status, sub.RenewsAt)
		}
		if (c.ends == nil) != (sub.EndsAt == nil) || (c.ends != nil && !c.ends.Equal(*sub.EndsAt)) {
			t.Errorf("%s: ends %v, want %v", c.status, sub.EndsAt, c.ends)
		}
		if sub.Price != "prod_pro" || sub.Quantity != 3 || sub.Customer != "cust_1" || sub.Email != "a@example.com" ||
			sub.Reference != "chk1" || sub.Metadata["n"] != "3" || len(sub.Raw) == 0 || sub.CreatedAt.IsZero() {
			t.Errorf("sub %+v", sub)
		}
	}
}

func TestSubscriptionReadsCustomerEmail(t *testing.T) {
	c, _ := newTest(t, configured, map[string]string{
		"GET /v1/subscriptions?subscription_id=sub_2": `{"id":"sub_2","status":"active","product":"prod_pro","customer":"cust_2"}`,
		"GET /v1/customers?customer_id=cust_2":        `{"id":"cust_2","email":"b@example.com"}`,
	})
	sub, err := c.Subscription(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_2"})
	if err != nil || sub.Email != "b@example.com" || sub.Quantity != 1 || sub.Price != "prod_pro" {
		t.Fatalf("sub %+v err %v", sub, err)
	}
}

const checkoutJSON = `{"id":"ch_3","status":"completed","request_id":"chk3","product":"prod_life","units":2,
 "customer":{"id":"cust_3","email":"c@example.com"},"metadata":{"reference":"chk3"},
 "order":{"id":"ord_3","customer":"cust_3","product":"prod_life","transaction":"tran_3","amount":4000,"amount_paid":4840,
  "currency":"EUR","status":"paid","type":"onetime","created_at":"2023-11-14T22:13:20.000Z"}}`

func TestOrder(t *testing.T) {
	for status, want := range map[string]string{
		"paid": paymentsv1.Paid, "refunded": paymentsv1.Refunded, "partialRefund": paymentsv1.PartiallyRefunded,
		"chargedBack": paymentsv1.Disputed,
	} {
		c, _ := newTest(t, configured, map[string]string{
			"GET /v1/checkouts?checkout_id=ch_3":         checkoutJSON,
			"GET /v1/transactions?transaction_id=tran_3": `{"id":"tran_3","status":"` + status + `"}`,
		})
		o, err := c.Order(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "ch_3"})
		if err != nil {
			t.Fatal(err)
		}
		if o.ID != "ch_3" || o.Price != "prod_life" || o.Quantity != 2 || o.Status != want || o.Email != "c@example.com" ||
			o.Customer != "cust_3" || o.Reference != "chk3" || o.Amount != (paymentsv1.Money{Amount: 4840, Currency: "EUR"}) {
			t.Errorf("%s: order %+v", status, o)
		}
	}
}

func TestOrderOfSubscriptionCheckoutIs404(t *testing.T) {
	c, _ := newTest(t, configured, map[string]string{
		"GET /v1/checkouts?checkout_id=ch_4": `{"id":"ch_4","subscription":"sub_1","order":{"status":"paid","type":"recurring"}}`,
	})
	_, err := c.Order(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "ch_4"})
	var e *extkit.Error
	if !asExtkit(err, &e) || e.Status != 404 {
		t.Fatalf("err %v", err)
	}
}

func TestCancelAndResume(t *testing.T) {
	c, f := newTest(t, configured, map[string]string{
		"POST /v1/subscriptions/sub_1/cancel":         `{}`,
		"POST /v1/subscriptions/sub_1/resume":         `{}`,
		"GET /v1/subscriptions?subscription_id=sub_1": fmt.Sprintf(subJSON, "scheduled_cancel", "null"),
	})
	if _, err := c.Cancel(context.Background(), paymentsv1.CancelInput{ID: "sub_1", AtPeriodEnd: true}); err != nil {
		t.Fatal(err)
	}
	if b := f.body(0); b["mode"] != "scheduled" || b["onExecute"] != "cancel" {
		t.Fatalf("cancel body %v", b)
	}
	if _, err := c.Cancel(context.Background(), paymentsv1.CancelInput{ID: "sub_1"}); err != nil {
		t.Fatal(err)
	}
	if b := f.body(2); b["mode"] != "immediate" {
		t.Fatalf("cancel body %v", b)
	}
	if _, err := c.Resume(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_1"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	resumed := f.calls[5]
	f.mu.Unlock()
	if resumed != "POST /v1/subscriptions/sub_1/resume" {
		t.Fatalf("calls %v", f.calls)
	}
}

func TestResumeOnlyAScheduledCancel(t *testing.T) {
	c, f := newTest(t, configured, map[string]string{
		"GET /v1/subscriptions?subscription_id=sub_1": fmt.Sprintf(subJSON, "paused", "null"),
	})
	if _, err := c.Resume(context.Background(), paymentsv1.Ref{ID: "sub_1"}); err == nil || len(f.calls) != 1 {
		t.Fatalf("err %v calls %v", err, f.calls)
	}
}

func TestSetQuantityAndChangePlan(t *testing.T) {
	c, f := newTest(t, configured, map[string]string{
		"GET /v1/subscriptions?subscription_id=sub_1": fmt.Sprintf(subJSON, "active", "null"),
		"POST /v1/subscriptions/sub_1":                `{}`,
		"POST /v1/subscriptions/sub_1/upgrade":        `{}`,
	})
	if _, err := c.SetQuantity(context.Background(), paymentsv1.QuantityInput{ID: "sub_1", Quantity: 5,
		Proration: paymentsv1.ProrateNextPeriod}); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(f.body(1)); string(b) != `{"items":[{"id":"sitem_1","units":5}],"update_behavior":"proration-charge"}` {
		t.Fatalf("update body %s", b)
	}
	if _, err := c.ChangePlan(context.Background(), paymentsv1.PlanInput{ID: "sub_1", Price: "prod_max",
		Proration: paymentsv1.ProrateNow}); err != nil {
		t.Fatal(err)
	}
	if b := f.body(3); b["product_id"] != "prod_max" || b["update_behavior"] != "proration-charge-immediately" {
		t.Fatalf("upgrade body %v", b)
	}
}

func TestRefund(t *testing.T) {
	c, f := newTest(t, configured, map[string]string{
		"GET /v1/checkouts?checkout_id=ch_3":          checkoutJSON,
		"GET /v1/subscriptions?subscription_id=sub_1": fmt.Sprintf(subJSON, "active", "null"),
		"POST /v1/refunds":                            `{"status":"pending"}`,
	})
	r, err := c.Refund(context.Background(), paymentsv1.RefundInput{Ref: paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "ch_3"}})
	if err != nil || r.Status != paymentsv1.RefundPending || r.ID != "tran_3" || f.body(-1)["transaction_id"] != "tran_3" {
		t.Fatalf("refund %+v err %v", r, err)
	}
	r, err = c.Refund(context.Background(), paymentsv1.RefundInput{Ref: paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_1"}})
	if err != nil || f.body(-1)["transaction_id"] != "tran_9" {
		t.Fatalf("refund %+v err %v", r, err)
	}
	_, err = c.Refund(context.Background(), paymentsv1.RefundInput{Ref: paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "ch_3"},
		Amount: &paymentsv1.Money{Amount: 100, Currency: "EUR"}})
	if err != paymentsv1.ErrUnsupported {
		t.Fatalf("partial refund err %v", err)
	}
}

func TestPrice(t *testing.T) {
	c, _ := newTest(t, configured, map[string]string{
		"GET /v1/products/prod_pro": `{"id":"prod_pro","name":"Pro","price":1000,"currency":"EUR","billing_type":"recurring",
			"billing_period":"every-month","recurring_interval":"month","recurring_interval_count":1,"status":"active"}`,
	})
	p, err := c.Price(context.Background(), paymentsv1.PriceRef{Price: "prod_pro"})
	if err != nil || p != (paymentsv1.Price{ID: "prod_pro", Name: "Pro", Recurring: true, Interval: "month", Active: true,
		Amount: paymentsv1.Money{Amount: 1000, Currency: "EUR"}}) {
		t.Fatalf("price %+v err %v", p, err)
	}
}

func TestNotFoundIs404(t *testing.T) {
	c, _ := newTest(t, configured, nil)
	_, err := c.Price(context.Background(), paymentsv1.PriceRef{Price: "prod_nope"})
	var e *extkit.Error
	if err == nil || !asExtkit(err, &e) || e.Status != 404 {
		t.Fatalf("err %v", err)
	}
}

func asExtkit(err error, out **extkit.Error) bool {
	e, ok := err.(*extkit.Error)
	*out = e
	return ok
}

// --- webhooks ----------------------------------------------------------------------------------------------------

func sign(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func webhook(c *Creem, body string, sig string) (paymentsv1.Events, error) {
	h := http.Header{}
	h.Set("creem-signature", sig)
	return c.ParseWebhook(context.Background(), extkit.RawIn{Body: bytes.NewBufferString(body), Header: h})
}

func TestWebhookSignature(t *testing.T) {
	c, _ := newTest(t, configured, nil)
	body := `{"id":"evt_1","eventType":"subscription.update","created_at":1700000000123,"object":{"id":"sub_1","status":"active"}}`
	for name, sig := range map[string]string{
		"wrong secret": sign([]byte(body), "other"),
		"missing":      "",
		"garbage":      "zz",
	} {
		if _, err := webhook(c, body, sig); err != paymentsv1.ErrBadSignature {
			t.Errorf("%s: err %v", name, err)
		}
	}
	evs, err := webhook(c, body, sign([]byte(body), testSecret))
	if err != nil || len(evs.Events) != 1 {
		t.Fatalf("evs %v err %v", evs, err)
	}
	ev := evs.Events[0]
	if ev.Kind != paymentsv1.SubscriptionChanged || ev.About.ID != "sub_1" || ev.ID != "evt_1" ||
		ev.Type != "subscription.update" || ev.At.UnixMilli() != 1700000000123 {
		t.Fatalf("event %+v", ev)
	}
}

func TestWebhookEvents(t *testing.T) {
	c, _ := newTest(t, configured, nil)
	sub := paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_1"}
	ord := paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "ch_3"}
	for _, x := range []struct {
		typ, obj string
		kind     string
		about    paymentsv1.Ref
		ref      string
	}{
		{"checkout.completed", `{"id":"ch_1","request_id":"chk1","subscription":{"id":"sub_1"},"order":{"status":"paid","type":"recurring"},"customer":{"id":"cust_1","email":"a@example.com"}}`,
			paymentsv1.CheckoutCompleted, sub, "chk1"},
		{"checkout.completed", `{"id":"ch_3","request_id":"chk3","order":{"id":"ord_3","status":"paid","type":"onetime"}}`,
			paymentsv1.CheckoutCompleted, ord, "chk3"},
		{"checkout.completed", `{"id":"ch_5","order":{"id":"ord_5","status":"pending","type":"onetime"}}`, "", paymentsv1.Ref{}, ""},
		{"subscription.paid", `{"id":"sub_1","metadata":{"reference":"chk1"},"customer":{"id":"cust_1"}}`,
			paymentsv1.PaymentSucceeded, sub, "chk1"},
		{"subscription.past_due", `{"id":"sub_1"}`, paymentsv1.PaymentFailed, sub, ""},
		{"subscription.scheduled_cancel", `{"id":"sub_1"}`, paymentsv1.SubscriptionChanged, sub, ""},
		{"subscription.canceled", `{"id":"sub_1"}`, paymentsv1.SubscriptionChanged, sub, ""},
		{"refund.created", `{"id":"ref_1","transaction":{"id":"tran_3"},"checkout":{"id":"ch_3","request_id":"chk3"},"order":{"id":"ord_3"}}`,
			paymentsv1.OrderRefunded, ord, "chk3"},
		{"dispute.created", `{"id":"disp_1","transaction":{"id":"tran_3"},"checkout":"ch_3"}`,
			paymentsv1.DisputeOpened, ord, ""},
		{"refund.created", `{"id":"ref_2","transaction":{"id":"tran_9"},"subscription":{"id":"sub_1"},"checkout":{"id":"ch_1"}}`, "", paymentsv1.Ref{}, ""},
		{"credits.granted", `{"id":"x"}`, "", paymentsv1.Ref{}, ""},
	} {
		body, _ := json.Marshal(map[string]any{"id": "evt", "eventType": x.typ, "created_at": 1700000000000, "object": json.RawMessage(x.obj)})
		evs, err := webhook(c, string(body), sign(body, testSecret))
		if err != nil {
			t.Fatalf("%s: %v", x.typ, err)
		}
		if x.kind == "" {
			if len(evs.Events) != 0 {
				t.Errorf("%s %s: want none, got %+v", x.typ, x.obj, evs.Events)
			}
			continue
		}
		if len(evs.Events) != 1 || evs.Events[0].Kind != x.kind || evs.Events[0].About != x.about || evs.Events[0].Reference != x.ref {
			t.Errorf("%s: got %+v", x.typ, evs.Events)
		}
	}
}
