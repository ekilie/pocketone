package mcp

import (
	"errors"
	"fmt"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Result is a whole MCP tool result (content, structuredContent, isError), as [Call.Run] returns it. A Response func
// that returns one sends it as it is.
type Result map[string]any

// As returns a call that runs as auth instead of the caller: its requests carry a PocketBase token for auth, and
// [Call.Run] sees the tools auth sees. Only a superuser may act as someone else, and only as a record that isn't a
// superuser. The connection's scopes still apply. It's for support tools ("do this as that user"); every tool run
// through it is logged with both records.
func (c *Call) As(auth *core.Record) (*Call, error) {
	actor := c.Auth()
	if actor == nil || !actor.IsSuperuser() {
		return nil, errors.New("only a superuser can act as another account")
	}
	if auth == nil || auth.Collection() == nil || !auth.Collection().IsAuth() {
		return nil, errors.New("act as: not an auth record")
	}
	if auth.IsSuperuser() {
		return nil, errors.New("act as: can't act as a superuser")
	}
	g := &Grant{Auth: auth}
	if c.Grant != nil {
		g.ClientID = c.Grant.ClientID
		g.Scopes = c.Grant.Scopes
	}
	cc := *c
	cc.Grant = g
	cc.actor = actor
	if c.actor != nil {
		cc.actor = c.actor
	}
	return &cc, nil
}

// Run runs the registered tool name with args as this call's account and returns its result. The tool must be one
// that account sees in tools/list (its roles, and the connection's scopes); a tool error comes back as a Result with
// isError, not as an error.
func (c *Call) Run(name string, args map[string]any) (Result, error) {
	t := c.s.tool(name)
	if t == nil {
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	if !roleSees(c.Grant, t.SuperuserOnly, t.Roles) || !c.s.reaches(c.Grant, t) {
		who := role(c.Grant)
		if who == "" {
			who = "this caller"
		}
		return nil, fmt.Errorf("tool %q isn't available to %s", name, who)
	}
	if args == nil {
		args = map[string]any{}
	}
	if c.actor != nil {
		c.App.Logger().Info("mcp: superuser acting as another account",
			"superuser", c.actor.Id, "collection", c.Grant.Auth.Collection().Name, "record", c.Grant.Auth.Id,
			"tool", name, "via", c.Tool.Name)
	}
	cc := *c
	cc.Tool = t
	cc.Args = args
	return Result(c.s.run(&cc)), nil
}
