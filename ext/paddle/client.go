package paddle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
)

// Paddle's API, live and sandbox. A sandbox is its own Paddle account with its own keys (pdl_sdbx_apikey_...).
const (
	LiveAPIBase    = "https://api.paddle.com"
	SandboxAPIBase = "https://sandbox-api.paddle.com"
)

// APIVersion is the Paddle-Version header every request sends.
const APIVersion = "1"

// apiError is an error Paddle answered with.
type apiError struct {
	Status int
	Code   string
	Detail string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("paddle: %s (%d %s)", e.Detail, e.Status, e.Code)
}

// call makes one Paddle API request: body (when not nil) goes as JSON, and the answer's "data" decodes into out.
func (p *Paddle) call(ctx context.Context, method, path string, query url.Values, body, out any) error {
	set, err := p.settings()
	if err != nil {
		return err
	}
	if set.APIKey == "" {
		return paymentsv1.ErrNotConfigured
	}
	return p.callWith(ctx, set, method, path, query, body, out)
}

func (p *Paddle) callWith(ctx context.Context, set Settings, method, path string, query url.Values, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	u := p.base(set) + path
	if len(query) > 0 {
		u += "?" + query.Encode()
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
	req.Header.Set("Authorization", "Bearer "+set.APIKey)
	req.Header.Set("Paddle-Version", APIVersion)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := p.http.Do(req)
	if err != nil {
		return fmt.Errorf("paddle: %s %s: %w", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("paddle: %s %s: %w", method, path, err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Error struct{ Code, Detail string } `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error.Detail == "" {
			e.Error.Detail = strings.TrimSpace(string(raw))
		}
		return &apiError{Status: res.StatusCode, Code: e.Error.Code, Detail: e.Error.Detail}
	}
	if out == nil {
		return nil
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if raw, ok := out.(*json.RawMessage); ok {
		*raw = env.Data
		return nil
	}
	return json.Unmarshal(env.Data, out)
}

// notFound turns Paddle's 404 into one the dashboard shows as is.
func notFound(err error) error {
	if e, ok := err.(*apiError); ok && e.Status == http.StatusNotFound {
		return &extkit.Error{Code: "not_found", Message: e.Detail, Status: 404}
	}
	return err
}

// --- the parts of Paddle's objects we read ---------------------------------------------------------------------

type item struct {
	Quantity int `json:"quantity"`
	Price    struct {
		ID string `json:"id"`
	} `json:"price"`
}

type subscription struct {
	ID              string         `json:"id"`
	Status          string         `json:"status"` // active, canceled, past_due, paused, trialing
	CustomerID      string         `json:"customer_id"`
	CreatedAt       *time.Time     `json:"created_at"`
	NextBilledAt    *time.Time     `json:"next_billed_at"`
	CanceledAt      *time.Time     `json:"canceled_at"`
	CustomData      map[string]any `json:"custom_data"`
	Items           []item         `json:"items"`
	ScheduledChange *struct {
		Action      string     `json:"action"` // cancel, pause, resume
		EffectiveAt *time.Time `json:"effective_at"`
	} `json:"scheduled_change"`
	CurrentBillingPeriod *struct {
		EndsAt *time.Time `json:"ends_at"`
	} `json:"current_billing_period"`
}

type transaction struct {
	ID             string         `json:"id"`
	Status         string         `json:"status"` // draft, ready, billed, paid, completed, canceled, past_due
	SubscriptionID string         `json:"subscription_id"`
	CustomerID     string         `json:"customer_id"`
	Origin         string         `json:"origin"`
	CurrencyCode   string         `json:"currency_code"`
	CustomData     map[string]any `json:"custom_data"`
	CreatedAt      *time.Time     `json:"created_at"`
	Items          []item         `json:"items"`
	Customer       *struct {
		Email string `json:"email"`
	} `json:"customer"` // with include=customer
	Details struct {
		Totals struct {
			GrandTotal string `json:"grand_total"`
		} `json:"totals"`
		LineItems []struct {
			ID string `json:"id"`
		} `json:"line_items"`
	} `json:"details"`
	Checkout *struct {
		URL string `json:"url"`
	} `json:"checkout"`
}

type adjustment struct {
	ID             string `json:"id"`
	Action         string `json:"action"` // refund, chargeback, chargeback_reverse, credit, ...
	Status         string `json:"status"` // pending_approval, approved, rejected, reversed
	TransactionID  string `json:"transaction_id"`
	SubscriptionID string `json:"subscription_id"`
	Totals         struct {
		Total string `json:"total"`
	} `json:"totals"`
}

// strings turns custom_data into string metadata (Paddle keeps any JSON there; billing writes strings).
func stringMap(m map[string]any) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if s, ok := v.(string); ok {
			out[k] = s
		} else if b, err := json.Marshal(v); err == nil {
			out[k] = string(b)
		}
	}
	return out
}

func amount(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}
