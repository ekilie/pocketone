package billing_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"pocketone.dev/ext/billing"
	billingv1 "pocketone.dev/ext/contracts/billing/v1"
	"pocketone.dev/ext/extkit"
	"pocketone.dev/ext/extkit/js"
	"pocketone.dev/ext/jsvm"
)

const jsHooks = `onRecordCreate(async (e) => {
  const user = $app.findAuthRecordByEmail("users", "buyer@example.com")
  const ent = $billing.entitlements(user)
  const entAsync = await $billing.entitlements.async(user)
  const items = $billing.items(user).map((i) => i.product)
  const itemsAsync = (await $billing.items.async(user)).length
  const co = await $billing.checkout.async(user, { product: "pro", quantity: 2 })
  let signedOut = ""
  try { $billing.checkout(null, { product: "pro" }) } catch (err) { signedOut = String(err) }
  let notRecord = ""
  try { $billing.items({}) } catch (err) { notRecord = String(err) }
  e.record.set("result", JSON.stringify({ totals: ent.totals, asyncTotals: entAsync.totals, items, itemsAsync,
    url: co.url, processor: co.processor, signedOut, notRecord }))
  e.next()
}, "probes")
`

// $billing in pb_hooks acts as the record it's given, sync and async.
func TestJS(t *testing.T) {
	e := setup(t)
	if _, err := e.api.Grant(t.Context(), extkit.Internal, billingv1.GrantInput{Owner: e.user.Id, Product: "team", Quantity: 2}); err != nil {
		t.Fatal(err)
	}
	c := core.NewBaseCollection("probes")
	c.Fields.Add(&core.TextField{Name: "result", Max: 10000})
	if err := e.app.Save(c); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "pb_hooks")
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "main.pb.js"), []byte(jsHooks), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := jsvm.Register(e.app, jsvm.Config{HooksDir: dir, OnInit: func(rt js.Runtime) { billing.New(billing.Config{}).BindJS(e.app, rt) }}); err != nil {
		t.Fatal(err)
	}
	if err := e.app.OnBootstrap().Trigger(&core.BootstrapEvent{App: e.app}, func(*core.BootstrapEvent) error { return nil }); err != nil {
		t.Fatal(err)
	}
	r := core.NewRecord(c)
	if err := e.app.Save(r); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Totals, AsyncTotals  map[string]float64
		Items                []string
		ItemsAsync           int
		URL, Processor       string
		SignedOut, NotRecord string
	}
	if err := json.Unmarshal([]byte(r.GetString("result")), &out); err != nil {
		t.Fatalf("result %q: %v", r.GetString("result"), err)
	}
	if out.Totals["instances"] != 10 || out.AsyncTotals["seats"] != 2 || strings.Join(out.Items, ",") != "team" || out.ItemsAsync != 1 {
		t.Fatalf("reads: %+v", out)
	}
	if out.URL == "" || out.Processor != "fake" || len(e.proc.checkouts) != 1 {
		t.Fatalf("checkout: %+v", out)
	}
	if !strings.Contains(out.SignedOut, "sign") || !strings.Contains(out.NotRecord, "auth record") {
		t.Fatalf("errors: %+v", out)
	}
}
