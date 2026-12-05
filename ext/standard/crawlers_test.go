package standard_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pocketone.dev/ext/extkit"
	"pocketone.dev/ext/pages"
	"pocketone.dev/ext/standard"
)

// Every app answers /robots.txt and /sitemap.xml: Pages' pages in the sitemap, MCP's /mcp closed, private paths from
// +config and pb_hooks kept out of the sitemap and llms.txt and sent with noindex, and a pb_pages file of the app's
// own wins over the generated one.
func TestRobotsAndSitemap(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"+config.js":        "module.exports = { private: ['/account'] }",
		"index.ets":         "<h1>Home</h1>",
		"about.md":          "# About",
		"account/index.ets": "<h1>Account</h1>",
		"+404.ejs":          "lost",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set := standard.New()
	set.Pages = pages.New(pages.Config{Dir: dir})
	_, h := newApp(t, set, map[string]string{"crawlers.pb.js": `$robotsTxt.private('/me'); $sitemapXml.add('/extra')`})

	code, robots, _ := get(t, h, "/robots.txt")
	for _, want := range []string{"User-agent: *\n", "Disallow: /_/\n", "Disallow: /mcp\n", "Disallow: /account\n", "Disallow: /me\n", "\nSitemap: http://example.com/sitemap.xml\n"} {
		if code != http.StatusOK || !strings.Contains(robots, want) {
			t.Errorf("robots.txt lacks %q: %d\n%s", want, code, robots)
		}
	}

	code, sitemap, _ := get(t, h, "/sitemap.xml")
	for _, want := range []string{"<loc>http://example.com/</loc>", "<loc>http://example.com/about</loc>", "<loc>http://example.com/extra</loc>"} {
		if code != http.StatusOK || !strings.Contains(sitemap, want) {
			t.Errorf("sitemap.xml lacks %q: %d\n%s", want, code, sitemap)
		}
	}
	if strings.Contains(sitemap, "/account") {
		t.Errorf("a private page is in the sitemap:\n%s", sitemap)
	}

	_, llms, _ := get(t, h, "/llms.txt")
	if !strings.Contains(llms, "## Pages\n\n- [Home](http://example.com/)\n- [About](http://example.com/about)\n") || strings.Contains(llms, "Account") {
		t.Errorf("llms.txt's Pages section:\n%s", llms)
	}

	if _, _, hdr := get(t, h, "/account"); !strings.HasPrefix(hdr.Get("X-Robots-Tag"), "noindex") {
		t.Errorf("/account isn't noindex: %v", hdr)
	}
	if _, _, hdr := get(t, h, "/about"); hdr.Get("X-Robots-Tag") != "" {
		t.Errorf("/about is noindex: %v", hdr)
	}

	// the app's own robots.txt (pb_pages) wins; Pages' 404 page never replaces the generated sitemap
	if err := os.WriteFile(filepath.Join(dir, "robots.txt"), []byte("User-agent: *\nDisallow: /\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	set2 := standard.New()
	set2.Pages = pages.New(pages.Config{Dir: dir})
	_, h2 := newApp(t, set2, nil)
	if _, body, _ := get(t, h2, "/robots.txt"); body != "User-agent: *\nDisallow: /\n" {
		t.Errorf("pb_pages robots.txt: %s", body)
	}
	if code, body, _ := get(t, h2, "/sitemap.xml"); code != http.StatusOK || !strings.Contains(body, "<urlset") {
		t.Errorf("sitemap beside the app's robots.txt: %d %s", code, body)
	}
}

// `robots-txt: {enabled: false}` and `sitemap-xml: {enabled: false}` in pocketone.yaml turn the files off.
func TestRobotsAndSitemapYAMLSwitches(t *testing.T) {
	extkit.SetSectionSource(yamlSource{"robots-txt": "enabled: false", "sitemap-xml": "enabled: false"})
	defer extkit.SetSectionSource(nil)
	_, h := newApp(t, standard.New(), nil)
	for _, p := range []string{"/robots.txt", "/sitemap.xml"} {
		if code, body, _ := get(t, h, p); code != http.StatusNotFound {
			t.Errorf("%s with enabled: false: %d %s", p, code, body)
		}
	}
}

// pocketone.yaml's `robots-txt: content_signal:` sets the Content-Signal line's defaults.
func TestRobotsContentSignalYAML(t *testing.T) {
	extkit.SetSectionSource(yamlSource{"robots-txt": "content_signal:\n  user_agents: [\"*\"]\n  ai_train: true"})
	defer extkit.SetSectionSource(nil)
	_, h := newApp(t, standard.New(), nil)
	if _, body, _ := get(t, h, "/robots.txt"); !strings.Contains(body, "Content-Signal: search=yes, ai-input=yes, ai-train=yes\n") {
		t.Errorf("robots.txt:\n%s", body)
	}
}
