package binary

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The upstream version must follow ui/.env, which every PocketBase release updates, so a merge that forgets to bump
// upstreamVersion fails here.
func TestUpstreamVersionMatchesUI(t *testing.T) {
	env, err := os.ReadFile("../../../ui/.env")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^PB_VERSION\s*=\s*"v?([^"]+)"`).FindSubmatch(env)
	if m == nil {
		t.Fatal("no PB_VERSION in ui/.env")
	}
	if got := string(m[1]); got != upstreamVersion {
		t.Fatalf("upstreamVersion = %q, ui/.env PB_VERSION = %q: bump upstreamVersion in version.go", upstreamVersion, got)
	}
	if s := versionString(); !strings.HasSuffix(s, "(PocketBase "+upstreamVersion+")") {
		t.Fatalf("versionString() = %q", s)
	}
}

// --version (or -v) with no command is answered before the config is read; with a command it's that command's flag.
func TestVersionRequested(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"--version"}, true},
		{[]string{"-v"}, true},
		{[]string{"--config", "x.yaml", "--version"}, true},
		{[]string{"--env-file", "edge.env", "-v"}, true},
		{nil, false},
		{[]string{"--help"}, false},
		{[]string{"serve", "--version"}, false},
		{[]string{"--config", "serve", "deploy", "-v"}, false},
		{[]string{"--", "--version"}, false},
	} {
		if got := versionRequested(c.args); got != c.want {
			t.Errorf("versionRequested(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}
