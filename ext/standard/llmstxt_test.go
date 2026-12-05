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

// Every app answers /llms.txt with MCP's section; the generated file answers inside Pages, so a pb_pages llms.txt
// wins, and Pages' own 404 page never replaces the generated file.
func TestLLMsTxt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "+404.ejs"), []byte("lost"), 0o644); err != nil {
		t.Fatal(err)
	}
	set := standard.New()
	set.Pages = pages.New(pages.Config{Dir: dir})
	_, h := newApp(t, set, map[string]string{"llms.pb.js": `$llmsTxt.add("Docs", "- [Guide](/guide)")`})

	code, body, _ := get(t, h, "/llms.txt")
	if code != http.StatusOK || !strings.Contains(body, "## MCP\n") || !strings.Contains(body, "/mcp\n") ||
		!strings.Contains(body, "## Docs\n\n- [Guide](/guide)") {
		t.Fatalf("generated: %d\n%s", code, body)
	}

	if err := os.WriteFile(filepath.Join(dir, "llms.txt"), []byte("# Our own\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	set2 := standard.New()
	set2.Pages = pages.New(pages.Config{Dir: dir})
	_, h2 := newApp(t, set2, nil)
	if code, body, _ := get(t, h2, "/llms.txt"); code != http.StatusOK || body != "# Our own\n" {
		t.Errorf("pb_pages: %d %s", code, body)
	}
}

// `llms-txt: {enabled: false}` in pocketone.yaml turns the file off and leaves MCP on.
func TestLLMsTxtYAMLSwitch(t *testing.T) {
	extkit.SetSectionSource(yamlSource{"llms-txt": "enabled: false"})
	defer extkit.SetSectionSource(nil)
	_, h := newApp(t, standard.New(), nil)
	if code, body, _ := get(t, h, "/llms.txt"); code != http.StatusNotFound {
		t.Errorf("enabled: false: %d %s", code, body)
	}
	if code, _, _ := do(t, h, http.MethodPost, "/mcp"); code == http.StatusNotFound {
		t.Error("turning llms-txt off turned MCP off")
	}
}
