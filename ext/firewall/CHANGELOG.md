# Firewall changelog

Changes to `ext/firewall`, newest first. A user-visible change adds its line under `## Unreleased` in the same
commit. Each PocketOne release raises this extension's `version:` when there's something under `## Unreleased` and
renames the section to that version ([Changelogs](../../docs/extensions.md#changelogs)).

## Unreleased

## 0.0.2 (2026-12-03)

### Changed

- CORS preflights (`OPTIONS` with `Origin` and `Access-Control-Request-Method`) no longer count toward the hourly rate limits, as on PocketHost's old Node firewall. A browser app calling an instance cross-origin sends one before most API calls, so it was getting about half its hourly budget, and a rate-limited preflight shows up in the browser as a network error. Preflights still take a concurrency slot, and a bare `OPTIONS` still counts.

## 0.0.1 (2026-11-24)

### Fixed

- An instance's own `extensions.firewall` settings (rate limits, trusted IPs) now apply when its host gets instances from a remote source such as a mothership: they crossed the wire under Go field names and were dropped, so every instance got the default limits. Settings under unknown names are now logged once per instance instead of silently ignored.

