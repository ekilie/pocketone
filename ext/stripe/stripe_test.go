package stripe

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
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
)

const testSecret = "whsec_test"

// fake is a tiny Stripe API: it answers from canned JSON by "METHOD path" and records each request.
type fake struct {
	mu    sync.Mutex
	resp  map[string]string
	calls []string
	forms []url.Values
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	if r.Method == http.MethodGet {
		form = r.URL.Query()
	}
	key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/v1")
	f.mu.Lock()
	f.calls = append(f.calls, key)
	f.forms = append(f.forms, form)
	out, ok := f.resp[key]
	f.mu.Unlock()
	if r.Header.Get("Stripe-Version") != APIVersion || r.Header.Get("Authorization") != "Bearer sk_test_123" {
		w.WriteHeader(401)
		return
	}
	if !ok {
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such thing: %s"}}`, key)
		return
	}
	io.WriteString(w, out)
}

func (f *fake) last() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.forms[len(f.forms)-1]
}

func newTest(t *testing.T, set Settings, resp map[string]string) (*Stripe, *fake) {
	t.Helper()
	f := &fake{resp: resp}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &Stripe{base: srv.URL + "/v1", http: srv.Client(), now: time.Now,
		settings: func() (Settings, error) { return set, nil }}, f
}

var configured = Settings{SecretKey: "sk_test_123", WebhookSecret: testSecret, ManagedPayments: true}

func TestCheckoutSubscription(t *testing.T) {
	s, f := newTest(t, configured, map[string]string{
		"POST /checkout/sessions": `{"id":"cs_1","url":"https://checkout.stripe.com/c/cs_1"}`,
	})
	co, err := s.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "price_pro", Quantity: 2, Reference: "chk1",
		Email: "a@example.com", SuccessURL: "https://app/ok", CancelURL: "https://app/no", Recurring: true, TrialDays: 7,
		Metadata: map[string]string{"owner": "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	if co.ID != "cs_1" || co.URL != "https://checkout.stripe.com/c/cs_1" {
		t.Fatalf("checkout %+v", co)
	}
	got := f.last()
	for k, v := range map[string]string{
		"mode": "subscription", "line_items[0][price]": "price_pro", "line_items[0][quantity]": "2",
		"client_reference_id": "chk1", "customer_email": "a@example.com", "managed_payments[enabled]": "true",
		"metadata[reference]": "chk1", "metadata[owner]": "u1", "subscription_data[metadata][reference]": "chk1",
		"subscription_data[trial_period_days]": "7", "success_url": "https://app/ok", "cancel_url": "https://app/no",
	} {
		if got.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, got.Get(k), v)
		}
	}
}

// A set first charge is a billing cycle anchor without proration, never a trial: Stripe's checkout then shows no
// "Try ...", charges nothing today and the full price on that day.
func TestCheckoutFirstChargeAt(t *testing.T) {
	s, f := newTest(t, configured, map[string]string{"POST /checkout/sessions": `{"id":"cs_3","url":"u"}`})
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	if _, err := s.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "price_pro", Reference: "chk3",
		SuccessURL: "https://app/ok", Recurring: true, TrialDays: 7, FirstChargeAt: at}); err != nil {
		t.Fatal(err)
	}
	got := f.last()
	if got.Get("subscription_data[billing_cycle_anchor]") != strconv.FormatInt(at.Unix(), 10) ||
		got.Get("subscription_data[proration_behavior]") != "none" || got.Has("subscription_data[trial_period_days]") {
		t.Fatalf("params %v", got)
	}
}

func TestCheckoutOrderWithoutManagedPayments(t *testing.T) {
	set := configured
	set.ManagedPayments = false
	s, f := newTest(t, set, map[string]string{"POST /checkout/sessions": `{"id":"cs_2","url":"u"}`})
	if _, err := s.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "price_life", Reference: "chk2",
		Customer: "cus_9", SuccessURL: "https://app/ok", Discount: "promo_X"}); err != nil {
		t.Fatal(err)
	}
	got := f.last()
	if got.Get("mode") != "payment" || got.Get("customer") != "cus_9" || got.Has("customer_creation") ||
		got.Has("managed_payments[enabled]") || got.Get("payment_intent_data[metadata][reference]") != "chk2" ||
		got.Get("discounts[0][promotion_code]") != "promo_X" || got.Has("customer_email") {
		t.Fatalf("form %v", got)
	}
}

func TestNotConfigured(t *testing.T) {
	s, _ := newTest(t, Settings{}, nil)
	_, err := s.Checkout(context.Background(), paymentsv1.CheckoutInput{Price: "p"})
	if err != paymentsv1.ErrNotConfigured {
		t.Fatalf("err %v", err)
	}
	info, _ := s.Info(context.Background())
	if info.Configured || info.Sandbox || info.MerchantOfRecord {
		t.Fatalf("info %+v", info)
	}
}

const subJSON = `{"id":"sub_1","status":%q,"created":1700000000,"cancel_at_period_end":%v,"cancel_at":%d,"ended_at":%d,
 "customer":{"id":"cus_1","email":"a@example.com"},"metadata":{"reference":"chk1"},"latest_invoice":"in_1",
 "items":{"data":[{"id":"si_1","quantity":3,"price":{"id":"price_pro"},"current_period_end":1702592000}]}}`

func TestSubscriptionStatuses(t *testing.T) {
	period := time.Unix(1702592000, 0).UTC()
	for _, c := range []struct {
		status      string
		atPeriodEnd bool
		cancelAt    int64
		endedAt     int64
		want        string
		renews      bool
		ends        *time.Time
	}{
		{"active", false, 0, 0, paymentsv1.Active, true, nil},
		{"trialing", false, 0, 0, paymentsv1.Trialing, true, nil},
		{"active", true, 0, 0, paymentsv1.Cancelling, false, &period},
		{"active", false, 1701000000, 0, paymentsv1.Cancelling, false, unix(1701000000)},
		{"past_due", false, 0, 0, paymentsv1.PastDue, true, nil},
		{"unpaid", false, 0, 0, paymentsv1.Unpaid, false, nil},
		{"incomplete", false, 0, 0, paymentsv1.Unpaid, false, nil},
		{"paused", false, 0, 0, paymentsv1.Paused, false, nil},
		{"canceled", false, 0, 1701500000, paymentsv1.Ended, false, unix(1701500000)},
	} {
		s, _ := newTest(t, configured, map[string]string{
			"GET /subscriptions/sub_1": fmt.Sprintf(subJSON, c.status, c.atPeriodEnd, c.cancelAt, c.endedAt),
		})
		sub, err := s.Subscription(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_1"})
		if err != nil {
			t.Fatal(err)
		}
		if sub.Status != c.want || (sub.RenewsAt != nil) != c.renews {
			t.Errorf("%s/%v: status %s renews %v", c.status, c.atPeriodEnd, sub.Status, sub.RenewsAt)
		}
		if (c.ends == nil) != (sub.EndsAt == nil) || (c.ends != nil && !c.ends.Equal(*sub.EndsAt)) {
			t.Errorf("%s: ends %v, want %v", c.status, sub.EndsAt, c.ends)
		}
		if sub.Price != "price_pro" || sub.Quantity != 3 || sub.Customer != "cus_1" || sub.Email != "a@example.com" ||
			sub.Reference != "chk1" || len(sub.Raw) == 0 {
			t.Errorf("sub %+v", sub)
		}
	}
}

func TestOrder(t *testing.T) {
	s, _ := newTest(t, configured, map[string]string{
		"GET /checkout/sessions": `{"data":[{"id":"cs_3","mode":"payment","client_reference_id":"chk3","customer":"cus_3",
			"customer_details":{"email":"b@example.com"},"amount_total":4900,"currency":"usd","created":1700000000,
			"line_items":{"data":[{"quantity":1,"price":{"id":"price_life"}}]}}]}`,
		"GET /payment_intents/pi_3": `{"id":"pi_3","latest_charge":{"id":"ch_3","amount":4900,"amount_refunded":1000}}`,
	})
	o, err := s.Order(context.Background(), paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "pi_3"})
	if err != nil {
		t.Fatal(err)
	}
	if o.ID != "pi_3" || o.Price != "price_life" || o.Quantity != 1 || o.Status != paymentsv1.PartiallyRefunded ||
		o.Email != "b@example.com" || o.Customer != "cus_3" || o.Reference != "chk3" || o.Amount.Amount != 4900 {
		t.Fatalf("order %+v", o)
	}
}

func TestSetQuantityUsesTheItem(t *testing.T) {
	s, f := newTest(t, configured, map[string]string{
		"GET /subscriptions/sub_1":  fmt.Sprintf(subJSON, "active", false, 0, 0),
		"POST /subscriptions/sub_1": `{}`,
	})
	if _, err := s.SetQuantity(context.Background(), paymentsv1.QuantityInput{ID: "sub_1", Quantity: 5,
		Proration: paymentsv1.ProrateNextPeriod}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	post := f.forms[1]
	f.mu.Unlock()
	if post.Get("items[0][id]") != "si_1" || post.Get("items[0][quantity]") != "5" || post.Get("proration_behavior") != "create_prorations" {
		t.Fatalf("form %v", post)
	}
}

func TestNotFoundIs404(t *testing.T) {
	s, _ := newTest(t, configured, nil)
	_, err := s.Price(context.Background(), paymentsv1.PriceRef{Price: "price_nope"})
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

func sign(body []byte, secret string, at time.Time) string {
	ts := fmt.Sprint(at.Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func webhook(s *Stripe, body string, sig string) (paymentsv1.Events, error) {
	h := http.Header{}
	h.Set("Stripe-Signature", sig)
	return s.ParseWebhook(context.Background(), extkit.RawIn{Body: bytes.NewBufferString(body), Header: h})
}

func TestWebhookSignature(t *testing.T) {
	s, _ := newTest(t, configured, nil)
	body := `{"id":"evt_1","type":"customer.subscription.updated","created":1700000000,"data":{"object":{"id":"sub_1"}}}`
	for name, sig := range map[string]string{
		"wrong secret": sign([]byte(body), "whsec_other", time.Now()),
		"too old":      sign([]byte(body), testSecret, time.Now().Add(-10*time.Minute)),
		"missing":      "",
		"garbage":      "t=abc,v1=zz",
	} {
		if _, err := webhook(s, body, sig); err != paymentsv1.ErrBadSignature {
			t.Errorf("%s: err %v", name, err)
		}
	}
	evs, err := webhook(s, body, sign([]byte(body), testSecret, time.Now()))
	if err != nil || len(evs.Events) != 1 {
		t.Fatalf("evs %v err %v", evs, err)
	}
	ev := evs.Events[0]
	if ev.Kind != paymentsv1.SubscriptionChanged || ev.About.ID != "sub_1" || ev.ID != "evt_1" || ev.At.Unix() != 1700000000 {
		t.Fatalf("event %+v", ev)
	}
}

func TestWebhookEvents(t *testing.T) {
	s, _ := newTest(t, configured, map[string]string{
		"GET /checkout/sessions": `{"data":[{"id":"cs_3","mode":"payment","client_reference_id":"chk3"}]}`,
	})
	for _, c := range []struct {
		typ, obj string
		kind     string
		about    paymentsv1.Ref
		ref      string
	}{
		{"checkout.session.completed", `{"mode":"subscription","payment_status":"paid","subscription":"sub_1","client_reference_id":"chk1","customer_details":{"email":"a@example.com"}}`,
			paymentsv1.CheckoutCompleted, paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_1"}, "chk1"},
		{"checkout.session.completed", `{"mode":"payment","payment_status":"paid","payment_intent":"pi_3","client_reference_id":"chk3"}`,
			paymentsv1.CheckoutCompleted, paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "pi_3"}, "chk3"},
		{"checkout.session.completed", `{"mode":"payment","payment_status":"unpaid","payment_intent":"pi_3"}`, "", paymentsv1.Ref{}, ""},
		{"invoice.paid", `{"parent":{"subscription_details":{"subscription":"sub_1"}}}`,
			paymentsv1.PaymentSucceeded, paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_1"}, ""},
		{"invoice.payment_failed", `{"subscription":"sub_2"}`,
			paymentsv1.PaymentFailed, paymentsv1.Ref{Kind: paymentsv1.KindSubscription, ID: "sub_2"}, ""},
		{"charge.refunded", `{"payment_intent":"pi_3"}`,
			paymentsv1.OrderRefunded, paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "pi_3"}, "chk3"},
		{"charge.dispute.created", `{"payment_intent":"pi_3"}`,
			paymentsv1.DisputeOpened, paymentsv1.Ref{Kind: paymentsv1.KindOrder, ID: "pi_3"}, "chk3"},
		{"product.created", `{"id":"prod_1"}`, "", paymentsv1.Ref{}, ""},
	} {
		body, _ := json.Marshal(map[string]any{"id": "evt", "type": c.typ, "data": map[string]any{"object": json.RawMessage(c.obj)}})
		evs, err := webhook(s, string(body), sign(body, testSecret, time.Now()))
		if err != nil {
			t.Fatalf("%s: %v", c.typ, err)
		}
		if c.kind == "" {
			if len(evs.Events) != 0 {
				t.Errorf("%s %s: want none, got %+v", c.typ, c.obj, evs.Events)
			}
			continue
		}
		if len(evs.Events) != 1 || evs.Events[0].Kind != c.kind || evs.Events[0].About != c.about || evs.Events[0].Reference != c.ref {
			t.Errorf("%s: got %+v", c.typ, evs.Events)
		}
	}
}

func TestRefundOnSubscriptionInvoiceIsNotAnOrder(t *testing.T) {
	s, _ := newTest(t, configured, map[string]string{"GET /checkout/sessions": `{"data":[]}`})
	body := []byte(`{"id":"evt","type":"charge.refunded","data":{"object":{"payment_intent":"pi_inv"}}}`)
	evs, err := webhook(s, string(body), sign(body, testSecret, time.Now()))
	if err != nil || len(evs.Events) != 0 {
		t.Fatalf("evs %v err %v", evs, err)
	}
}
