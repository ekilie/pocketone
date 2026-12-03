package stripe_test

import (
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"pocketone.dev/ext/billing"
	paymentsv1 "pocketone.dev/ext/contracts/payments/v1"
	"pocketone.dev/ext/extkit"
	"pocketone.dev/ext/extkit/conformance"
	"pocketone.dev/ext/settings"
	"pocketone.dev/ext/stripe"
)

func TestConformance(t *testing.T) {
	conformance.Run(t, func() extkit.Extension { return stripe.New(stripe.Config{}) })
}

// TestWithBilling sets Stripe up beside Billing, as every app that uses it does.
func TestWithBilling(t *testing.T) {
	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	exts := []extkit.Extension{settings.New(), billing.New(billing.Config{}), stripe.New(stripe.Config{})}
	if _, err := extkit.Setup(app, exts, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := paymentsv1.Contract.Get(app, stripe.Name); !ok {
		t.Fatal("stripe isn't a payments/v1 processor")
	}
}
