package servetray

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExplorerControl(t *testing.T) {
	state := t.TempDir()
	folder := t.TempDir()
	var calls atomic.Int32
	stop, err := StartControl(context.Background(), state, "http://127.0.0.1:4007", func(got string) (string, error) {
		if got != folder {
			t.Errorf("folder %q, want %q", got, folder)
		}
		calls.Add(1)
		return "session-1", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	st, err := readOpenControl(state)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(st.Control, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || calls.Load() != 0 {
		t.Fatalf("anonymous request: %d, calls %d", resp.StatusCode, calls.Load())
	}
	target, err := OpenProject(state, folder)
	if err != nil || target != "http://127.0.0.1:4007/server/aHR0cDovLzEyNy4wLjAuMTo0MDA3/session/session-1" || calls.Load() != 1 {
		t.Fatalf("open project: %q, %v, calls %d", target, err, calls.Load())
	}
	stop()
	if _, err := os.Stat(openControlPath(state)); !os.IsNotExist(err) {
		t.Fatalf("control state was not cleaned up: %v", err)
	}
}

func TestWithoutInteractiveDesktopRunsServer(t *testing.T) {
	ctx := context.Background()
	called := false
	err := Run(ctx, Options{}, func(got context.Context) error { called = got == ctx; return nil })
	if err != nil || !called {
		t.Fatalf("server not run: %v", err)
	}
}
