package firewall

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"pocketone.dev/ext/multisite"
)

func fwRequest(remote, path string, hdr map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://x.test"+path, nil)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func TestFirewallPeersAndClientIP(t *testing.T) {
	fw, err := NewFirewall(Config{
		AllowCIDRs:     []string{"173.245.48.0/20", "127.0.0.1"},
		TrustedProxies: []string{"173.245.48.0/20"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if fw.AllowPeer(fwRequest("8.8.8.8:1", "/", nil)) {
		t.Error("peer outside allow_cidrs must be refused")
	}
	if !fw.AllowPeer(fwRequest("173.245.48.9:1", "/", nil)) || !fw.AllowPeer(fwRequest("127.0.0.1:1", "/", nil)) {
		t.Error("allowed peers refused")
	}
	if got := fw.ClientIP(fwRequest("173.245.48.9:1", "/", map[string]string{"CF-Connecting-IP": "203.0.113.7"})); got.String() != "203.0.113.7" {
		t.Errorf("trusted proxy header: got %s", got)
	}
	if got := fw.ClientIP(fwRequest("173.245.48.9:1", "/", map[string]string{"X-Forwarded-For": "198.51.100.4, 10.0.0.1"})); got.String() != "198.51.100.4" {
		t.Errorf("X-Forwarded-For first hop: got %s", got)
	}
	if got := fw.ClientIP(fwRequest("127.0.0.1:1", "/", map[string]string{"CF-Connecting-IP": "203.0.113.7"})); got.String() != "127.0.0.1" {
		t.Errorf("header from an untrusted peer must be ignored: got %s", got)
	}

	// through the Handler: a refused peer gets 403 before anything else
	dir := multisite.NewDirectory(slog.New(slog.NewTextHandler(io.Discard, nil)))
	dir.Load([]multisite.Instance{{ID: "a", Hosts: []string{"a.test"}}})
	h := &multisite.Handler{Dir: dir, Gate: fw}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "http://a.test/api/health", nil)
	r.RemoteAddr = "8.8.8.8:1"
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("refused peer: %d", w.Code)
	}
}

func TestRateLimitsTrustedWeightsConcurrency(t *testing.T) {
	fw, _ := NewFirewall(Config{TrustedClients: []string{"198.51.100.0/24"}})
	withLimits := func(id string, rl RateLimits, trusted ...string) multisite.Instance {
		return multisite.Instance{ID: id, Extensions: map[string]any{"firewall": InstanceConfig{RateLimits: &rl, TrustedIPs: trusted}}}
	}
	check := func(remote, path string, inst multisite.Instance) (int, func()) {
		w := httptest.NewRecorder()
		rel, ok := fw.Admit(w, fwRequest(remote, path, nil), inst)
		if !ok {
			return w.Code, nil
		}
		return 200, rel
	}

	// files cost 1/10: with ip_hourly 1, ten file requests fit, the eleventh doesn't
	inst := withLimits("a", RateLimits{IPHourly: 1})
	for i := 0; i < 10; i++ {
		if code, rel := check("192.0.2.1:1", "/api/files/x/y/z.png", inst); code != 200 {
			t.Fatalf("file request %d: %d", i, code)
		} else {
			rel()
		}
	}
	if code, _ := check("192.0.2.1:1", "/api/files/x", inst); code != http.StatusTooManyRequests {
		t.Fatalf("11th file request: %d", code)
	}

	// trusted clients (process list or the instance's own) get the trusted limits
	inst = withLimits("b", RateLimits{IPHourly: 1, Trusted: &RateLimitSet{IPHourly: 3}}, "203.0.113.9")
	for _, ip := range []string{"198.51.100.5", "203.0.113.9"} {
		for i := 0; i < 3; i++ {
			if code, rel := check(ip+":1", "/api/health", inst); code != 200 {
				t.Fatalf("trusted %s request %d: %d", ip, i, code)
			} else {
				rel()
			}
		}
	}
	if code, _ := check("192.0.2.50:1", "/api/health", inst); code != 200 {
		t.Fatal("untrusted first request")
	}
	if code, _ := check("192.0.2.50:1", "/api/health", inst); code != http.StatusTooManyRequests {
		t.Fatal("untrusted second request should hit ip_hourly 1")
	}

	// concurrency: a held request keeps its slot until released
	inst = withLimits("c", RateLimits{IPConcurrent: 1, InstanceConcurrent: 2})
	_, hold := check("192.0.2.1:1", "/api/realtime", inst)
	if code, _ := check("192.0.2.1:1", "/api/health", inst); code != http.StatusTooManyRequests {
		t.Fatal("second concurrent request from the same IP should be refused")
	}
	_, hold2 := check("192.0.2.2:1", "/api/health", inst)
	if code, _ := check("192.0.2.3:1", "/api/health", inst); code != http.StatusTooManyRequests {
		t.Fatal("instance_concurrent 2 should refuse a third")
	}
	hold()
	hold2()
	if code, rel := check("192.0.2.1:1", "/api/health", inst); code != 200 {
		t.Fatal("slot not released")
	} else {
		rel()
	}

	// rate_limits: off
	inst = withLimits("d", RateLimits{Off: true})
	for i := 0; i < 50; i++ {
		if code, _ := check("192.0.2.1:1", "/api/health", inst); code != 200 {
			t.Fatal("rate_limits: off still limited")
		}
	}
}

// The whole path: per-instance extensions.firewall from instances.yaml, header names, 429.

// A trusted client (an SSR proxy) names its end user in a trusted_client_headers header: each user gets their own
// per-IP bucket with the trusted limits. The same header from an untrusted client is ignored (no spoofing).
func TestTrustedClientNamesEndUser(t *testing.T) {
	fw, err := NewFirewall(Config{TrustedClients: []string{"198.51.100.1"}, TrustedClientHeaders: []string{"X-Client-IP", "X-PocketHost-Client-IP"}})
	if err != nil {
		t.Fatal(err)
	}
	inst := func(id string, trusted ...string) multisite.Instance {
		rl := RateLimits{IPHourly: 1, InstanceHourly: 1000, Trusted: &RateLimitSet{IPHourly: 2, InstanceHourly: 1000}}
		return multisite.Instance{ID: id, Extensions: map[string]any{"firewall": InstanceConfig{RateLimits: &rl, TrustedIPs: trusted}}}
	}
	do := func(remote string, in multisite.Instance, hdr map[string]string) int {
		w := httptest.NewRecorder()
		rel, ok := fw.Admit(w, fwRequest(remote, "/api/health", hdr), in)
		if !ok {
			return w.Code
		}
		rel()
		return 200
	}
	user := func(h, ip string) map[string]string { return map[string]string{h: ip} }

	for _, c := range []struct {
		name, proxy, header string
		in                  multisite.Instance
	}{
		{"process trusted_clients, PocketHost's header", "198.51.100.1:1", "X-PocketHost-Client-IP", inst("a")},
		{"instance trusted_ips, default header", "203.0.113.50:1", "X-Client-IP", inst("b", "203.0.113.50")},
	} {
		// two users behind one proxy: each gets the trusted ip_hourly (2) of their own
		for _, u := range []string{"192.0.2.10", "192.0.2.11"} {
			for i := 0; i < 2; i++ {
				if code := do(c.proxy, c.in, user(c.header, u)); code != 200 {
					t.Fatalf("%s: user %s request %d: %d", c.name, u, i, code)
				}
			}
			if code := do(c.proxy, c.in, user(c.header, u)); code != http.StatusTooManyRequests {
				t.Fatalf("%s: user %s third request: %d, want 429", c.name, u, code)
			}
		}
	}

	// an untrusted client's header is ignored: its own (untrusted) bucket of 1, whatever user it names
	c := inst("c")
	if code := do("192.0.2.99:1", c, user("X-Client-IP", "192.0.2.10")); code != 200 {
		t.Fatalf("untrusted first: %d", code)
	}
	if code := do("192.0.2.99:1", c, user("X-Client-IP", "192.0.2.12")); code != http.StatusTooManyRequests {
		t.Fatalf("untrusted client naming another user must share its own bucket: %d", code)
	}
}

// CORS preflights don't count toward the hourly limits (as on the Node firewall), even once the IP is over its limit;
// a bare OPTIONS does count, and a preflight still takes a concurrency slot.
func TestPreflightsSkipHourlyLimits(t *testing.T) {
	fw, _ := NewFirewall(Config{})
	rl := RateLimits{IPHourly: 2, IPConcurrent: 1}
	inst := multisite.Instance{ID: "p", Extensions: map[string]any{"firewall": InstanceConfig{RateLimits: &rl}}}
	admit := func(method string, hdr map[string]string) (int, func()) {
		w := httptest.NewRecorder()
		r := fwRequest("192.0.2.7:1", "/api/collections/x/records", hdr)
		r.Method = method
		rel, ok := fw.Admit(w, r, inst)
		if !ok {
			return w.Code, nil
		}
		return 200, rel
	}
	preflight := map[string]string{"Origin": "https://app.test", "Access-Control-Request-Method": "GET"}

	for i := 0; i < 5; i++ {
		if code, rel := admit(http.MethodOptions, preflight); code != 200 {
			t.Fatalf("preflight %d: %d", i, code)
		} else {
			rel()
		}
	}
	for i := 0; i < 2; i++ {
		if code, rel := admit(http.MethodGet, nil); code != 200 {
			t.Fatalf("GET %d after preflights: %d (preflights were counted)", i, code)
		} else {
			rel()
		}
	}
	if code, _ := admit(http.MethodGet, nil); code != http.StatusTooManyRequests {
		t.Fatalf("third GET with ip_hourly 2: %d", code)
	}
	if code, rel := admit(http.MethodOptions, preflight); code != 200 {
		t.Fatalf("preflight over the hourly limit: %d", code)
	} else {
		rel()
	}
	if code, _ := admit(http.MethodOptions, nil); code != http.StatusTooManyRequests {
		t.Fatalf("bare OPTIONS over the hourly limit: %d", code)
	}

	// concurrency still applies to preflights
	_, hold := admit(http.MethodOptions, preflight)
	if code, _ := admit(http.MethodOptions, preflight); code != http.StatusTooManyRequests {
		t.Fatalf("second concurrent preflight with ip_concurrent 1: %d", code)
	}
	hold()
}
