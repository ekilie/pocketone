package jsvm

import (
	"errors"
	"testing"
	"time"
)

// A call that arrives after Close (a request still coming in while the app shuts down) gets ErrClosed or ErrTimeout,
// never a panic. With a WaitTimeout this short both the closed VM and the expired timer are ready when Do waits, so
// Do takes its timeout path about a quarter of the time, and that path interrupts the engine teardown already freed.
func TestDoAfterCloseDoesNotPanic(t *testing.T) {
	vm, err := New(VMConfig{WaitTimeout: time.Nanosecond}, nil)
	if err != nil {
		t.Fatal(err)
	}
	vm.Close()
	for range 200 {
		if err := vm.Do(func() {}); !errors.Is(err, ErrClosed) && !errors.Is(err, ErrTimeout) {
			t.Fatalf("Do after Close = %v, want ErrClosed or ErrTimeout", err)
		}
	}
}
