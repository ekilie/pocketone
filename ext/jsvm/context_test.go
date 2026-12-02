package jsvm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const contextHooksJS = `
let bg = "pending"
const why = (e) => String((e && e.message) || e)
const run = async (e, f) => { try { return e.string(200, "resolved " + await f()) } catch (err) { return e.string(200, why(err)) } }

routerAdd("GET", "/timeout", (e) => run(e, () => block.async(new TimeoutContext(1), "t")))
routerAdd("GET", "/background", (e) => {
	;(async () => {
		try { await block.async(new TimeoutContext(1), "bg"); bg = "resolved" } catch (err) { bg = why(err) }
	})()
	return e.string(200, "answered")
})
routerAdd("GET", "/bg", (e) => e.string(200, bg))
routerAdd("GET", "/hang", async (e) => e.string(200, await block.async("hang")))
routerAdd("GET", "/cancel", (e) => {
	const c = new CancelContext()
	setTimeout(() => c.cancel(), 30)
	return run(e, () => block.async(c, "c"))
})
routerAdd("GET", "/reason", (e) => {
	const c = new CancelContext()
	setTimeout(() => c.cancel("changed my mind"), 30)
	return run(e, () => block.async(c, "r"))
})
routerAdd("GET", "/already", (e) => {
	const c = new CancelContext()
	c.cancel()
	return run(e, () => block.async(c, "a"))
})
routerAdd("GET", "/either", (e) => {
	const stop = new CancelContext()
	const ctx = new TimeoutContext(10, stop) // ten seconds, or until stop.cancel()
	setTimeout(() => stop.cancel("stopped"), 30)
	return run(e, () => block.async(ctx, "either"))
})
routerAdd("GET", "/stubborn", (e) => {
	const c = new CancelContext()
	setTimeout(() => c.cancel(), 30)
	return run(e, () => stubborn.async(c, 300))
})
routerAdd("GET", "/plain", (e) => run(e, async () => double(21) + " " + await double.async(21)))
routerAdd("GET", "/own-ctx", (e) => run(e, () => double.async(e.request.context(), 21)))
routerAdd("GET", "/finished", (e) => {
	const c = new CancelContext()
	return run(e, async () => { const v = await double.async(c, 21); c.cancel(); return v })
})
`

// blocker is a Go function that blocks until its context ends and reports why.
type blocker struct {
	started chan string
	causes  chan error
}

func newBlocker() *blocker {
	return &blocker{started: make(chan string, 16), causes: make(chan error, 16)}
}

func (b *blocker) fn(ctx context.Context, label string) (string, error) {
	b.started <- label
	select {
	case <-ctx.Done():
		b.causes <- context.Cause(ctx)
		return "", ctx.Err()
	case <-time.After(10 * time.Second):
		b.causes <- nil
		return "never cancelled", nil
	}
}

func (b *blocker) cause(t *testing.T) error {
	t.Helper()
	select {
	case err := <-b.causes:
		if err == nil {
			t.Fatal("the Go function's context was never cancelled")
		}
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("the Go function's context was never cancelled")
	}
	return nil
}

func contextApp(t *testing.T, cfg VMConfig) (*blocker, func(string) (int, string), http.Handler) {
	t.Helper()
	_, vm, h := pbApp(t, cfg, contextHooksJS)
	b := newBlocker()
	if err := vm.Set("block", b.fn); err != nil {
		t.Fatal(err)
	}
	if err := vm.Set("double", func(ctx context.Context, x int) int {
		if ctx == nil {
			return -1
		}
		return x * 2
	}); err != nil {
		t.Fatal(err)
	}
	// takes a context but ignores it
	if err := vm.Set("stubborn", func(ctx context.Context, ms int) int {
		time.Sleep(time.Duration(ms) * time.Millisecond)
		return ms
	}); err != nil {
		t.Fatal(err)
	}
	return b, func(u string) (int, string) { return get(t, h, "GET", u) }, h
}

// A TimeoutContext passed to .async rejects the call on time and cancels the Go function's context.
func TestTimeoutContextAsync(t *testing.T) {
	b, q, _ := contextApp(t, VMConfig{})
	start := time.Now()
	code, body := q("/timeout")
	if code != 200 || body != "context deadline exceeded" {
		t.Fatalf("/timeout: %d %q", code, body)
	}
	if d := time.Since(start); d < 900*time.Millisecond || d > 2*time.Second {
		t.Fatalf("rejected after %s, want ~1s", d)
	}
	if err := b.cause(t); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Go saw %v, want DeadlineExceeded", err)
	}
}

// A TimeoutContext keeps bounding a call after the request was answered (it's a Go timer, not setTimeout).
func TestTimeoutContextAfterResponse(t *testing.T) {
	b, q, _ := contextApp(t, VMConfig{})
	if code, body := q("/background"); code != 200 || body != "answered" {
		t.Fatalf("/background: %d %q", code, body)
	}
	if err := b.cause(t); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Go saw %v, want DeadlineExceeded", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, body := q("/bg")
		if body == "context deadline exceeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background call: %q, want context deadline exceeded", body)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// When the request a handler serves is given up (the client left), the Go function's context is cancelled.
func TestOwnerGiveUpCancelsContext(t *testing.T) {
	b, _, h := contextApp(t, VMConfig{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-b.started
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/hang", nil).WithContext(ctx))
	if err := b.cause(t); !errors.Is(err, ErrAbandoned) {
		t.Fatalf("Go saw %v, want ErrAbandoned", err)
	}
}

// Past AwaitLimit the Go function's context is cancelled too.
func TestAwaitLimitCancelsContext(t *testing.T) {
	b, q, _ := contextApp(t, VMConfig{AwaitLimit: 100 * time.Millisecond})
	if code, _ := q("/hang"); code == 200 {
		t.Fatal("/hang succeeded")
	}
	if err := b.cause(t); !errors.Is(err, ErrTimeout) {
		t.Fatalf("Go saw %v, want ErrTimeout", err)
	}
}

// CancelContext.cancel() rejects the call and cancels the Go function's context; a reason becomes the cause.
func TestCancelContext(t *testing.T) {
	b, q, _ := contextApp(t, VMConfig{})
	if _, body := q("/cancel"); body != "context canceled" {
		t.Fatalf("/cancel: %q", body)
	}
	if err := b.cause(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("Go saw %v, want Canceled", err)
	}
	if _, body := q("/reason"); body != "context canceled: changed my mind" {
		t.Fatalf("/reason: %q", body)
	}
	if err := b.cause(t); !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "changed my mind") {
		t.Fatalf("Go saw %v, want Canceled with the reason", err)
	}
	if _, body := q("/already"); body != "context canceled" {
		t.Fatalf("/already: %q", body)
	}
	b.cause(t)
}

// A CancelContext as a TimeoutContext's parent stops the call at whichever comes first.
func TestCancelContextAsParent(t *testing.T) {
	b, q, _ := contextApp(t, VMConfig{})
	start := time.Now()
	if _, body := q("/either"); body != "context canceled: stopped" {
		t.Fatalf("/either: %q", body)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("rejected after %s, want ~30ms", d)
	}
	b.cause(t)
}

// The promise rejects as soon as JS's context ends, even when the Go function ignores its context.
func TestContextRejectsWithoutWaitingForGo(t *testing.T) {
	_, q, _ := contextApp(t, VMConfig{})
	start := time.Now()
	if _, body := q("/stubborn"); body != "context canceled" {
		t.Fatalf("/stubborn: %q", body)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("rejected after %s, want ~30ms (not the Go function's 300ms)", d)
	}
}

// A context.Context first parameter is supplied by the engine, sync and async; a Go context JS passes is used,
// and cancelling it after the call finished changes nothing.
func TestContextParameter(t *testing.T) {
	_, q, _ := contextApp(t, VMConfig{})
	for path, want := range map[string]string{
		"/plain":    "resolved 42 42",
		"/own-ctx":  "resolved 42",
		"/finished": "resolved 42",
	} {
		if _, body := q(path); body != want {
			t.Errorf("%s: %q, want %q", path, body, want)
		}
	}
}
