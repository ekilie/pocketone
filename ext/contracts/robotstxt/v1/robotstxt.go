// Package robotstxtv1 is the robotstxt/v1 contract: the app's /robots.txt, the file crawlers read before anything else
// (RFC 9309). Extensions and the app's own pb_hooks add rules with [Add], [AddFunc] and [Private]; the provider builds
// the file from them and serves it when the app has no robots.txt of its own.
//
// Private paths are the contract's other half: a private prefix gets a Disallow line, is left out of the app's
// sitemap and llms.txt, and every response under it carries X-Robots-Tag: noindex. Other extensions read them with
// [PrivatePrefixes], with or without a provider.
package robotstxtv1

import (
	"sort"
	"strings"
	"sync"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"pocketone.dev/ext/extkit"
)

// Path is where the file is served.
const Path = "/robots.txt"

// Builder builds the app's robots.txt.
type Builder interface {
	// Build returns the whole file for the request (absolute Sitemap: lines use its origin).
	Build(e *core.RequestEvent) (string, error)

	// Indexable reports whether search engines may index the app at all. When false, every response carries
	// X-Robots-Tag: noindex and the sitemap is empty (dev mode, a staging app).
	Indexable() bool
}

// Contract is robotstxt/v1.
var Contract = extkit.NewContract[Builder]("robotstxt/v1", extkit.One)

// Rule is one contribution: a line under its user agent's group, or a Sitemap: line.
type Rule struct {
	// UserAgent is the group the line goes in; "" is "*".
	UserAgent string
	// Allow and Disallow are path prefixes; set one.
	Allow    string
	Disallow string
	// Private makes Disallow a private prefix (User-agent: * only): also left out of sitemaps and llms.txt, and
	// served with X-Robots-Tag: noindex.
	Private bool
	// Sitemap is an extra Sitemap: line (absolute URL, or a path on this app).
	Sitemap string
	// Source names who added it (an extension, "pb_hooks", "settings"), for logs.
	Source string
}

const storeKey = "robotstxt/v1.rules"

type registry struct {
	mu    sync.Mutex
	rules []Rule
	funcs []func(app core.App) []Rule
}

func registryOf(app core.App) *registry {
	return app.Store().GetOrSet(storeKey, func() any { return &registry{} }).(*registry)
}

// Add adds a rule to app's robots.txt. Call it any time (in Register, from pb_hooks), whoever provides the contract.
func Add(app core.App, r Rule) {
	reg := registryOf(app)
	reg.mu.Lock()
	reg.rules = append(reg.rules, r)
	reg.mu.Unlock()
}

// AddFunc adds rules that change at run time (settings, a reloaded config). fn runs whenever the rules are read,
// which includes every request's private-path check, so it must be cheap: cache what it reads.
func AddFunc(app core.App, fn func(app core.App) []Rule) {
	reg := registryOf(app)
	reg.mu.Lock()
	reg.funcs = append(reg.funcs, fn)
	reg.mu.Unlock()
}

// Private adds a private prefix: a Disallow line, left out of sitemaps and llms.txt, and X-Robots-Tag: noindex on
// every response under it. Anyone can read robots.txt, so a private prefix is public knowledge: it keeps pages out
// of search, it doesn't hide or protect them.
func Private(app core.App, prefix, source string) {
	Add(app, Rule{Disallow: prefix, Private: true, Source: source})
}

// Rules are every contribution, in the order added (for providers), the functions' after the fixed ones.
func Rules(app core.App) []Rule {
	reg := registryOf(app)
	reg.mu.Lock()
	out := append([]Rule(nil), reg.rules...)
	funcs := append([]func(core.App) []Rule(nil), reg.funcs...)
	reg.mu.Unlock()
	for _, fn := range funcs {
		out = append(out, fn(app)...)
	}
	return out
}

// PrivatePrefixes are the app's private path prefixes, sorted, without duplicates.
func PrivatePrefixes(app core.App) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range Rules(app) {
		p := CleanPrefix(r.Disallow)
		if !r.Private || p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// IsPrivate reports whether urlPath is under one of the app's private prefixes.
func IsPrivate(app core.App, urlPath string) bool { return Under(urlPath, PrivatePrefixes(app)) }

// Under reports whether urlPath is under one of prefixes: equal to it, or below it ("/account" covers "/account",
// "/account/" and "/account/x", not "/accounts").
func Under(urlPath string, prefixes []string) bool {
	for _, p := range prefixes {
		base := strings.TrimSuffix(p, "/")
		if base == "" || urlPath == base || strings.HasPrefix(urlPath, base+"/") {
			return true
		}
	}
	return false
}

// Indexable reports whether search engines may index the app: the provider's answer, or true without one.
func Indexable(app core.App) bool {
	if b, ok := Contract.Of(app); ok {
		return b.Indexable()
	}
	return true
}

// CleanPrefix is a path prefix as robots.txt writes it: trimmed, with a leading slash; "" when there's nothing.
func CleanPrefix(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || strings.ContainsAny(p, " \t\r\n") {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}
