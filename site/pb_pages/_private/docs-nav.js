// Which docs nav a page shows:
//   - the pages of a docs tree (<folder>/docs: an extension's docs, the starter kits, the example apps; copied to the
//     `path:` its index.md names) show its nav, (main)/_private/toc-<name>.md, when it has one; the deepest path wins
//     (/docs/billing/stripe inside /docs/billing);
//   - every other extension page, Writing an extension and How contracts work show the Extensions nav (toc-extensions),
//     and contract pages the Contracts nav (toc-contracts), the two the main nav's Extensions section slides into;
//   - the JavaScript and Go API references show theirs (toc-javascript, toc-go, generated), and the REST API its own
//     (toc-rest, hand-written);
//   - everything else shows the main nav (toc).
// site/sync writes those navs and lists where each docs tree sits in site-navs.js. The docs layouts load this with
// ctx.resolve, not as a +config.js plugin: a host loads plugins once, at start, so a deploy that changed one wouldn't
// take effect until a restart. assets/docs.js decides the same way which links change the nav.
//
//   const docsNav = ctx.resolve('docs-nav')(ctx)
//   docsNav.name  // '' for the main nav, 'contracts', 'extensions', 'javascript', 'go', 'rest', or a docs tree's name
//   docsNav.toc   // the partial to include: 'toc' or 'toc-<name>'
//   docsNav.navs  // 'name=path,...': the docs trees with a nav of their own, for assets/docs.js
module.exports = (ctx) => {
  const mounts = Object.entries(ctx.resolve('site-navs')).filter(([, d]) => d.nav)
  const path = ctx.req.url.pathname.replace(/\/+$/, '')
  let name = ''
  let depth = 0
  for (const [n, d] of mounts) {
    if ((path === d.path || path.startsWith(d.path + '/')) && d.path.length > depth) [name, depth] = [n, d.path.length]
  }
  // docs trees can't go under these (site/sync's checkMount), so the order doesn't matter
  if (/^\/docs\/(extensions|writing-an-extension|how-pocketone-fits-together)(\/|$)/.test(path)) name = 'extensions'
  else if (/^\/docs\/contracts(\/|$)/.test(path)) name = 'contracts'
  else if (/^\/docs\/reference\/javascript(\/|$)/.test(path)) name = 'javascript'
  else if (/^\/docs\/reference\/go(\/|$)/.test(path)) name = 'go'
  else if (/^\/docs\/rest(\/|$)/.test(path)) name = 'rest'
  const navs = mounts.map(([n, d]) => `${n}=${d.path}`).join(',')
  return { name, navs, toc: name ? `toc-${name}` : 'toc' }
}
