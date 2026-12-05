package mcp

import (
	"errors"
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// A superuser tool runs a users tool as a given user with Call.As + Call.Run; nobody else can.
func TestCallAs(t *testing.T) {
	asTool := func(name string, roles []string) Endpoint {
		return Endpoint{Name: name, Description: "x", Method: "GET", Path: "/api/health", Roles: roles,
			Response: func(c *Call, _ *Response) (any, error) {
				email, _ := c.Args["email"].(string)
				coll, _ := c.Args["collection"].(string)
				if coll == "" {
					coll = "users"
				}
				rec, err := c.App.FindAuthRecordByEmail(coll, email)
				if err != nil {
					return nil, errors.New("no such account")
				}
				cc, err := c.As(rec)
				if err != nil {
					return nil, err
				}
				tool, _ := c.Args["tool"].(string)
				return cc.Run(tool, nil)
			}}
	}
	h := newHarness(t, Config{NoBuiltins: true}, func(s *Server) {
		s.MustAddEndpoint(Endpoint{Name: "app_whoami", Description: "x", Method: "POST",
			Path: "/api/collections/users/auth-refresh", Roles: []string{"users"}})
		s.MustAddEndpoint(Endpoint{Name: "app_admin_stats", Description: "x", Method: "GET", Path: "/api/health",
			Roles: []string{"_superusers"}})
		s.MustAddEndpoint(asTool("app_admin_as_user", []string{"_superusers"}))
		s.MustAddEndpoint(asTool("app_user_as_user", []string{"users"}))
	})
	su, user := h.superuser(), h.token("users", "test@example.com")

	text := func(res map[string]any) string {
		c, _ := res["content"].([]any)
		if len(c) == 0 {
			return ""
		}
		s, _ := c[0].(map[string]any)["text"].(string)
		return s
	}

	// the superuser runs the users tool as test2@example.com and gets that user back
	res := h.call(su, "app_admin_as_user", map[string]any{"email": "test2@example.com", "tool": "app_whoami"})
	if res["isError"] == true || !strings.Contains(text(res), `"email": "test2@example.com"`) {
		t.Fatalf("as user: %v", res)
	}
	if sc, _ := res["structuredContent"].(map[string]any); sc == nil {
		t.Fatalf("structuredContent not passed through: %v", res)
	}

	for _, c := range []struct {
		name, token, tool string
		args              map[string]any
		want              string
	}{
		{"a users token can't act as someone", user, "app_user_as_user",
			map[string]any{"email": "test2@example.com", "tool": "app_whoami"}, "only a superuser"},
		{"not as a superuser", su, "app_admin_as_user",
			map[string]any{"email": "test@example.com", "collection": core.CollectionNameSuperusers, "tool": "app_whoami"},
			"can't act as a superuser"},
		{"not a tool the user doesn't see", su, "app_admin_as_user",
			map[string]any{"email": "test2@example.com", "tool": "app_admin_stats"}, `isn't available to users`},
		{"not an unknown tool", su, "app_admin_as_user",
			map[string]any{"email": "test2@example.com", "tool": "nope"}, "unknown tool"},
	} {
		res := h.call(c.token, c.tool, c.args)
		if res["isError"] != true || !strings.Contains(text(res), c.want) {
			t.Errorf("%s: %v", c.name, res)
		}
	}
}
