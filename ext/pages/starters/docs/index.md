---
title: Starter kits
description: The Pages starter kits - from a one-page site to sign-in, realtime, a docs site and an ask-your-docs app - and how to start an app from one.
path: /docs/starters
section: How-to guides
---

# Starter kits

A starter kit is a whole PocketOne app to begin from: a `pb_pages` folder (and sometimes migrations), written in
TypeScript with [ETS templates](../../docs/ets.md), run by the stock `pocketone` binary with no build step.
Start an app from one, then run it:

```bash
pocketone pages create myapp --starter <kit>
cd myapp
pocketone superuser upsert you@example.com <password> --dir ./pb_data
pocketone serve --dir ./pb_data
```

`pocketone pages create myapp` with no `--starter` uses **minimal**, and `pocketone pages starters` lists the kits. The
folder must not exist yet.

<!-- docs-trees -->

Everything in the [Pages docs](../../docs/index.md) applies to an app made from a kit; each kit's page lists its
files and what each one does.
