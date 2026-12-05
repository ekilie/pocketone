package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	llmstxtv1 "pocketone.dev/ext/contracts/llmstxt/v1"
)

// section renders MCP's /llms.txt section for a request over proto.
func section(t *testing.T, h *harness, proto string) string {
	t.Helper()
	var sec *llmstxtv1.Section
	for _, s := range llmstxtv1.Sections(h.app) {
		if s.Heading == LLMsTxtHeading && s.Source == Name {
			sec = &s
		}
	}
	if sec == nil {
		t.Fatal("MCP added no llms.txt section")
	}
	req := httptest.NewRequest(http.MethodGet, llmstxtv1.Path, nil)
	req.Header.Set("X-Forwarded-Proto", proto)
	e := &core.RequestEvent{App: h.app}
	e.Request, e.Response = req, httptest.NewRecorder()
	text, err := sec.Render(e)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestLLMsTxtSection(t *testing.T) {
	text := section(t, newHarness(t, Config{Auth: PocketBaseTokenAuth{}}), "https")
	for _, want := range []string{
		"    https://example.com/mcp\n",
		"`Authorization: Bearer <token>`",
		"- Metadata: https://example.com/.well-known/oauth-protected-resource/mcp\n",
		"(" + docsURL + ")",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "pb_list_records") {
		t.Errorf("lists tools:\n%s", text)
	}

	text = section(t, newHarness(t, Config{PublicURL: "https://notes.example.org/", Auth: OAuth{}}), "http")
	for _, want := range []string{"    https://notes.example.org/mcp\n", "OAuth 2.1", "https://notes.example.org/.well-known/oauth-protected-resource/mcp"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
}
