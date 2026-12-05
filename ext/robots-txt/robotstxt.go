// Package robotstxt serves an app's /robots.txt when the app has no file of its own: the admin UI closed, everything
// else open, the rules extensions and pb_hooks add (robotstxt/v1), and a Sitemap: line. It also sends X-Robots-Tag:
// noindex under the app's private paths, and on every response when the app isn't to be indexed at all (dev mode, or
// switched off in Settings). It provides robotstxt/v1 as the default.
//
//	app := pocketbase.New()
//	extkit.Setup(app, []extkit.Extension{robotstxt.New()}, nil, nil)
//
// The app's own robots.txt always wins: a pb_pages route, a pb_public file or a route from pb_hooks or Go answers
// first, and the generated file only fills a 404.
package robotstxt

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	kvv1 "pocketone.dev/ext/contracts/kv/v1"
	robotstxtv1 "pocketone.dev/ext/contracts/robotstxt/v1"
	settingsv1 "pocketone.dev/ext/contracts/settings/v1"
	sitemapxmlv1 "pocketone.dev/ext/contracts/sitemapxml/v1"
	"pocketone.dev/ext/extkit"
	"pocketone.dev/ext/extkit/js"
)

const (
	// Name is the extension's key: its pocketone.yaml switch and an instance's `extensions.<name>`.
	Name = "robots-txt"

	// MiddlewareID answers /robots.txt when nothing else does ([extkit.Fallback]).
	MiddlewareID = "robotsTxt"

	// NoIndexMiddlewareID sets X-Robots-Tag: noindex, before Pages and every route run.
	NoIndexMiddlewareID = "robotsTxtNoIndex"

	// NoIndexPriority runs the header middleware just before ext/pages' (apis.DefaultBodyLimitMiddlewarePriority + 10).
	NoIndexPriority = apis.DefaultBodyLimitMiddlewarePriority + 9

	// AdminPath is PocketBase's admin UI, closed to every crawler.
	AdminPath = "/_/"

	settingsKey = "_robots-txt/settings" // kv/v1, private to Go
	storeKey    = "robots-txt"
)

// AITrainingCrawlers are the user agents of crawlers that collect pages to train AI models, blocked when the app's
// settings say so. Fetchers that load a page because a person asked their assistant to (ChatGPT-User, Claude-User,
// Perplexity-User) aren't here: llms.txt and /mcp are for them.
var AITrainingCrawlers = []string{
	"GPTBot", "ClaudeBot", "Google-Extended", "Applebot-Extended", "CCBot", "Bytespider", "meta-externalagent",
}

// Extension provides robotstxt/v1 and serves /robots.txt.
type Extension struct{}

var _ extkit.Extension = (*Extension)(nil)

// New returns the extension.
func New() *Extension { return &Extension{} }

// Name implements [extkit.Extension].
func (x *Extension) Name() string { return Name }

// Contracts implements [extkit.Declarer].
func (x *Extension) Contracts() extkit.Contracts {
	return extkit.Contracts{
		Implements: extkit.IDs("robotstxt/v1"),
		Defaults:   extkit.IDs("robotstxt/v1"),
		// sitemapxml/v1 is read per request (the Sitemap line), so it isn't declared: sitemap-xml works with robotstxt/v1,
		// and declaring both ways would be an ordering cycle
		WorksWith: extkit.IDs("settings/v1", "kv/v1"),
	}
}

// Register implements [extkit.Extension].
func (x *Extension) Register(app core.App, _ extkit.Config) error {
	b := builderFor(app)
	robotstxtv1.Contract.ProvideDefault(app, b)
	robotstxtv1.Add(app, robotstxtv1.Rule{Disallow: AdminPath, Source: Name})
	robotstxtv1.AddFunc(app, b.settingsRules)
	settingsv1.Add(app, settingsSection{b})
	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		b.file.Bind(se, MiddlewareID)
		se.Router.Bind(&hook.Handler[*core.RequestEvent]{Id: NoIndexMiddlewareID, Priority: NoIndexPriority, Func: b.noIndex})
		return se.Next()
	})
	return nil
}

// Settings are what the app's admins set in Settings → Extensions → robots.txt.
type Settings struct {
	// NoIndex keeps search engines out of the whole app (staging, previews): X-Robots-Tag: noindex on every response
	// and an empty sitemap. robots.txt still lets crawlers in, so they see the header.
	NoIndex bool `json:"noIndex"`
	// BlockAITraining adds a group closing the whole app to AI training crawlers ([AITrainingCrawlers]).
	BlockAITraining bool `json:"blockAITraining"`
	// Private is path prefixes, one per line: Disallow lines, left out of the sitemap and llms.txt, and served with
	// X-Robots-Tag: noindex.
	Private string `json:"private"`
	// Disallow is extra Disallow prefixes for every crawler, one per line.
	Disallow string `json:"disallow"`
}

// LoadSettings reads the app's robots.txt settings (kv/v1, private name `_robots-txt/settings`).
func LoadSettings(app core.App) (Settings, error) {
	var s Settings
	if _, err := kvv1.Get(app, settingsKey, &s); err != nil {
		return Settings{}, fmt.Errorf("robots-txt: settings: %w", err)
	}
	return s, nil
}

// SaveSettings stores the app's robots.txt settings.
func SaveSettings(app core.App, s Settings) error {
	if err := kvv1.Set(app, settingsKey, s); err != nil {
		return err
	}
	builderFor(app).forget()
	return nil
}

// builder is the app's robotstxt/v1 provider. Settings are cached in memory (only SaveSettings writes them), since
// the private-path check reads them on every request. Rules from pb_hooks live here, one set per JS VM.
type builder struct {
	app  core.App
	file *extkit.Fallback

	mu       sync.Mutex
	settings *Settings
	js       []robotstxtv1.Rule
}

func builderFor(app core.App) *builder {
	return app.Store().GetOrSet(storeKey, func() any {
		b := &builder{app: app}
		b.file = &extkit.Fallback{Path: robotstxtv1.Path, ContentType: "text/plain; charset=utf-8",
			CacheControl: "public, max-age=300", // settings and contributions change
			Build: func(e *core.RequestEvent) (string, bool, error) {
				if p, ok := robotstxtv1.Contract.Of(app); !ok || p != robotstxtv1.Builder(b) {
					return "", false, nil // another provider serves it its own way
				}
				text, err := b.Build(e)
				return text, err == nil, err
			}}
		return b
	}).(*builder)
}

func (b *builder) current() Settings {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.settings == nil {
		s, err := LoadSettings(b.app)
		if err != nil {
			b.app.Logger().Error("robots-txt: can't read settings; using the defaults", "error", err)
			return Settings{}
		}
		b.settings = &s
	}
	return *b.settings
}

func (b *builder) forget() {
	b.mu.Lock()
	b.settings = nil
	b.mu.Unlock()
}

// settingsRules are the rules the settings add, and the pb_hooks ones (robotstxtv1.AddFunc).
func (b *builder) settingsRules(core.App) []robotstxtv1.Rule {
	s := b.current()
	var out []robotstxtv1.Rule
	for _, p := range lines(s.Private) {
		out = append(out, robotstxtv1.Rule{Disallow: p, Private: true, Source: "settings"})
	}
	for _, p := range lines(s.Disallow) {
		out = append(out, robotstxtv1.Rule{Disallow: p, Source: "settings"})
	}
	b.mu.Lock()
	out = append(out, b.js...)
	b.mu.Unlock()
	return out
}

// Indexable implements [robotstxtv1.Builder]: false in dev mode or when the settings say so.
func (b *builder) Indexable() bool { return !b.app.IsDev() && !b.current().NoIndex }

// Build implements [robotstxtv1.Builder].
func (b *builder) Build(e *core.RequestEvent) (string, error) {
	type group struct {
		agents []string
		lines  []string
		seen   map[string]bool
	}
	var order []string
	groups := map[string]*group{}
	add := func(agent, line string) {
		g, ok := groups[agent]
		if !ok {
			g = &group{agents: []string{agent}, seen: map[string]bool{}}
			groups[agent] = g
			order = append(order, agent)
		}
		if line != "" && !g.seen[line] {
			g.seen[line] = true
			g.lines = append(g.lines, line)
		}
	}
	add("*", "")
	var sitemaps []string
	seenSitemap := map[string]bool{}
	addSitemap := func(u string) {
		if u = strings.TrimSpace(u); u == "" || strings.ContainsAny(u, " \t\r\n") {
			return
		}
		if strings.HasPrefix(u, "/") {
			u = extkit.Origin(e) + u
		}
		if !seenSitemap[u] {
			seenSitemap[u] = true
			sitemaps = append(sitemaps, u)
		}
	}
	for _, r := range robotstxtv1.Rules(b.app) {
		agent := strings.Join(strings.Fields(r.UserAgent), " ")
		if agent == "" || r.Private {
			agent = "*"
		}
		if p := robotstxtv1.CleanPrefix(r.Disallow); p != "" {
			add(agent, "Disallow: "+p)
		}
		if p := robotstxtv1.CleanPrefix(r.Allow); p != "" {
			add(agent, "Allow: "+p)
		}
		addSitemap(r.Sitemap)
	}
	if b.current().BlockAITraining {
		g := &group{agents: AITrainingCrawlers, lines: []string{"Disallow: /"}}
		groups["\x00ai"] = g
		order = append(order, "\x00ai")
	}
	if sm, ok := sitemapxmlv1.Contract.Of(b.app); ok && sm.Listed(e) {
		addSitemap(sitemapxmlv1.Path)
	}

	var out strings.Builder
	for i, key := range order {
		g := groups[key]
		if i > 0 {
			out.WriteString("\n")
		}
		for _, a := range g.agents {
			out.WriteString("User-agent: " + a + "\n")
		}
		if key == "*" {
			out.WriteString("Content-Signal: " + b.contentSignal() + "\n")
		}
		if len(g.lines) == 0 {
			out.WriteString("Disallow:\n") // an empty Disallow allows everything (RFC 9309)
		}
		for _, l := range g.lines {
			out.WriteString(l + "\n")
		}
	}
	if len(sitemaps) > 0 {
		out.WriteString("\n")
		for _, u := range sitemaps {
			out.WriteString("Sitemap: " + u + "\n")
		}
	}
	return out.String(), nil
}

// contentSignal is the `*` group's Content-Signal line (contentsignals.org): what crawlers may do with the pages they
// fetch. search follows Indexable, ai-train follows Block AI training crawlers, and ai-input (an assistant answering
// from a page someone asked about) is always yes, like the fetchers AITrainingCrawlers leaves out.
func (b *builder) contentSignal() string {
	yn := func(ok bool) string {
		if ok {
			return "yes"
		}
		return "no"
	}
	return "search=" + yn(b.Indexable()) + ", ai-input=yes, ai-train=" + yn(!b.current().BlockAITraining)
}

// noIndex sets X-Robots-Tag: noindex on every response when the app isn't to be indexed, and under private prefixes.
// It's on the responses, so it applies whichever robots.txt the app serves.
func (b *builder) noIndex(e *core.RequestEvent) error {
	if p, ok := robotstxtv1.Contract.Of(b.app); ok && p == robotstxtv1.Builder(b) && e.Request.URL.Path != robotstxtv1.Path {
		if !b.Indexable() || robotstxtv1.IsPrivate(b.app, e.Request.URL.Path) {
			e.Response.Header().Set("X-Robots-Tag", "noindex, nofollow")
		}
	}
	return e.Next()
}

// lines are the non-empty, trimmed lines of s.
func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

//go:embed jsbind.d.ts
var jsTypes string

// TypeScript declares the extension's JS API for types.d.ts (extkit/js Typer).
func (x *Extension) TypeScript() string { return jsTypes }

// BindJS implements [extkit.JSBinder]: $robotsTxt in the app's pb_hooks. A new VM (start, hooks reload) starts with
// no rules; its pb_hooks files add them again.
func (x *Extension) BindJS(app core.App, rt js.Runtime) { BindJS(app, rt) }

// BindJS binds $robotsTxt on rt for app.
func BindJS(app core.App, rt js.Runtime) {
	b := builderFor(app)
	b.mu.Lock()
	b.js = nil
	b.mu.Unlock()
	push := func(r robotstxtv1.Rule) {
		r.Source = "pb_hooks"
		b.mu.Lock()
		b.js = append(b.js, r)
		b.mu.Unlock()
	}
	_ = rt.Set("$robotsTxt", map[string]any{
		"add": js.NativeFunc(func(c js.Call) (any, error) {
			m, ok := c.Arg(0).Export().(map[string]any)
			if !ok {
				return nil, errors.New("$robotsTxt.add: pass an object: { disallow, allow, userAgent, sitemap }")
			}
			var r robotstxtv1.Rule
			for k, v := range m {
				s, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf("$robotsTxt.add: %s must be a string", k)
				}
				switch k {
				case "disallow":
					r.Disallow = s
				case "allow":
					r.Allow = s
				case "userAgent":
					r.UserAgent = s
				case "sitemap":
					r.Sitemap = s
				default:
					return nil, fmt.Errorf("$robotsTxt.add: unknown key %q (disallow, allow, userAgent, sitemap)", k)
				}
			}
			if r.Disallow == "" && r.Allow == "" && r.Sitemap == "" {
				return nil, errors.New("$robotsTxt.add: set disallow, allow or sitemap")
			}
			push(r)
			return nil, nil
		}),
		"private": js.NativeFunc(func(c js.Call) (any, error) {
			p := robotstxtv1.CleanPrefix(c.Arg(0).String())
			if c.Arg(0).Nullish() || p == "" {
				return nil, errors.New("$robotsTxt.private: pass a path prefix, such as '/account'")
			}
			push(robotstxtv1.Rule{Disallow: p, Private: true})
			return nil, nil
		}),
	})
}

// settingsSection is the form in Settings → Extensions.
type settingsSection struct{ b *builder }

func (s settingsSection) Info() settingsv1.Info {
	desc := "What /robots.txt tells search engines and other crawlers. Extensions and your pb_hooks add their own lines; open /robots.txt to see the whole file."
	if s.b.file.AppServesOwn() {
		desc = "Your app serves its own /robots.txt (pb_public, pb_pages or a route), so it replaces the generated file and only Private paths and Index still apply, through the X-Robots-Tag header."
	}
	return settingsv1.Info{Extension: Name, Title: "robots.txt", Description: desc,
		Fields: []settingsv1.Field{
			{Key: "noIndex", Label: "Keep this app out of search results", Type: settingsv1.FieldBool,
				Help: "For a staging or preview app: every response says noindex, and the sitemap is empty. Dev mode always does this."},
			{Key: "blockAITraining", Label: "Block AI training crawlers", Type: settingsv1.FieldBool,
				Help: "Closes the app to crawlers that collect pages to train AI models (GPTBot, ClaudeBot, Google-Extended, ...). Assistants fetching a page because someone asked are still let in."},
			{Key: "private", Label: "Private paths", Type: settingsv1.FieldTextarea,
				Help: "One path prefix per line, such as /account. Kept out of search, the sitemap and llms.txt. Anyone can read robots.txt: this doesn't protect anything.", Placeholder: "/account"},
			{Key: "disallow", Label: "Extra disallow", Type: settingsv1.FieldTextarea,
				Help: "One path prefix per line that crawlers shouldn't fetch (they may still list it if it's linked from elsewhere).", Placeholder: "/search"},
		}}
}

func (s settingsSection) Get(context.Context) (json.RawMessage, error) {
	return json.Marshal(s.b.current())
}

func (s settingsSection) Save(_ context.Context, values json.RawMessage) (json.RawMessage, error) {
	var next Settings
	if err := json.Unmarshal(values, &next); err != nil {
		return nil, &extkit.Error{Code: "bad_request", Message: `expected {"noIndex": false, "blockAITraining": false, "private": "", "disallow": ""}`, Status: 400}
	}
	for _, p := range append(lines(next.Private), lines(next.Disallow)...) {
		if robotstxtv1.CleanPrefix(p) == "" {
			return nil, &extkit.Error{Code: "bad_request", Message: fmt.Sprintf("%q isn't a path prefix", p), Status: 400}
		}
	}
	if err := SaveSettings(s.b.app, next); err != nil {
		return nil, err
	}
	return json.Marshal(next)
}
