package extkit

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/router"
)

// FallbackPriority runs a [Fallback] just inside ext/pages' middleware (apis.DefaultBodyLimitMiddlewarePriority + 10),
// so a pb_pages route for the path answers before the fallback ever sees the request.
const FallbackPriority = apis.DefaultBodyLimitMiddlewarePriority + 11

// Fallback is a generated root file (/llms.txt, /robots.txt, /sitemap.xml) an extension serves only when the app has
// none of its own: GET and HEAD of the path go on to the app first (Pages, pb_hooks and Go routes, pb_public), and only
// a 404 with nothing written gets the generated file. So an app's own file always wins, with nothing to configure.
type Fallback struct {
	// Path is the file's path ("/robots.txt"). Match, when set, replaces the comparison (a family of paths).
	Path  string
	Match func(path string) bool

	// ContentType is the response's Content-Type; CacheControl, when set, its Cache-Control.
	ContentType  string
	CacheControl string

	// Build returns the file for the request. ok false leaves the 404 (nothing to serve, or another extension now
	// provides the contract).
	Build func(e *core.RequestEvent) (body string, ok bool, err error)

	own atomic.Int32 // what answered the last GET: 0 not asked yet, 1 the app's own file, 2 the generated one
}

// Bind adds the fallback to the router as the middleware id. Call it from OnServe.
func (f *Fallback) Bind(se *core.ServeEvent, id string) {
	se.Router.Bind(&hook.Handler[*core.RequestEvent]{Id: id, Priority: FallbackPriority, Func: f.serve})
}

// AppServesOwn reports whether the last request for the file was answered by the app itself (its own file or route),
// so the generated one isn't what visitors see. False until the file is first requested.
func (f *Fallback) AppServesOwn() bool { return f.own.Load() == 1 }

func (f *Fallback) matches(p string) bool {
	if f.Match != nil {
		return f.Match(p)
	}
	return p == f.Path
}

func (f *Fallback) serve(e *core.RequestEvent) error {
	if !f.matches(e.Request.URL.Path) || (e.Request.Method != http.MethodGet && e.Request.Method != http.MethodHead) {
		return e.Next()
	}
	err := e.Next()
	var apiErr *router.ApiError
	if err == nil || !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound || e.Written() {
		if err == nil || e.Written() {
			f.own.Store(1)
		}
		return err
	}
	body, ok, buildErr := f.Build(e)
	if buildErr != nil {
		return buildErr
	}
	if !ok {
		return err
	}
	f.own.Store(2)
	h := e.Response.Header()
	if f.ContentType != "" {
		h.Set("Content-Type", f.ContentType)
	}
	if f.CacheControl != "" {
		h.Set("Cache-Control", f.CacheControl)
	}
	return e.Blob(http.StatusOK, h.Get("Content-Type"), []byte(body))
}

// Origin is the scheme://host the request reached the app at, for absolute links in a generated file.
func Origin(e *core.RequestEvent) string {
	scheme := "http"
	if e.Request.TLS != nil || strings.EqualFold(e.Request.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + e.Request.Host
}
