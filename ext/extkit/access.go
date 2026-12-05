package extkit

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Access in PocketOne: contracts speak only scopes and owners; the app's policy (access/v1, ext/access) says which
// principals hold which grants; [Run] enforces both before a provider sees the call.
//
//   - Every operation needs a scope (its contract's namespace, or "<namespace>:<perm>"), except a public one, which
//     proves the request itself (a signature, a signed link).
//   - A grant is a scope and a reach: the principal's own data, or every owner's ("billing@all").
//   - An owned operation acts on one owner's data: when that owner isn't the caller, the grant needs reach @all.
//   - A token never does more than its scopes: its principal's grants, narrowed to the scopes it was given.
//   - Superusers hold "*@all", fixed: no policy can take it away.

// AllSuffix ends a grant that reaches every owner's data, not only the principal's own: "billing@all".
const AllSuffix = "@all"

// Proofs a public operation may name: how it proves a request without a caller.
const (
	ProofSignature = "signature" // a processor or AWS signs the request; the provider verifies it
	ProofLink      = "link"      // a signed token from an email or page; the provider verifies it
	ProofNone      = "none"      // only public facts (a checkout page by id, discovery)
)

// Errors of the access check.
var ErrNotOwner = &Error{Code: "not_owner", Message: "this credential may only act on its own data", Status: http.StatusForbidden}

// Principal is who a call acts as: an auth record. Contracts treat it as opaque.
type Principal struct {
	Collection string `json:"collection"` // the auth collection's name
	ID         string `json:"id"`
}

// IsZero reports whether p names nobody.
func (p Principal) IsZero() bool { return p.ID == "" }

// Principal is the auth record a acts as (a token's owner); zero when anonymous or a host's own call.
func (a Auth) Principal() Principal { return Principal{Collection: a.Collection, ID: a.RecordID} }

// Grant is a scope a principal holds, and how far it reaches.
type Grant struct {
	Scope string // a token scope ("billing", "billing:read", "billing:refunds"), or "*" for every scope
	All   bool   // reaches every owner's data, not only the principal's own
}

// ParseGrant reads "scope" or "scope@all" ("*", "*@all").
func ParseGrant(s string) (Grant, error) {
	s = strings.TrimSpace(s)
	scope, all := strings.CutSuffix(s, AllSuffix)
	if scope != "*" && !validGrantScope(scope) {
		return Grant{}, fmt.Errorf("grant %q: a scope is lower-case letters, digits, \":\" and \"_\" (\"*\" is every scope), optionally ending in %s", s, AllSuffix)
	}
	return Grant{Scope: scope, All: all}, nil
}

// ParseGrants reads a list of grants.
func ParseGrants(ss []string) (Grants, error) {
	out := make(Grants, 0, len(ss))
	for _, s := range ss {
		g, err := ParseGrant(s)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

func validGrantScope(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == ':') {
			return false
		}
	}
	return true
}

func (g Grant) String() string {
	if g.All {
		return g.Scope + AllSuffix
	}
	return g.Scope
}

// covers reports whether holding scope x lets you use scope y: "*" covers all, x covers itself and its read half.
func covers(x, y string) bool {
	return x == "*" || x == y || y == x+ReadSuffix
}

// Grants are what a principal holds.
type Grants []Grant

// Allows reports whether gs let a call needing scope through (a read operation also passes with its read half), and
// whether the grant that does reaches every owner.
func (gs Grants) Allows(scope string, read bool) (ok, all bool) {
	for _, g := range gs {
		if covers(g.Scope, scope) || (read && covers(g.Scope, scope+ReadSuffix)) {
			ok = true
			all = all || g.All
		}
	}
	return ok, all
}

// Strings is gs as "scope" / "scope@all".
func (gs Grants) Strings() []string {
	out := make([]string, len(gs))
	for i, g := range gs {
		out[i] = g.String()
	}
	return out
}

// Narrow is gs limited to a token's scopes: each scope the token holds that gs cover, with the reach of the grant
// that covers it; or, where the token's scope is wider than the grant (a token holding "billing", a principal only
// "billing:read"), the grant itself. A nil scopes list (an unscoped token, a session) keeps gs.
func (gs Grants) Narrow(scopes []string) Grants {
	if scopes == nil {
		return gs
	}
	var out Grants
	for _, s := range scopes {
		s, _ = strings.CutSuffix(s, AllSuffix) // a token's scopes carry no reach: it comes from the principal
		for _, g := range gs {
			switch {
			case covers(g.Scope, s):
				out = append(out, Grant{Scope: s, All: g.All})
			case covers(s, g.Scope):
				out = append(out, g)
			}
		}
	}
	return out
}

// GrantSource answers what an app's policy grants a caller (before a token's scopes narrow it). access/v1's
// provider is one; superusers never reach it ("*@all" is fixed).
type GrantSource interface {
	Grants(ctx context.Context, a Auth) (Grants, error)
}

var (
	grantResolverMu sync.RWMutex
	grantResolver   func(app core.App) (GrantSource, bool)
)

// SetGrantResolver tells the access check where an app's policy is: access/v1 sets it to its provider. With none, only
// superusers hold anything.
func SetGrantResolver(f func(app core.App) (GrantSource, bool)) {
	grantResolverMu.Lock()
	grantResolver = f
	grantResolverMu.Unlock()
}

// Everything is what superusers hold, fixed.
var Everything = Grants{{Scope: "*", All: true}}

// GrantsOf is what a may do on app: superusers (and a host's own calls, and [Internal]) hold [Everything]; anyone
// else what app's policy grants them; anonymous nothing. A token's scopes narrow it either way.
func GrantsOf(ctx context.Context, app core.App, a Auth) (Grants, error) {
	if a.Kind == "" {
		return nil, nil
	}
	var gs Grants
	if a.Superuser() {
		gs = Everything
	} else if a.RecordID != "" {
		grantResolverMu.RLock()
		resolve := grantResolver
		grantResolverMu.RUnlock()
		if resolve != nil {
			if src, ok := resolve(app); ok {
				var err error
				if gs, err = src.Grants(ctx, a); err != nil {
					return nil, err
				}
			}
		}
	}
	return gs.Narrow(a.Scopes), nil // a token's scopes, or a scoped MCP connection's
}

// Owners is what a contract with owned operations requires of its providers: who owns a thing an operation names.
// field is the input field the id came from ("item", "subject"); a thing with no owner principal (a guest, a team)
// returns a zero Principal, so only a grant reaching @all may act on it.
type Owners interface {
	OwnerOf(ctx context.Context, field, id string) (Principal, error)
}

// inputField is the string value of the field of in (a pointer to a struct) whose json name is name.
func inputField(in any, name string) (string, bool) {
	v := reflect.Indirect(reflect.ValueOf(in))
	if v.Kind() != reflect.Struct {
		return "", false
	}
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		if tag == "" {
			tag = f.Name
		}
		if tag == name && f.Type.Kind() == reflect.String {
			return v.Field(i).String(), true
		}
	}
	return "", false
}
