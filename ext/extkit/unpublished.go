package extkit

import (
	"encoding/json"
	"net/http"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/router"
)

// An extension's unpublished API serves its own screens: the dashboard UI it ships calls it, and the two change
// together, with no promise to anyone else. It lives at /api/_ext/<extension>/ and gets none of a contract's surfaces:
// no contract id or version, no listing in the contracts index or docs, no MCP tool, no hooks, no generated client,
// and API tokens don't reach it. Its routes are for superusers.
//
// Once anything other than the extension's own UI needs an operation (another extension, pb_hooks, an agent, the CLI),
// it becomes a contract.
//
//	g := extkit.ExtRoutes(se, Name)
//	g.POST("/preview", extkit.ExtJSON(func(e *core.RequestEvent) (any, error) { ... }))

// ExtPrefix is where extensions serve their unpublished APIs: /api/_ext/<extension>/<path>.
const ExtPrefix = "/api/_ext/"

// ExtPath is the path of an extension's unpublished route: ExtPath("bulkmail", "preview-footer") is
// /api/_ext/bulkmail/preview-footer.
func ExtPath(ext, path string) string {
	p := ExtPrefix + ext
	if path != "" {
		p += "/" + path
	}
	return p
}

// ExtRoutes is a router group at /api/_ext/<ext>, for the extension's unpublished API. Every route on it needs a
// superuser.
func ExtRoutes(se *core.ServeEvent, ext string) *router.RouterGroup[*core.RequestEvent] {
	g := se.Router.Group(ExtPath(ext, ""))
	g.Bind(apis.RequireSuperuserAuth())
	return g
}

// ExtJSON adapts a handler that returns a value or an error: the value is written as JSON, an *Error with its status
// (as contract operations write it), any other error as a 500.
func ExtJSON(h func(e *core.RequestEvent) (any, error)) func(e *core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		out, err := h(e)
		if err != nil {
			return writeError(e.Response, err)
		}
		e.Response.Header().Set("Content-Type", "application/json")
		e.Response.WriteHeader(http.StatusOK)
		return json.NewEncoder(e.Response).Encode(out)
	}
}
