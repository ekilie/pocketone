package stripe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
)

// APIVersion is the Stripe API version every request pins. Managed Payments needs 2025-03-31.basil or later; from
// basil on, a subscription's period is on each item and an invoice's subscription is under parent.
const APIVersion = "2026-04-22.dahlia"

// DefaultAPIBase is Stripe's API.
const DefaultAPIBase = "https://api.stripe.com/v1"

// apiError is an error Stripe answered with.
type apiError struct {
	Status  int
	Type    string
	Code    string
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("stripe: %s (%d %s)", e.Message, e.Status, e.Code)
}

// params is a Stripe form body or query: keys in Stripe's bracket form ("line_items[0][price]").
type params map[string]string

func (p params) encode() string {
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		if b.Len() > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(k))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(p[k]))
	}
	return b.String()
}

// meta adds a map as prefix[key]=value.
func (p params) meta(prefix string, m map[string]string) {
	for k, v := range m {
		p[prefix+"["+k+"]"] = v
	}
}

// call makes one Stripe API request and decodes the answer into out.
func (s *Stripe) call(ctx context.Context, method, path string, p params, out any) error {
	set, err := s.settings()
	if err != nil {
		return err
	}
	if set.SecretKey == "" {
		return paymentsv1.ErrNotConfigured
	}
	return s.callWith(ctx, set.SecretKey, method, path, p, out)
}

func (s *Stripe) callWith(ctx context.Context, key, method, path string, p params, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	u := s.base + path
	var body io.Reader
	if method == http.MethodGet || method == http.MethodDelete {
		if len(p) > 0 {
			u += "?" + p.encode()
		}
	} else {
		body = strings.NewReader(p.encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Stripe-Version", APIVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("stripe: %s %s: %w", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("stripe: %s %s: %w", method, path, err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Error struct{ Type, Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error.Message == "" {
			e.Error.Message = strings.TrimSpace(string(raw))
		}
		return &apiError{Status: res.StatusCode, Type: e.Error.Type, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// notFound turns Stripe's "No such ..." into a 404 the dashboard shows as is.
func notFound(err error) error {
	if e, ok := err.(*apiError); ok && e.Status == http.StatusNotFound {
		return &extkit.Error{Code: "not_found", Message: e.Message, Status: 404}
	}
	return err
}

// --- the parts of Stripe's objects we read ---------------------------------------------------------------------

// idOrObject is a field Stripe sends as an id, or as the object when expanded.
type idOrObject struct {
	ID  string
	Raw json.RawMessage
}

func (x *idOrObject) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &x.ID)
	}
	if string(b) == "null" {
		return nil
	}
	x.Raw = append(json.RawMessage(nil), b...)
	var o struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	x.ID = o.ID
	return nil
}

type price struct {
	ID         string                     `json:"id"`
	Nickname   string                     `json:"nickname"`
	Type       string                     `json:"type"` // one_time, recurring
	Active     bool                       `json:"active"`
	UnitAmount int64                      `json:"unit_amount"`
	Currency   string                     `json:"currency"`
	Recurring  *struct{ Interval string } `json:"recurring"`
	Product    idOrObject                 `json:"product"`
}

type subscription struct {
	ID                string            `json:"id"`
	Status            string            `json:"status"`
	Customer          idOrObject        `json:"customer"`
	Created           int64             `json:"created"`
	CancelAt          int64             `json:"cancel_at"`
	CancelAtPeriodEnd bool              `json:"cancel_at_period_end"`
	EndedAt           int64             `json:"ended_at"`
	TrialEnd          int64             `json:"trial_end"`
	LatestInvoice     idOrObject        `json:"latest_invoice"`
	Metadata          map[string]string `json:"metadata"`
	Items             struct {
		Data []struct {
			ID               string `json:"id"`
			Quantity         int    `json:"quantity"`
			Price            price  `json:"price"`
			CurrentPeriodEnd int64  `json:"current_period_end"`
		} `json:"data"`
	} `json:"items"`
}

type customer struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type checkoutSession struct {
	ID                string                  `json:"id"`
	Mode              string                  `json:"mode"` // payment, subscription
	PaymentStatus     string                  `json:"payment_status"`
	Status            string                  `json:"status"`
	ClientReferenceID string                  `json:"client_reference_id"`
	Customer          idOrObject              `json:"customer"`
	CustomerEmail     string                  `json:"customer_email"`
	CustomerDetails   *struct{ Email string } `json:"customer_details"`
	Subscription      idOrObject              `json:"subscription"`
	PaymentIntent     idOrObject              `json:"payment_intent"`
	AmountTotal       int64                   `json:"amount_total"`
	Currency          string                  `json:"currency"`
	Created           int64                   `json:"created"`
	Metadata          map[string]string       `json:"metadata"`
	URL               string                  `json:"url"`
	LineItems         *struct {
		Data []struct {
			Quantity int   `json:"quantity"`
			Price    price `json:"price"`
		} `json:"data"`
	} `json:"line_items"`
}

func (c checkoutSession) email() string {
	if c.CustomerDetails != nil && c.CustomerDetails.Email != "" {
		return c.CustomerDetails.Email
	}
	return c.CustomerEmail
}

type charge struct {
	ID             string     `json:"id"`
	Amount         int64      `json:"amount"`
	AmountRefunded int64      `json:"amount_refunded"`
	Refunded       bool       `json:"refunded"`
	Disputed       bool       `json:"disputed"`
	PaymentIntent  idOrObject `json:"payment_intent"`
}

type paymentIntent struct {
	ID           string     `json:"id"`
	Status       string     `json:"status"`
	LatestCharge idOrObject `json:"latest_charge"`
}

type list[T any] struct {
	Data    []T  `json:"data"`
	HasMore bool `json:"has_more"`
}

func unix(t int64) *time.Time {
	if t <= 0 {
		return nil
	}
	v := time.Unix(t, 0).UTC()
	return &v
}

func itoa(n int) string { return strconv.Itoa(n) }
