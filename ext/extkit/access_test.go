package extkit

import (
	"errors"
	"slices"
	"testing"
)

type accessIface interface{}

// a wire with one op per rule: a superuser write, a superuser read (GET), a POST read, a signed-in op, an anyone op and
// one in its own permission group.
var accessWire = func() *Wire[accessIface] {
	c := NewContract[accessIface]("access.test/v1", One)
	return NewWire(c, "access_test", func(inner accessIface, g *Guard[accessIface]) accessIface { return inner },
		Op[accessIface]{Name: "write"},
		Op[accessIface]{Name: "list", Method: "GET", Path: "list"},
		Op[accessIface]{Name: "peek", Path: "peek", Read: true},
		Op[accessIface]{Name: "mine", Path: "mine", Access: AccessSignedIn},
		Op[accessIface]{Name: "open", Path: "open", Access: AccessAnyone},
		Op[accessIface]{Name: "refund", Path: "refund", Perm: "refunds"},
	)
}()

func runOp(a Auth, op string) error {
	g := &Guard[accessIface]{w: accessWire, owner: "test"}
	in := struct{}{}
	_, err := Run(g, a, op, &in, func(*struct{}) (struct{}, error) { return struct{}{}, nil })
	return err
}

func TestRunAccessAndScopes(t *testing.T) {
	su := func(scopes ...string) Auth { return Auth{Kind: "token", Collection: "_superusers", Scopes: scopes} }
	user := Auth{Kind: "record", Collection: "users"}
	cases := []struct {
		name string
		a    Auth
		op   string
		want error
	}{
		{"anonymous, superuser op", Auth{}, "write", ErrUnauthorized},
		{"anonymous, anyone op", Auth{}, "open", nil},
		{"user, superuser op", user, "write", ErrNotSuperuser},
		{"user, signed-in op", user, "mine", nil},
		{"anonymous, signed-in op", Auth{}, "mine", ErrUnauthorized},
		{"full superuser", Auth{Kind: "superuser"}, "write", nil},
		{"write scope writes", su("access_test"), "write", nil},
		{"write scope reads (GET)", su("access_test"), "list", nil},
		{"write scope reads (POST read)", su("access_test"), "peek", nil},
		{"read half reads (GET)", su("access_test:read"), "list", nil},
		{"read half reads (POST read)", su("access_test:read"), "peek", nil},
		{"read half can't write", su("access_test:read"), "write", ErrForbidden},
		{"namespace doesn't reach a perm group", su("access_test"), "refund", ErrForbidden},
		{"perm group", su("access_test:refunds"), "refund", nil},
		{"other scope", su("kv"), "list", ErrForbidden},
	}
	for _, c := range cases {
		if err := runOp(c.a, c.op); !errors.Is(err, c.want) && !(c.want == nil && err == nil) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestWireScopesFromAccess(t *testing.T) {
	got := map[string][]string{}
	for _, s := range accessWire.scopes() {
		got[s.Name] = s.Paths
	}
	want := map[string][]string{
		"access_test":         {"/api/_c/access.test/v1", "/api/_c/access.test/v1/list", "/api/_c/access.test/v1/peek", "/api/_c/access.test/v1/mine"},
		"access_test:read":    {"/api/_c/access.test/v1/list", "/api/_c/access.test/v1/peek"},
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
			if tl.Scope != "" || tl.Access != AccessAnyone {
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
