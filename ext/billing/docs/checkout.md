---
title: "Selling: checkout"
description: "Start a checkout from page code, the browser or Go; send buyers back to your app; let visitors pay before they have an account."
---

# Selling: checkout

A checkout sells one product to one buyer. Your app asks Billing for a checkout, sends the browser to the URL it
returns, and the buyer pays on the processor's page. The processor's webhook tells Billing, Billing reads the purchase
back, and the buyer's item and entitlements are there by the time they land on your success page, or moments after.

## From page code

`$billing` acts as the auth record you give it, with that user's rights. In [Pages](../../pages/docs/overview.md),
that's `ctx.auth`:

```ts
// pb_pages/checkout/[product].ts: POST /checkout/pro starts a checkout for "pro"
module.exports = {
  async post(ctx) {
    if (!ctx.auth) return ctx.res.redirect('/login')
    const { url } = await $billing.checkout.async(ctx.auth, {
      product: ctx.params.product,
      quantity: 1,
      successUrl: 'https://example.com/welcome',
    })
    return ctx.res.redirect(url)
  },
}
```

```html
<form method="post" action="/checkout/pro"><button>Upgrade to Pro</button></form>
```

`checkout` and `portal` call the processor, so page code awaits their `.async` forms. `entitlements` and `items` read
your own database and are fine to call directly.

## From the browser

Billing's API is the [billing/v1](/docs/contracts/billing/v1) contract at `/api/_c/billing/v1/`. With the PocketBase
JS SDK, signed in:

```js
const { url } = await pb.send('/api/_c/billing/v1/checkout', {
  method: 'POST',
  body: { product: 'pro', quantity: 2 },
})
location.href = url
```

## From Go

```go
res, err := billingv1.Contract.Must(app).Checkout(ctx, auth, billingv1.CheckoutInput{Product: "pro", Quantity: 2})
// res.URL is where to send the browser
```

`billingv1` is `pocketone.dev/ext/contracts/billing/v1`; `auth` is the buyer's `extkit.Auth`.

## What a checkout takes

| Field | What it does |
|---|---|
| `product` | The product's key. |
| `quantity` | How many units; default 1. |
| `email` | Signed out: fills in the processor's form. |
| `discount` | A discount or promotion code the processor knows. |
| `successUrl`, `cancelUrl` | Where the buyer goes after paying or giving up. Default: Billing's settings. |

The result has `url` (send the browser there) and `processor` (which one took it).

## Pay first

With **Signed-out checkout (pay first)** on in Billing → Settings, a visitor can buy before signing up. Pass `null` as
the auth record:

```ts
// pb_pages/buy.ts
module.exports = {
  async post(ctx) {
    const { url } = await $billing.checkout.async(ctx.auth, { product: 'lifetime', email: ctx.req.body().email })
    return ctx.res.redirect(url)
  },
}
```

When the payment comes in, Billing gives the purchase to the user whose email matches the checkout email (ignoring
case). With **Create an account for a new buyer** on, a buyer with no account gets a new user record, with no
password. Your app welcomes them, for example with a sign-in link, from the `OnGuestPurchase` hook:

```go
billingv1.OnGuestPurchase(app).BindFunc(func(e *billingv1.GuestEvent) error {
	if e.Created {
		user, err := e.App.FindAuthRecordByEmail("users", e.Email)
		if err != nil {
			return err
		}
		if err := mails.SendRecordPasswordReset(e.App, user); err != nil {
			return err
		}
	}
	return e.Next()
})
```

With pay first off, a signed-out checkout is refused.

## After the checkout

The buyer lands on your success URL. The webhook usually arrives first; if it hasn't yet, show "Payment received,
setting up your account" and read entitlements again in a moment. Nothing your app does is needed for the purchase to
be recorded.
