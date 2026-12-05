package mcp

import (
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	llmstxtv1 "pocketone.dev/ext/contracts/llmstxt/v1"
	mcpv1 "pocketone.dev/ext/contracts/mcp/v1"
)

// LLMsTxtHeading is the heading of MCP's section in the app's /llms.txt (llmstxt/v1).
const LLMsTxtHeading = "MCP"

// docsURL is the walkthrough the section points agents at.
const docsURL = "https://pocketone.dev/docs/mcp"

// addLLMsTxt adds MCP's section to the app's /llms.txt, so agents browsing the site learn /mcp exists: discovery
// through /.well-known starts at /mcp, which they'd have to know already.
func (s *Server) addLLMsTxt() {
	llmstxtv1.Add(s.app, llmstxtv1.Section{Heading: LLMsTxtHeading, Source: Name, Render: func(e *core.RequestEvent) (string, error) {
		if !s.servesMCP() {
			return "", nil
		}
		return s.LLMsTxt(e), nil
	}})
}

// servesMCP reports whether this server answers /mcp (another mcp/v1 provider may have replaced it).
func (s *Server) servesMCP() bool {
	ep, ok := mcpv1.Contract.Of(s.app)
	if !ok {
		return false
	}
	own, ok := ep.(endpoint)
	return ok && own.s == s
}

// LLMsTxt is MCP's section of /llms.txt for the request: the /mcp URL and how to sign in. It never lists tools (they
// differ by caller) or the server's instructions (they're for a connected agent).
func (s *Server) LLMsTxt(e *core.RequestEvent) string {
	var b strings.Builder
	b.WriteString("This app has an MCP server. Connect an MCP client (Claude, Claude Code, Cursor, ...) to:\n\n")
	b.WriteString("    " + s.ResourceURL(e) + "\n\n")
	switch s.cfg.Auth.(type) {
	case OAuth:
		b.WriteString("- Sign in: OAuth 2.1 with dynamic client registration. Your client opens a browser to sign in as a user of this app (or a superuser) and asks you to approve the connection. Revoke it any time in the app's API tokens.\n")
	case PocketBaseTokenAuth:
		b.WriteString("- Sign in: send a PocketBase auth token of a user of this app (or a superuser) as `Authorization: Bearer <token>`.\n")
	}
	b.WriteString("- Metadata: " + s.publicOrigin(e) + mcpv1.MetadataPath + "\n")
	b.WriteString("- Tools run as whoever signed in, with that account's API rules, so which tools you get depends on who you are. Ask the server (`tools/list`) once connected.\n")
	b.WriteString("- Docs: [MCP for AI agents](" + docsURL + "): connecting a client, scopes, revoking\n")
	return b.String()
}
