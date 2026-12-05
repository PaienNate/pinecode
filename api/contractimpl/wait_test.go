package contractimpl

import (
	"context"
	"errors"
	"testing"
	"time"

	"auth/api/contract"
)

func TestSessionWaitForExecutionCleanup(t *testing.T) {
	db := newCompactionDB(t)
	runs := newRunRegistry()
	call := New(Deps{DB: db, Runs: runs})
	id := "ses_test"
	ctx := context.Background()
	if err := runs.acquire(ctx, id); err != nil {
		t.Fatal(err)
	}
	wait := func(ctx context.Context) error {
		_, err := call(ctx, "experimental.session.wait", &contract.ExperimentalSessionWaitRequest{SessionID: contract.SessionID(id)})
		return err
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := wait(cancelCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- wait(ctx) }()
	select {
	case err := <-done:
		t.Fatalf("returned before execution released gate: %v", err)
	case <-time.After(15 * time.Millisecond):
	}
	runs.release(id)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not settle")
	}
	if err := wait(ctx); err != nil {
		t.Fatalf("idle wait: %v", err)
	}
}
