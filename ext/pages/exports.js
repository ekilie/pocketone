// exportOf loads a pb_pages module outside any request (for the sitemap, robots.txt and llms.txt) and returns one of
// its exports as { has, value }: a function export is called with arg (plus arg.app, the app) and its result returned,
// awaited if it's a promise; with no arg it isn't called ({ has, fn: true }). Modules load exactly as driver.js's load() loads them, into the same per-VM cache, so a
// page request later finds them loaded. Keep the two in step.
(function (file, key, arg) {
  var cache = globalThis.__ppCache
  var L = cache.loader

  var escRe = /[&<>"']/g
  var escMap = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&#34;', "'": '&#39;' }
  function esc(v) {
    return (v === null || v === undefined ? '' : String(v)).replace(escRe, function (c) {
      return escMap[c]
    })
  }
  function jsx() {
    if (!cache.jsx) cache.jsx = L.program('jsx')(esc)
    return cache.jsx
  }
  function load(f) {
    var k = L.moduleKey(f)
    if (k in cache) return cache[k]
    var loading = cache['l:' + k]
    if (loading) return loading.exports
    var m = L.module(f)
    if (m.json !== undefined) {
      var v = JSON.parse(m.json)
      cache[k] = v
      return v
    }
    var module = { exports: {} }
    cache['l:' + k] = module
    try {
      var h, frag
      if (m.ts) {
        h = jsx().h
        frag = jsx().Fragment
      }
      var req = function (name) {
        return requireFrom(f, String(name))
      }
      m.fn(module, module.exports, req, m.filename, m.dirname, h, frag)
    } finally {
      delete cache['l:' + k]
    }
    var out = module.exports
    if (out !== null && typeof out === 'object' && out.__esModule) {
      var keys = Object.keys(out)
      if (keys.length === 1 && keys[0] === 'default') out = out['default']
    }
    cache[k] = out
    return out
  }
  function requireFrom(from, name) {
    var res = L.resolveRequire(from, name)
    if (res.file !== undefined) return load(res.file)
    var global = globalThis.require
    if (typeof global !== 'function') throw new Error('require(' + JSON.stringify(name) + '): no module loader')
    return global(res.global)
  }

  var exp = load(file)
  if (exp === null || (typeof exp !== 'object' && typeof exp !== 'function') || !(key in exp)) return { has: false }
  var v = exp[key]
  if (typeof v !== 'function') return { has: true, value: v }
  if (arg === undefined || arg === null) return { has: true, fn: true } // only looking: don't run it
  var a = arg
  if (typeof $app !== 'undefined') a.app = $app
  var out = v(a)
  if (out !== null && typeof out === 'object' && typeof out.then === 'function') {
    return out.then(function (r) {
      return { has: true, value: r }
    })
  }
  return { has: true, value: out }
})
