package pages

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An edit anywhere in pb_pages reaches every pooled VM. Modules are cached per VM by their own content, so a page or
// module that required an edited module when it loaded kept the old exports until the server restarted: the page's
// own file hadn't changed, so its cached exports (holding the old module) were reused.
func TestRequireSeesEditedModule(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"_private/listing.ts": `export const listing = { title: 'old' }`,
		"_private/summary.ts": `const { listing } = require('listing'); module.exports = { title: () => listing.title }`,
		"board.ts": `const { listing } = require('listing')
const summary = require('summary')
module.exports = {
	get(ctx: any) {
		return ctx.res.json({ page: listing.title, module: summary.title(), now: require('listing').listing.title })
	},
}`,
	})
	h, p := newServer(t, dir)
	get := func(want string) {
		t.Helper()
		for i := 1; i <= 4; i++ { // more than one request, so pooled VMs that already loaded the modules serve some
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", "/board", nil))
			if got := rec.Body.String(); rec.Code != 200 || got != want {
				t.Fatalf("request %d: %d %s, want %s", i, rec.Code, got, want)
			}
		}
	}
	get(`{"module":"old","now":"old","page":"old"}`)

	file := filepath.Join(dir, "_private", "listing.ts")
	if err := os.WriteFile(file, []byte(`export const listing = { title: 'new!' }`), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second) // a new modification time even on coarse-grained filesystems
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	p.refresh(true)
	get(`{"module":"new!","now":"new!","page":"new!"}`)
}
