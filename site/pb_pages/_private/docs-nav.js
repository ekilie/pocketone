// Which docs nav a page shows:
//   - the pages of an extension's docs (ext/<name>/docs, copied to the `path:` their index.md names) show its nav,
//     (main)/_private/toc-<name>.md, when it has one; the deepest path wins (/docs/billing/stripe inside /docs/billing);
//   - every other extension page shows the Extensions nav (toc-extensions), and contract pages the Contracts nav
//     (toc-contracts), which the main nav's Extend PocketOne section slides into;
//   - the example apps (/docs/examples) show their own, hand-written nav (toc-examples);
//   - the JavaScript and Go API references show theirs (toc-javascript, toc-go, generated), and the REST API its own
//     (toc-rest, hand-written);
//   - everything else shows the main nav (toc).
// site/sync writes those navs and lists where each extension's docs sit in site-navs.js. The docs layouts load this with
// ctx.resolve, not as a +config.js plugin: a host loads plugins once, at start, so a deploy that changed one wouldn't
// take effect until a restart. assets/docs.js decides the same way which links change the nav.
//
//   const docsNav = ctx.resolve('docs-nav')(ctx)
//   docsNav.name  // '' for the main nav, 'contracts', 'extensions', 'examples', 'javascript', 'go', 'rest', 'starters', or an extension's name (its docs)
//   docsNav.toc   // the partial to include: 'toc' or 'toc-<name>'
//   docsNav.navs  // 'name=path,...': the extension docs with a nav of their own, for assets/docs.js
module.exports = (ctx) => {
  const mounts = Object.entries(ctx.resolve('site-navs')).filter(([, d]) => d.nav)
  const path = ctx.req.url.pathname.replace(/\/+$/, '')
  let name = ''
  let depth = 0
  for (const [n, d] of mounts) {
    if ((path === d.path || path.startsWith(d.path + '/')) && d.path.length > depth) [name, depth] = [n, d.path.length]
  }
  // extension docs can't go under these (site/sync's checkMount), so the order doesn't matter
  if (/^\/docs\/extensions(\/|$)/.test(path)) name = 'extensions'
  else if (/^\/docs\/contracts(\/|$)/.test(path)) name = 'contracts'
  else if (/^\/docs\/examples(\/|$)/.test(path)) name = 'examples'
  else if (/^\/docs\/reference\/javascript(\/|$)/.test(path)) name = 'javascript'
  else if (/^\/docs\/reference\/go(\/|$)/.test(path)) name = 'go'
  else if (/^\/docs\/rest(\/|$)/.test(path)) name = 'rest'
  else if (/^\/docs\/starters(\/|$)/.test(path)) name = 'starters'
  const navs = mounts.map(([n, d]) => `${n}=${d.path}`).join(',')
  return { name, navs, toc: name ? `toc-${name}` : 'toc' }
}
