# Amazon SES changelog

Changes to `ext/ses`, newest first. A user-visible change adds its line under `## Unreleased` in the same
commit. Each PocketOne release raises this extension's `version:` when there's something under `## Unreleased` and
renames the section to that version ([Changelogs](../../docs/extensions.md#changelogs)).

## Unreleased

### Added

- New extension: Amazon SES bounces and complaints, received through SNS at `mail.feedback.ses/v1` and raised as
  mail.feedback/v1 events (soft bounces too, marked not permanent), with the original message's headers. Takes over
  the SES endpoint Bulk Mail used to have.
