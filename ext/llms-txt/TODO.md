# llms.txt: waiting on something else

## Pages lists its pages

**Waits on:** Pages' public page list, built with ext/sitemap-xml. On by default (Ben, 2026-12-05); a page opts out with front matter, the whole section with `+config`.

Pages adds `## Pages`: its static routes with each page's title (front matter, or the first heading), as llms.txt
link lists. Dynamic routes (`[id]`) and `_private` files never appear. ext/sitemap-xml needs the same list: Pages builds it once
and feeds both, and paths registered as private with robots.txt (`robotstxtv1.Private`: Pages' `+config` `private:`,
Settings) are left out of both, so a private page never shows up in llms.txt (pocketbrain `plans/robots-txt-sitemap-xml.md`).

## Billing lists what's for sale

**Waits on:** public SKU listings in billing/v1 (pocketbrain `plans/billing-sku-listings.md`).

Billing adds `## Pricing` from the SKUs an app lists publicly, opt-in.
