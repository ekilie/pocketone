// Package llmstxtv1 is the llmstxt/v1 contract: the app's /llms.txt (llmstxt.org), the Markdown file agents read to
// learn what a site is and where to go. Extensions and the app's own pb_hooks add sections with [Add]; the provider
// builds the file from the app's name, its admins' preamble and every section, and serves it when the app has no
// llms.txt of its own.
package llmstxtv1

import (
	"sync"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"pocketone.dev/ext/extkit"
)

// Path is where the file is served.
const Path = "/llms.txt"

// Builder builds the app's llms.txt.
type Builder interface {
	// Build returns the whole file for the request (absolute links use its origin).
	Build(e *core.RequestEvent) (string, error)
}

// Contract is llmstxt/v1.
var Contract = extkit.NewContract[Builder]("llmstxt/v1", extkit.One)

// Section is one contribution. Contributions with the same Heading merge under one `## Heading`, in the order they
// were added; headings appear in the order first added. "Optional" keeps its llms.txt meaning: agents may skip it.
type Section struct {
	// Heading is the section's `##` heading, without the hashes.
	Heading string
	// Content is Markdown under the heading. Render, when set, replaces it.
	Content string
	// Render builds the content per request (dynamic sections). Return "" to leave this contribution out. An error
	// leaves it out too; the provider logs it and serves the rest.
	Render func(e *core.RequestEvent) (string, error)
	// Source names who added it (an extension, "pb_hooks"), for the error log.
	Source string
}

const storeKey = "llmstxt/v1.sections"

type registry struct {
	mu       sync.Mutex
	sections []Section
}

func registryOf(app core.App) *registry {
	return app.Store().GetOrSet(storeKey, func() any { return &registry{} }).(*registry)
}

// Add adds a section to app's llms.txt. Call it any time (in Register, from pb_hooks), whoever provides the contract.
func Add(app core.App, s Section) {
	r := registryOf(app)
	r.mu.Lock()
	r.sections = append(r.sections, s)
	r.mu.Unlock()
}

// Sections are the contributions, in the order added (for providers).
func Sections(app core.App) []Section {
	r := registryOf(app)
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Section(nil), r.sections...)
}
