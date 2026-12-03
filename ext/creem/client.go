package creem

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
)

// LiveAPIBase is Creem's API; TestAPIBase is its test mode, for keys that start with creem_test_.
const (
	LiveAPIBase = "https://api.creem.io"
	TestAPIBase = "https://test-api.creem.io"
)

// apiError is an error Creem answered with.
type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("creem: %s (%d %s)", e.Message, e.Status, e.Code)
}

// call makes one Creem API request with the saved key and decodes the answer into out.
func (c *Creem) call(ctx context.Context, method, path string, q url.Values, body, out any) error {
	set, err := c.settings()
	if err != nil {
		return err
	}
	if set.APIKey == "" {
		return paymentsv1.ErrNotConfigured
	}
	return c.callWith(ctx, set.APIKey, method, path, q, body, out)
}

// callWith makes one request: q is the query, body (when not nil) is sent as JSON.
func (c *Creem) callWith(ctx context.Context, key, method, path string, q url.Values, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	u := c.baseFor(key) + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", key)
	req.Header.Set("Accept", "application/json")
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("creem: %s %s: %w", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("creem: %s %s: %w", method, path, err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		// Creem docs: errors are {"trace_id", "status", "error", "message": ["..."]}.
		var e struct {
			Error   string          `json:"error"`
			Message json.RawMessage `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := messageOf(e.Message)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		if msg == "" {
			msg = http.StatusText(res.StatusCode)
		}
		return &apiError{Status: res.StatusCode, Code: e.Error, Message: msg}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// messageOf reads an error's message, a list of strings or one string.
func messageOf(raw json.RawMessage) string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return strings.Join(list, "; ")
	}
	var one string
	_ = json.Unmarshal(raw, &one)
	return one
}

// notFound turns Creem's 404 into one the dashboard shows as is.
func notFound(err error) error {
	if e, ok := err.(*apiError); ok && e.Status == http.StatusNotFound {
		return &extkit.Error{Code: "not_found", Message: e.Message, Status: 404}
	}
	return err
}

// --- the parts of Creem's objects we read ----------------------------------------------------------------------

// idOrObject is a field Creem sends as an id, or as the object.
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

// email is the customer's email when Creem sent the customer object.
func (x idOrObject) email() string {
	var cu customer
	if x.Raw != nil && json.Unmarshal(x.Raw, &cu) == nil {
		return cu.Email
	}
	return ""
}

// meta is Creem's metadata: values are strings or numbers, read as strings.
type meta map[string]string

func (m *meta) UnmarshalJSON(b []byte) error {
	var in map[string]any
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	if in == nil {
		*m = nil
		return nil
	}
	out := meta{}
	for k, v := range in {
		switch v := v.(type) {
		case string:
			out[k] = v
		case nil:
		default:
			b, _ := json.Marshal(v)
			out[k] = string(b)
		}
	}
	*m = out
	return nil
}

type customer struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type product struct {
	ID                     string  `json:"id"`
	Name                   string  `json:"name"`
	Price                  float64 `json:"price"`
	Currency               string  `json:"currency"`
	BillingType            string  `json:"billing_type"`   // recurring, onetime
	BillingPeriod          string  `json:"billing_period"` // every-month, every-year, once, ...
	RecurringInterval      string  `json:"recurring_interval"`
	RecurringIntervalCount int     `json:"recurring_interval_count"`
	Status                 string  `json:"status"`
}

type subscription struct {
	ID       string     `json:"id"`
	Status   string     `json:"status"`
	Product  idOrObject `json:"product"`
	Customer idOrObject `json:"customer"`
	Items    []struct {
		ID        string  `json:"id"`
		ProductID string  `json:"product_id"`
		PriceID   string  `json:"price_id"`
		Units     float64 `json:"units"`
	} `json:"items"`
	LastTransactionID    string      `json:"last_transaction_id"`
	LastTransaction      *idOrObject `json:"last_transaction"`
	CurrentPeriodEndDate string      `json:"current_period_end_date"`
	CanceledAt           string      `json:"canceled_at"`
	CreatedAt            string      `json:"created_at"`
	Metadata             meta        `json:"metadata"`
}

type order struct {
	ID          string  `json:"id"`
	Customer    string  `json:"customer"`
	Product     string  `json:"product"`
	Transaction string  `json:"transaction"`
	Amount      float64 `json:"amount"`
	AmountPaid  float64 `json:"amount_paid"`
	Currency    string  `json:"currency"`
	FxCurrency  string  `json:"fx_currency"`
	Status      string  `json:"status"` // pending, paid
	Type        string  `json:"type"`   // recurring, onetime
	CreatedAt   string  `json:"created_at"`
}

type checkout struct {
	ID           string     `json:"id"`
	Status       string     `json:"status"` // pending, processing, completed, expired
	RequestID    string     `json:"request_id"`
	Product      idOrObject `json:"product"`
	Units        float64    `json:"units"`
	Order        *order     `json:"order"`
	Subscription idOrObject `json:"subscription"`
	Customer     idOrObject `json:"customer"`
	CheckoutURL  string     `json:"checkout_url"`
	Metadata     meta       `json:"metadata"`
}

// reference is billing's checkout id: the request_id, or the reference in the metadata.
func (c checkout) reference() string {
	if c.RequestID != "" {
		return c.RequestID
	}
	return c.Metadata["reference"]
}

type transaction struct {
	ID             string  `json:"id"`
	Status         string  `json:"status"` // pending, paid, refunded, partialRefund, chargedBack, ...
	Amount         float64 `json:"amount"`
	RefundedAmount float64 `json:"refunded_amount"`
	Order          string  `json:"order"`
	Subscription   string  `json:"subscription"`
}

// iso reads one of Creem's ISO 8601 dates; nil when empty or unreadable.
func iso(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

// millis reads one of Creem's timestamps in milliseconds.
func millis(ms int64) *time.Time {
	if ms <= 0 {
		return nil
	}
	t := time.UnixMilli(ms).UTC()
	return &t
}

func cents(f float64) int64 { return int64(math.Round(f)) }

func units(f float64) int {
	if f < 1 {
		return 1
	}
	return int(math.Round(f))
}
