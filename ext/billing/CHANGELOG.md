# Billing changelog

Changes to `ext/billing`, newest first. A user-visible change adds its line under `## Unreleased` in the same
commit. Each PocketOne release raises this extension's `version:` when there's something under `## Unreleased` and
renames the section to that version ([Changelogs](../../docs/extensions.md#changelogs)).

## Unreleased

## 0.0.1 (2026-12-03)

- New: Billing sells subscriptions and one-time purchases through any payments/v1 processor, with products,
  checkout (signed in or pay-first), webhooks that re-read the processor, entitlements, manual grants, a daily
  reconcile, and a Billing page in the dashboard.
- New: `$billing` in page code and pb_hooks (entitlements, items, checkout, portal), acting as the auth record it's
  given, and a Billing section on pocketone.dev with guides for checkout, pay first, entitlements and processors.

