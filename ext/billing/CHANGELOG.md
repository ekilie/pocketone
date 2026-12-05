# Billing changelog

Changes to `ext/billing`, newest first. A user-visible change adds its line under `## Unreleased` ### Added

- `CheckoutServer.FirstChargeAt`: a checkout from the app's Go code can charge nothing today and the full price on a
  given day without calling it a trial, such as moving a customer whose old plan renews then.

in the same
commit. Each PocketOne release raises this extension's `version:` when there's something under `## Unreleased` and
renames the section to that version ([Changelogs](../../docs/extensions.md#changelogs)).

## Unreleased

### Upgrading

1. The first start renames `_billing_products` to `_billing_skus` (and `product` on items and checkouts to `sku`),
   checks that each processor copied its ids from `prices` into its own collection (`_stripe_skus`, ...), and drops
   `prices`. If `prices` names a processor that isn't installed, the start stops and lists those ids: install that
   processor, or clear them from `_billing_products.prices`, and start again.
2. Checkout and plan calls send `sku`: `{"sku": "pro"}`, `$billing.checkout(auth, { sku: "pro" })`. Items carry `sku`.
3. Go: `CheckoutInput.SKU`, `PlanInput.SKU`, `GrantInput.SKU`, `Item.SKU`, `billingv1.SKURef`,
   `billingv1.ErrUnknownSKU` (code `unknown_sku`). Code that read `_billing_products` reads `_billing_skus`; code that
   read `prices` asks the processor (`PriceFor`, `SKUFor`).

### Changed

- Products are **SKUs** (Billing → SKUs). Each processor keeps its own prices for them, where a SKU can have several:
  the one marked `sells` takes new checkouts, older ones keep mapping their renewals. Billing → SKUs checks every
  price when it opens and links to each processor's prices.

### Added

- New: a checkout started from Go can set `Server`: a free trial (`TrialDays`), metadata for the processor's
  purchase, and `AllowOffSalePurchase` for a product that's off sale, to move a customer from another processor
  without charging them twice. The wire and `$billing` never carry it.

### Fixed

- `portal`, `items`, `entitlements`, `cancel`, `resume`, `quantity` and `plan` are `signed-in`, not `anyone`: a token now needs the `billing` scope for them (`billing:read` for `items` and `entitlements`). Before, over MCP, a superuser token scoped to anything else could read or change any owner's billing.

## 0.0.1 (2026-12-03)

- New: Billing sells subscriptions and one-time purchases through any payments/v1 processor, with products,
  checkout (signed in or pay-first), webhooks that re-read the processor, entitlements, manual grants, a daily
  reconcile, and a Billing page in the dashboard.
- New: `$billing` in page code and pb_hooks (entitlements, items, checkout, portal), acting as the auth record it's
  given, and a Billing section on pocketone.dev with guides for checkout, pay first, entitlements and processors.

