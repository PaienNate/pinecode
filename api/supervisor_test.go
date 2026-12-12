package api

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestSupervisorPeriodicServiceAndGracefulStop(t *testing.T) {
	t.Parallel()

	sup := newRootSupervisor()
	var ticks atomic.Int32
	sup.Add(periodicService("test-periodic", 10*time.Millisecond, func(context.Context) error {
		ticks.Add(1)
		return nil
	}))

	ctx, cancel := context.WithCancel(context.Background())
	done := sup.ServeBackground(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for ticks.Load() < 2 {
		if time.Now().After(deadline) {
			cancel()
			if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("supervisor error: %v", err)
			}
			t.Fatalf("periodic service did not tick at least twice, got %d", ticks.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected supervisor exit error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("supervisor did not stop cleanly after context cancel")
	}
}

func TestSupervisorRestartsPanickingService(t *testing.T) {
	t.Parallel()

	sup := newRootSupervisor()
	var starts atomic.Int32
	recovered := make(chan struct{})
	sup.Add(funcService("test-panic", func(ctx context.Context) error {
		n := starts.Add(1)
		if n == 1 {
			panic("boom")
		}
		if n == 2 {
			close(recovered)
		}
		<-ctx.Done()
		return ctx.Err()
	}))

	ctx, cancel := context.WithCancel(context.Background())
	done := sup.ServeBackground(ctx)
	defer func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("unexpected supervisor exit error: %v", err)
		}
	}()

	select {
	case <-recovered:
	case <-time.After(2 * time.Second):
		t.Fatalf("supervisor did not restart panicked service (starts=%d)", starts.Load())
	}
}
