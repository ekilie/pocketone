// Package llmstxt serves an app's /llms.txt (llmstxt.org) when the app has no file of its own: the app's name, a
// preamble its admins write in Settings, and the sections extensions and pb_hooks add (llmstxt/v1). It provides
// llmstxt/v1 as the default.
//
//	app := pocketbase.New()
//	extkit.Setup(app, []extkit.Extension{llmstxt.New()}, nil, nil)
//
// The app's own llms.txt always wins: a pb_pages route, a pb_public file or a route from pb_hooks or Go answers
// first, and the generated file only fills a 404.
package llmstxt

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	llmstxtv1 "pocketone.dev/ext/contracts/llmstxt/v1"
	settingsv1 "pocketone.dev/ext/contracts/settings/v1"
	"pocketone.dev/ext/extkit"
	"pocketone.dev/ext/extkit/js"
)

const (
	// Name is the extension's key: its pocketone.yaml switch and an instance's `extensions.<name>`.
	Name = "llms-txt"

	// MiddlewareID is the router middleware that answers /llms.txt when nothing else does.
	MiddlewareID = "llmsTxt"

	// MiddlewarePriority runs the middleware just inside ext/pages' (apis.DefaultBodyLimitMiddlewarePriority + 10),
	// so a pb_pages route for /llms.txt answers before it ever runs.
	MiddlewarePriority = apis.DefaultBodyLimitMiddlewarePriority + 11

	settingsParam = "llms-txt.settings"
	storeKey      = "llms-txt"
)

// Extension provides llmstxt/v1 and serves /llms.txt.
type Extension struct{}

var _ extkit.Extension = (*Extension)(nil)

// New returns the extension.
func New() *Extension { return &Extension{} }

// Name implements [extkit.Extension].
func (x *Extension) Name() string { return Name }

// Contracts implements [extkit.Declarer].
func (x *Extension) Contracts() extkit.Contracts {
	return extkit.Contracts{
		Implements: extkit.IDs("llmstxt/v1"),
		Defaults:   extkit.IDs("llmstxt/v1"),
		WorksWith:  extkit.IDs("settings/v1"),
	}
}

// Register implements [extkit.Extension].
func (x *Extension) Register(app core.App, _ extkit.Config) error {
	b := builderFor(app)
	llmstxtv1.Contract.ProvideDefault(app, b)
	settingsv1.Add(app, settingsSection{app})
	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.Bind(&hook.Handler[*core.RequestEvent]{Id: MiddlewareID, Priority: MiddlewarePriority, Func: b.serve})
		return se.Next()
	})
	return nil
}

// Settings are what the app's admins set in Settings → Extensions → llms.txt.
type Settings struct {
	// Preamble is Markdown placed after the `# <app name>` heading, before the sections. Starting it with its own
	// `# ` heading replaces the app name.
	Preamble string `json:"preamble"`
}

// LoadSettings reads the app's llms.txt settings.
func LoadSettings(app core.App) (Settings, error) {
	var raw string
	err := app.DB().NewQuery("SELECT value FROM {{_params}} WHERE id = {:id}").Bind(dbx.Params{"id": settingsParam}).Row(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return Settings{}, fmt.Errorf("llms-txt: settings: %w", err)
	}
	return s, nil
}

// SaveSettings stores the app's llms.txt settings.
func SaveSettings(app core.App, s Settings) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	now := types.NowDateTime().String()
	_, err = app.DB().NewQuery(`INSERT INTO {{_params}} (id, value, created, updated) VALUES ({:id}, {:value}, {:now}, {:now})
		ON CONFLICT(id) DO UPDATE SET value = excluded.value, updated = excluded.updated`).
		Bind(dbx.Params{"id": settingsParam, "value": string(b), "now": now}).Execute()
	return err
}

// builder is the app's llmstxt/v1 provider. Sections from pb_hooks live here, one set per JS VM: a hooks reload starts
// a fresh VM that runs every file again, so its sections replace the old VM's.
type builder struct {
	app core.App

	mu sync.Mutex
	js []llmstxtv1.Section
}

func builderFor(app core.App) *builder {
	return app.Store().GetOrSet(storeKey, func() any { return &builder{app: app} }).(*builder)
}

// Build implements [llmstxtv1.Builder].
func (b *builder) Build(e *core.RequestEvent) (string, error) {
	s, err := LoadSettings(b.app)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	preamble := strings.TrimSpace(s.Preamble)
	if !strings.HasPrefix(preamble, "# ") {
		name := strings.Join(strings.Fields(b.app.Settings().Meta.AppName), " ")
		if name == "" {
			name = "PocketBase app"
		}
		out.WriteString("# " + name + "\n\n")
	}
	if preamble != "" {
		out.WriteString(preamble + "\n\n")
	}

	b.mu.Lock()
	sections := append(llmstxtv1.Sections(b.app), b.js...)
	b.mu.Unlock()
	var order []string
	merged := map[string][]string{}
	for _, sec := range sections {
		heading := strings.Join(strings.Fields(sec.Heading), " ")
		if heading == "" {
			continue
		}
		content := sec.Content
		if sec.Render != nil {
			c, err := sec.Render(e)
			if err != nil {
				b.app.Logger().Error("llms-txt: a section failed; it's left out", "heading", heading, "source", sec.Source, "error", err)
				continue
			}
			content = c
		}
		if content = strings.TrimSpace(content); content == "" {
			continue
		}
		if _, ok := merged[heading]; !ok {
			order = append(order, heading)
		}
		merged[heading] = append(merged[heading], content)
	}
	for _, h := range order {
		out.WriteString("## " + h + "\n\n" + strings.Join(merged[h], "\n\n") + "\n\n")
	}
	return strings.TrimRight(out.String(), "\n") + "\n", nil
}

// serve answers GET and HEAD /llms.txt after everything else (pb_public, routes) left a 404, while this extension
// provides llmstxt/v1.
func (b *builder) serve(e *core.RequestEvent) error {
	if e.Request.URL.Path != llmstxtv1.Path || (e.Request.Method != http.MethodGet && e.Request.Method != http.MethodHead) {
		return e.Next()
	}
	err := e.Next()
	var apiErr *router.ApiError
	if err == nil || !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound || e.Written() {
		return err
	}
	if p, ok := llmstxtv1.Contract.Of(b.app); !ok || p != llmstxtv1.Builder(b) {
		return err
	}
	text, buildErr := b.Build(e)
	if buildErr != nil {
		return buildErr
	}
	e.Response.Header().Set("Cache-Control", "public, max-age=300") // settings and dynamic sections change
	return e.String(http.StatusOK, text)
}

// Origin is the scheme://host the request reached the app at, for absolute links in a section.
func Origin(e *core.RequestEvent) string {
	scheme := "http"
	if e.Request.TLS != nil || strings.EqualFold(e.Request.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + e.Request.Host
}

//go:embed jsbind.d.ts
var jsTypes string

// TypeScript declares the extension's JS API for types.d.ts (extkit/js Typer).
func (x *Extension) TypeScript() string { return jsTypes }

// BindJS implements [extkit.JSBinder]: $llmsTxt in the app's pb_hooks. A new VM (start, hooks reload) starts with no
// sections; its pb_hooks files add them again.
func (x *Extension) BindJS(app core.App, rt js.Runtime) { BindJS(app, rt) }

// BindJS binds $llmsTxt on rt for app.
func BindJS(app core.App, rt js.Runtime) {
	b := builderFor(app)
	b.mu.Lock()
	b.js = nil
	b.mu.Unlock()
	_ = rt.Set("$llmsTxt", map[string]any{
		"add": js.NativeFunc(func(c js.Call) (any, error) {
			heading := strings.TrimSpace(c.Arg(0).String())
			if c.Arg(0).Nullish() || heading == "" {
				return nil, errors.New("$llmsTxt.add: the first argument is the section's heading")
			}
			sec := llmstxtv1.Section{Heading: heading, Source: "pb_hooks"}
			content := c.Arg(1)
			if fn := content.Func(); fn != nil {
				sec.Render = func(e *core.RequestEvent) (string, error) {
					v, err := js.CallContext(e.Request.Context(), fn, map[string]any{"origin": Origin(e), "path": e.Request.URL.Path})
					if err != nil {
						return "", errors.New(js.Message(err))
					}
					if v == nil {
						return "", nil
					}
					s, ok := v.(string)
					if !ok {
						return "", fmt.Errorf("the function returned %T, not a string", v)
					}
					return s, nil
				}
			} else if content.Nullish() {
				return nil, errors.New("$llmsTxt.add: the second argument is the content: a string, or a function returning one")
			} else {
				sec.Content = content.String()
			}
			b.mu.Lock()
			b.js = append(b.js, sec)
			b.mu.Unlock()
			return nil, nil
		}),
	})
}

// settingsSection is the preamble form in Settings → Extensions.
type settingsSection struct{ app core.App }

func (s settingsSection) Info() settingsv1.Info {
	return settingsv1.Info{Extension: Name, Title: "llms.txt",
		Description: "What /llms.txt tells AI agents about this app, unless pb_public or pb_pages has an llms.txt of its own. Extensions add their own sections (MCP says how to connect). Anyone can read it.",
		Fields: []settingsv1.Field{{Key: "preamble", Label: "Preamble", Type: settingsv1.FieldTextarea,
			Help:        "Markdown after the app name, before the sections. Start it with your own # heading to replace the name.",
			Placeholder: "> What this app is, in a sentence."}}}
}

func (s settingsSection) Get(context.Context) (json.RawMessage, error) {
	cur, err := LoadSettings(s.app)
	if err != nil {
		return nil, err
	}
	return json.Marshal(cur)
}

func (s settingsSection) Save(_ context.Context, values json.RawMessage) (json.RawMessage, error) {
	var next Settings
	if err := json.Unmarshal(values, &next); err != nil {
		return nil, &extkit.Error{Code: "bad_request", Message: `expected {"preamble": "..."}`, Status: 400}
	}
	if err := SaveSettings(s.app, next); err != nil {
		return nil, err
	}
	return json.Marshal(next)
}
