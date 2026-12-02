package mothership_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"

	resolvev1 "pocketone.dev/ext/contracts/instance/resolve/v1"
	watchv1 "pocketone.dev/ext/contracts/instance/watch/v1"
	"pocketone.dev/ext/extkit"
	"pocketone.dev/ext/mothership"
)

// blockingResolver answers edges and standing at once; a hostname resolve waits until its context ends, the way a
// slow query would, and counts the resolves still running.
type blockingResolver struct {
	started  chan struct{}
	inflight atomic.Int32
	after    atomic.Int32 // resolves that began after the app terminated
	done     atomic.Bool
}

func (r *blockingResolver) Resolve(ctx context.Context, q resolvev1.Query) (resolvev1.Resolution, error) {
	if r.done.Load() {
		r.after.Add(1)
	}
	r.inflight.Add(1)
	defer r.inflight.Add(-1)
	select {
	case r.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return resolvev1.Resolution{}, ctx.Err()
}

func (r *blockingResolver) Standing(context.Context, string) (resolvev1.Standing, error) {
	return resolvev1.Standing{}, nil
}

func (r *blockingResolver) Edges(context.Context) (resolvev1.EdgeList, error) {
	return resolvev1.EdgeList{}, nil
}

func (r *blockingResolver) Touches(context.Context, *core.Record) ([]string, error) { return nil, nil }

// Terminating the app stops the watch server's resolves before the app closes its database: a resolve that kept
// running read through a closed app and panicked (PocketHost's mothership, 2026-12-02).
func TestTerminateWaitsForResolves(t *testing.T) {
	app := core.NewBaseApp(core.BaseAppConfig{DataDir: t.TempDir()})
	if err := app.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.ResetBootstrapState() })

	res := &blockingResolver{started: make(chan struct{}, 1)}
	resolvev1.Contract.Provide(app, res)
	on := true
	if err := (&mothership.Server{Enabled: &on}).Register(app, nil); err != nil {
		t.Fatal(err)
	}
	w := watchv1.Contract.Must(app)

	ctx, su := context.Background(), extkit.Auth{Kind: "superuser"}
	st, err := w.Stream(ctx, su, watchv1.StreamInput{Edge: "e1"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hello := make(chan watchv1.Event, 1)
	go st.Run(ctx, func(ev any) error {
		if e, ok := ev.(watchv1.Event); ok && e.Kind == watchv1.KindHello {
			hello <- e
		}
		return nil
	})
	conn := (<-hello).Conn
	if _, err := w.Watch(ctx, su, watchv1.WatchInput{Conn: conn, Host: "a.example.test"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-res.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch never resolved")
	}

	// what PocketBase does on SIGTERM: OnTerminate's handlers, then the database closes
	var closedWith int32 = -1
	terminated := make(chan error, 1)
	go func() {
		terminated <- app.OnTerminate().Trigger(&core.TerminateEvent{App: app}, func(*core.TerminateEvent) error {
			closedWith = res.inflight.Load()
			res.done.Store(true)
			return nil
		})
	}()
	select {
	case err := <-terminated:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("terminate hung on a running resolve")
	}
	if closedWith != 0 {
		t.Fatalf("%d resolve(s) still running when the database would close", closedWith)
	}

	// a write after terminate starts no resolve
	if _, err := w.Watch(ctx, su, watchv1.WatchInput{Conn: conn, Host: "b.example.test"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := res.after.Load(); n != 0 {
		t.Fatalf("%d resolve(s) began after terminate", n)
	}
}
