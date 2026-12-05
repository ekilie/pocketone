# Bulk Mail changelog

Changes to `ext/bulkmail`, newest first. A user-visible change adds its line under `## Unreleased` in the same
commit. Each PocketOne release raises this extension's `version:` when there's something under `## Unreleased` and
renames the section to that version ([Changelogs](../../docs/extensions.md#changelogs)).

## Unreleased

### Added

- **Transactional (account notice)** on a campaign (`transactional`): no unsubscribe footer or `List-Unsubscribe`
  headers, and unsubscribed addresses still get it; bounced, complained and manually suppressed addresses are still
  skipped. For notices about someone's account or subscription. `bulkmail/v1` count takes `transactional` to count the
  same way. Existing campaigns collections get the field on start.
- **Repeat** (every day, 3 days, week, 2 weeks, 3 weeks or 30 days) and **Repeat until (UTC)** on a campaign (`repeat_days`, `repeat_until`): when a run starts,
  the next is scheduled as a new campaign with the same content and audience, so a reminder can go out every week
  until a date. Each run looks up its audience again. Existing campaigns collections get the new fields on start.

### Fixed

- A bounce or complaint that doesn't name its campaign (Amazon SES sends the original headers only when the identity
  has "Include original headers" on) is credited to the campaign that last mailed the address in the past week, so the
  suppression shows its campaign and the complaint brake can pause it. SES bounces that don't suppress (transient,
  undetermined) are logged.

## 0.0.2 (2026-12-03)

### Added

- **Links URL** setting (Settings → Mail → Bulk mail, `linksUrl`): the base of unsubscribe links and the feedback URLs,
  for an app whose Application URL doesn't reach its API.
- **Unverify accounts on a bounce or complaint** (Settings → Mail → Bulk mail, `unverifyOnFeedback`, off by
  default): a permanent bounce or a complaint also marks the accounts with that address unverified.

### Changed

- A campaign's vars are edited as a list (**New var**: name, type, value) instead of a JSON box; an SQL var gets
  its own query field.

### Fixed

- Recipients of a collection or view audience are looked up again just before sending: one deleted since the campaign
  was queued, or no longer matching its filter or view, is skipped instead of mailed.

## 0.0.1 (2026-11-24)

### Changed

- The settings are kept in the app's key-value store (kv/v1) under the private name `_bulkmail/settings`; the old
  `_params` row `bulkmail` moves there by itself the first time they're read, so unsubscribe links keep working.

### Fixed

- An address whose suppression check fails (a database error) is skipped and the error logged, instead of being
  mailed as if it weren't suppressed.

