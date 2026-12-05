package pages

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	robotstxtv1 "pocketone.dev/ext/contracts/robotstxt/v1"
)

func crawlerEvent() *core.RequestEvent {
	e := &core.RequestEvent{}
	e.Request = httptest.NewRequest(http.MethodGet, "https://acme.example/sitemap.xml", nil)
	e.Request.Header.Set("X-Forwarded-Proto", "https")
	return e
}

func TestCrawlers(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"+config.js":              "module.exports = { private: ['/account', 'admin/'] }",
		"index.ets":               "<html><head><title>Acme &amp; Co</title></head></html>",
		"about.md":                "---\ntitle: About us\nupdated: 2026-11-30T00:00:00Z\n---\n# Ignored",
		"guide.md":                "# The guide\n\ntext",
		"draft.md":                "---\nsitemap: false\nllms: false\n---\n# Draft",
		"(marketing)/pricing.ejs": "<h1>Pricing <%= 1 %></h1>",
		"hidden.ets":              "x",
		"hidden.ts":               "module.exports = { sitemap: false, llms: false }",
		"account/index.ets":       "<h1>Your account</h1>",
		"admin/x.ets":             "x",
		"robots.txt.ets":          "User-agent: *",
		"feed.ts":                 "module.exports = { get(ctx) { ctx.res.json([]) } }",
		"app.js":                  "",
		"blog/[slug].ets":         "<%= ctx.params.slug %>",
		"blog/[slug].ts":          "module.exports = { sitemap: async (ctx) => [{ params: { slug: 'a b' }, lastmod: '2026-12-01' }, '/blog/raw'] }",
		"tags/[tag].ets":          "no sitemap function: never listed",
	})
	h, p := newServer(t, dir)

	// +config's private key is accepted by the page driver
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/guide", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /guide with private in +config: %d %s", rec.Code, rec.Body.String())
	}

	if got := strings.Join(robotstxtv1.PrivatePrefixes(p.app), " "); got != "/account /admin/" {
		t.Errorf("private: %q", got)
	}

	entries, err := p.sitemapEntries(crawlerEvent())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, en := range entries {
		s := en.Path
		if !en.LastMod.IsZero() {
			s += "@" + en.LastMod.Format("2006-01-02")
		}
		got = append(got, s)
	}
	// private paths are in Pages' list; ext/sitemap-xml leaves them out
	want := "/ /about@2026-11-30 /account /admin/x /guide /pricing /blog/a%20b@2026-12-01 /blog/raw"
	if strings.Join(got, " ") != want {
		t.Errorf("sitemap:\n%s\nwant\n%s", strings.Join(got, " "), want)
	}

	section, err := p.llmsSection(crawlerEvent())
	if err != nil {
		t.Fatal(err)
	}
	wantLLMs := "- [Acme & Co](https://acme.example/)\n- [About us](https://acme.example/about)\n" +
		"- [The guide](https://acme.example/guide)\n- [/pricing](https://acme.example/pricing)\n"
	if section != wantLLMs {
		t.Errorf("llms.txt section:\n%s\nwant\n%s", section, wantLLMs)
	}
}

func TestCrawlersConfigChecks(t *testing.T) {
	// a bad value fails every page, like any +config mistake (the reason is in the log and on dev mode's error page)
	for _, cfg := range []string{"module.exports = { private: '/account' }", "module.exports = { llmsTxt: 'no' }"} {
		h, _ := newServer(t, writeTree(t, map[string]string{"+config.js": cfg, "index.ets": "x"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: %d %.300s", cfg, rec.Code, rec.Body.String())
		}
	}

	_, p := newServer(t, writeTree(t, map[string]string{"+config.js": "module.exports = { llmsTxt: false }", "index.ets": "<h1>Home</h1>"}))
	if s, _ := p.llmsSection(crawlerEvent()); s != "" {
		t.Errorf("llmsTxt: false: %q", s)
	}
}

func TestLastmod(t *testing.T) {
	dt, _ := types.ParseDateTime("2026-12-01 10:00:00.000Z")
	for _, v := range []any{dt, "2026-12-01 10:00:00.000Z", "2026-12-01T10:00:00Z", "2026-12-01"} {
		if got := lastmod(v); got.Format("2006-01-02") != "2026-12-01" {
			t.Errorf("%T %v: %v", v, v, got)
		}
	}
	if got := lastmod("soon"); !got.IsZero() {
		t.Errorf("not a date: %v", got)
	}
}
