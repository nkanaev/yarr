package ext

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type fake struct {
	runs atomic.Int32
	fn   func(ctx context.Context, n int32) error
}

func (f *fake) Name() string { return "fake" }
func (f *fake) Run(ctx context.Context) error {
	return f.fn(ctx, f.runs.Add(1))
}

func reset() { services = nil }

func TestRestartsAfterErrorAndPanicThenStops(t *testing.T) {
	reset()
	defer reset()
	f := &fake{fn: func(ctx context.Context, n int32) error {
		switch n {
		case 1:
			return errors.New("boom")
		case 2:
			panic("oops")
		}
		<-ctx.Done()
		return nil
	}}
	Register(f)

	ctx, cancel := context.WithCancel(context.Background())
	wait := Start(ctx)
	deadline := time.Now().Add(10 * time.Second)
	for f.runs.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if f.runs.Load() < 3 {
		t.Fatalf("service restarted %d times, want >= 3 runs", f.runs.Load())
	}
	cancel()
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("wait did not return after cancel")
	}
}
