package extkit

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

type accessIface interface{ Owners }

// ownersImpl is a provider that reports who owns things: "t-<owner>" is owned by <owner>, "guest" by nobody.
type ownersImpl struct{}

func (ownersImpl) OwnerOf(_ context.Context, field, id string) (Principal, error) {
	if id == "guest" {
		return Principal{}, nil
	}
	return Principal{Collection: "users", ID: id[2:]}, nil
}

type ownedIn struct {
	Owner string `json:"owner"`
	Item  string `json:"item"`
}

// a wire with one op per rule.
var accessWire = func() *Wire[accessIface] {
	c := NewContract[accessIface]("access.test/v1", One)
	return NewWire(c, "access_test", func(inner accessIface, g *Guard[accessIface]) accessIface { return inner },
		Op[accessIface]{Name: "write"},
		Op[accessIface]{Name: "list", Method: "GET", Path: "list"},
		Op[accessIface]{Name: "peek", Path: "peek", Read: true},
		Op[accessIface]{Name: "open", Path: "open", Public: true, Proof: ProofNone},
		Op[accessIface]{Name: "whoami", Path: "whoami", Public: true, Proof: ProofNone, Identity: true},
		Op[accessIface]{Name: "refund", Path: "refund", Perm: "refunds"},
		Op[accessIface]{Name: "mine", Method: "GET", Path: "mine", Owner: "owner", In: reflect.TypeOf(ownedIn{})},
		Op[accessIface]{Name: "cancel", Path: "cancel", Owned: "item", In: reflect.TypeOf(ownedIn{})},
	)
}()

// policy: users hold access_test on their own data; "admins" hold refunds and access_test@all.
type fakePolicy struct{}

func (fakePolicy) Grants(_ context.Context, a Auth) (Grants, error) {
	switch a.Collection {
	case "users":
		return Grants{{Scope: "access_test"}}, nil
	case "admins":
		return Grants{{Scope: "access_test:refunds"}, {Scope: "access_test", All: true}}, nil
	}
	return nil, nil
}

func withPolicy(t *testing.T) {
	SetGrantResolver(func(core.App) (GrantSource, bool) { return fakePolicy{}, true })
	t.Cleanup(func() { SetGrantResolver(nil) })
}

func runOp(a Auth, op string, in ownedIn) (Auth, error) {
	g := &Guard[accessIface]{w: accessWire, owner: "test", impl: ownersImpl{}}
	var seen Auth
	accessWire.On("test", op).BindFunc(func(e *CallEvent) error { seen = e.Auth; return e.Next() })
	_, err := Run(context.Background(), g, a, op, &in, func(*ownedIn) (struct{}, error) { return struct{}{}, nil })
	return seen, err
}

func TestRunAccess(t *testing.T) {
	withPolicy(t)
	su := func(scopes ...string) Auth {
		return Auth{Kind: "token", Collection: "_superusers", RecordID: "su", Scopes: scopes}
	}
	alice := Auth{Kind: "record", Collection: "users", RecordID: "alice"}
	aliceTok := func(scopes ...string) Auth {
		return Auth{Kind: "token", Collection: "users", RecordID: "alice", Scopes: scopes}
	}
	admin := Auth{Kind: "record", Collection: "admins", RecordID: "boss"}
	stranger := Auth{Kind: "record", Collection: "others", RecordID: "x"}
	cases := []struct {
		name string
		a    Auth
		op   string
		in   ownedIn
		want error
	}{
		{"anonymous, scoped op", Auth{}, "write", ownedIn{}, ErrUnauthorized},
		{"anonymous, public op", Auth{}, "open", ownedIn{}, nil},
		{"policy grants nothing", stranger, "list", ownedIn{}, ErrForbidden},
		{"full superuser", Auth{Kind: "superuser"}, "write", ownedIn{}, nil},
		{"superuser token, its scope", su("access_test"), "write", ownedIn{}, nil},
		{"superuser token, read half reads", su("access_test:read"), "peek", ownedIn{}, nil},
		{"superuser token, read half can't write", su("access_test:read"), "write", ownedIn{}, ErrForbidden},
		{"superuser token, other scope", su("kv"), "list", ownedIn{}, ErrForbidden},
		{"namespace doesn't reach a perm group", su("access_test"), "refund", ownedIn{}, ErrForbidden},
		{"superuser token reaches any owner", su("access_test"), "cancel", ownedIn{Item: "t-bob"}, nil},
		{"user: own data, empty owner", alice, "mine", ownedIn{}, nil},
		{"user: own data, named", alice, "mine", ownedIn{Owner: "alice"}, nil},
		{"user: someone else's", alice, "mine", ownedIn{Owner: "bob"}, ErrNotOwner},
		{"user: own item", alice, "cancel", ownedIn{Item: "t-alice"}, nil},
		{"user: someone else's item", alice, "cancel", ownedIn{Item: "t-bob"}, ErrNotOwner},
		{"user: an item with no owner", alice, "cancel", ownedIn{Item: "guest"}, ErrNotOwner},
		{"user: no grant for refunds", alice, "refund", ownedIn{}, ErrForbidden},
		{"user token narrows to read", aliceTok("access_test:read"), "cancel", ownedIn{Item: "t-alice"}, ErrForbidden},
		{"user token can't widen", aliceTok("access_test:refunds"), "refund", ownedIn{}, ErrForbidden},
		{"user token, own data", aliceTok("access_test"), "mine", ownedIn{}, nil},
		{"admin: perm group", admin, "refund", ownedIn{}, nil},
		{"admin: @all reaches others", admin, "cancel", ownedIn{Item: "t-bob"}, nil},
	}
	for _, c := range cases {
		_, err := runOp(c.a, c.op, c.in)
		if !errors.Is(err, c.want) && !(c.want == nil && err == nil) && !(c.want == ErrForbidden && isForbidden(err)) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func isForbidden(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "forbidden"
}

// A token scoped to another contract reaches a public op as anonymous; one scoped here, a session, or a discovery op
// keeps its identity.
func TestRunPublicStripsForeignTokens(t *testing.T) {
	withPolicy(t)
	kvTok := Auth{Kind: "token", Collection: "_superusers", RecordID: "su", Scopes: []string{"kv"}}
	if seen, _ := runOp(kvTok, "open", ownedIn{}); seen.Kind != "" {
		t.Errorf("a kv token reached a public op as %+v", seen)
	}
	if seen, _ := runOp(kvTok, "whoami", ownedIn{}); seen.Kind != "token" {
		t.Errorf("discovery lost the caller: %+v", seen)
	}
	here := Auth{Kind: "token", Collection: "users", RecordID: "alice", Scopes: []string{"access_test:read"}}
	if seen, _ := runOp(here, "open", ownedIn{}); seen.Kind != "token" {
		t.Errorf("a token scoped here lost its identity: %+v", seen)
	}
	session := Auth{Kind: "record", Collection: "users", RecordID: "alice"}
	if seen, _ := runOp(session, "open", ownedIn{}); seen.Kind != "record" {
		t.Errorf("a session lost its identity: %+v", seen)
	}
}

func TestNewWireRefusesMisnamedOwnerFields(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a misnamed owner field was accepted")
		}
	}()
	c := NewContract[accessIface]("access.bad/v1", One)
	NewWire(c, "access_bad", func(inner accessIface, g *Guard[accessIface]) accessIface { return inner },
		Op[accessIface]{Name: "mine", Owner: "ownr", In: reflect.TypeOf(ownedIn{})})
}

func TestGrantsNarrowAndParse(t *testing.T) {
	gs, err := ParseGrants([]string{"billing", "kv:read", "*@all"})
	if err != nil || gs[2] != (Grant{Scope: "*", All: true}) {
		t.Fatalf("parse: %v %v", gs, err)
	}
	if _, err := ParseGrant("Billing"); err == nil {
		t.Error("upper case parsed")
	}
	principal := Grants{{Scope: "billing"}, {Scope: "kv:read", All: true}}
	got := principal.Narrow([]string{"billing:read", "kv", "llm"}).Strings()
	if want := []string{"billing:read", "kv:read@all"}; !slices.Equal(got, want) {
		t.Errorf("narrow: %v, want %v", got, want)
	}
	if got := Everything.Narrow([]string{"kv@all"}).Strings(); !slices.Equal(got, []string{"kv@all"}) {
		t.Errorf("narrow everything: %v", got)
	}
	if ok, all := (Grants{{Scope: "billing"}}).Allows("billing", true); !ok || all {
		t.Error("allows own")
	}
	if ok, _ := (Grants{{Scope: "billing:read"}}).Allows("billing", false); ok {
		t.Error("read half writes")
	}
}

func TestWireScopes(t *testing.T) {
	got := map[string][]string{}
	for _, s := range accessWire.scopes() {
		got[s.Name] = s.Paths
	}
	want := map[string][]string{
		"access_test": {"/api/_c/access.test/v1", "/api/_c/access.test/v1/list", "/api/_c/access.test/v1/peek",
			"/api/_c/access.test/v1/mine", "/api/_c/access.test/v1/cancel"},
		"access_test:read":    {"/api/_c/access.test/v1/list", "/api/_c/access.test/v1/peek", "/api/_c/access.test/v1/mine"},
		"access_test:refunds": {"/api/_c/access.test/v1/refund"},
	}
	if len(got) != len(want) {
		t.Fatalf("scopes %v, want %v", got, want)
	}
	for name, paths := range want {
		if !slices.Equal(got[name], paths) {
			t.Errorf("%s: paths %v, want %v", name, got[name], paths)
		}
	}
	for _, tl := range accessWire.Tools(nil) {
		switch tl.Op {
		case "open":
			if tl.Scope != "" || !tl.Public {
				t.Errorf("open: %+v", tl)
			}
		case "peek", "list":
			if !tl.ReadOnly {
				t.Errorf("%s isn't read-only", tl.Op)
			}
		case "write":
			if tl.ReadOnly || tl.Scope != "access_test" {
				t.Errorf("write: %+v", tl)
			}
		}
	}
}
