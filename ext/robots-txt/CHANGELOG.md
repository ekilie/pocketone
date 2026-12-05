# robots.txt changelog

Changes to `ext/robots-txt`, newest first. A user-visible change adds its line under `## Unreleased` in the same
commit. Each PocketOne release raises this extension's `version:` when there's something under `## Unreleased` and
renames the section to that version ([Changelogs](../../docs/extensions.md#changelogs)).

## Unreleased

### Added

- A generated `/robots.txt`: the dashboard (`/_/`) closed, rules from extensions and `pb_hooks`
  (`$robotsTxt.add({ disallow })`), private paths (Settings, Pages' `+config` `private:`, `$robotsTxt.private`) kept
  out of search with `X-Robots-Tag: noindex`, a `Sitemap:` line, and a switch to block AI training crawlers. Dev mode
  and **Keep this app out of search results** send `noindex` everywhere. Your own `robots.txt` in `pb_public` or
  `pb_pages` answers instead. Off with `robots-txt: {enabled: false}`.
- A `Content-Signal` line in the `*` group (contentsignals.org): `search=yes, ai-input=yes, ai-train=yes` by default,
  `search=no` when the app is kept out of search, `ai-train=no` when AI training crawlers are blocked.
