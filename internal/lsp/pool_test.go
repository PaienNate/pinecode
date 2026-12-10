package lsp

import (
	"context"
	"strings"
	"testing"
)

func TestPoolDisabledBlocksClientForAndReflectsInStatus(t *testing.T) {
	pool := NewPool(nil)

	if !pool.HasSpec("gopls") || !pool.HasSpec("TypeScript") {
		t.Fatal("expected built-in specs gopls and typescript to exist")
	}
	if pool.HasSpec("nonexistent-lsp") {
		t.Fatal("did not expect unknown spec to exist")
	}

	pool.SetDisabled([]string{"gopls", "RUST"})
	if !pool.IsDisabled("gopls") || !pool.IsDisabled("rust") {
		t.Fatal("expected gopls and rust to be marked disabled")
	}
	if pool.IsDisabled("typescript") {
		t.Fatal("expected typescript to stay enabled")
	}

	_, _, err := pool.ClientFor(context.Background(), t.TempDir(), "main.go")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled error for gopls, got: %v", err)
	}

	statuses := pool.Status("")
	if len(statuses) != len(defaultSpecs) {
		t.Fatalf("got %d statuses, want %d", len(statuses), len(defaultSpecs))
	}
	byID := map[string]ServerStatus{}
	for _, s := range statuses {
		byID[s.ID] = s
	}
	if byID["gopls"].Enabled {
		t.Fatal("expected gopls status Enabled=false")
	}
	if byID["rust"].Enabled {
		t.Fatal("expected rust status Enabled=false")
	}
	if !byID["typescript"].Enabled {
		t.Fatal("expected typescript status Enabled=true")
	}
	if len(byID["gopls"].Extensions) != 1 || byID["gopls"].Extensions[0] != ".go" {
		t.Fatalf("unexpected gopls extensions: %+v", byID["gopls"].Extensions)
	}

	pool.SetDisabled(nil)
	if pool.IsDisabled("gopls") {
		t.Fatal("expected gopls to be re-enabled after clearing disabled list")
	}
}
