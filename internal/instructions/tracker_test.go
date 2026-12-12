package instructions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrackerDiscoversSubdirInstructionsAndDeduplicatesSymlinks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	rootAgents := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(rootAgents, []byte("# Root Rules\nUse gofmt."), 0o600); err != nil {
		t.Fatalf("write root AGENTS.md: %v", err)
	}
	// Symlink CLAUDE.md -> AGENTS.md must not duplicate content.
	_ = os.Symlink(rootAgents, filepath.Join(root, "CLAUDE.md"))

	subDir := filepath.Join(root, "ui", "packages", "app")
	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	subAgents := filepath.Join(subDir, "AGENTS.md")
	if err := os.WriteFile(subAgents, []byte("# App Rules\nUse SolidJS."), 0o600); err != nil {
		t.Fatalf("write sub AGENTS.md: %v", err)
	}

	tracker := NewTracker(root)
	body, ok := tracker.Reminder(nil)
	if !ok {
		t.Fatalf("expected root AGENTS.md to be discovered")
	}
	if !strings.Contains(body, "## AGENTS.md") || strings.Contains(body, "## CLAUDE.md") {
		t.Fatalf("expected AGENTS.md without duplicated symlink CLAUDE.md, got:\n%s", body)
	}
	if strings.Contains(body, "App Rules") {
		t.Fatalf("subdirectory AGENTS.md should be discovered lazily, not at startup")
	}

	// Touching a nested file discovers subdirectory AGENTS.md.
	tracker.ObserveToolArgs("read", json.RawMessage(`{"path":"ui/packages/app/src/index.tsx"}`))
	body2, ok := tracker.Reminder(nil)
	if !ok {
		t.Fatalf("expected reminder after subdir discovery")
	}
	if !strings.Contains(body2, "## ui/packages/app/AGENTS.md") || !strings.Contains(body2, "Use SolidJS.") {
		t.Fatalf("expected subdirectory AGENTS.md in reminder, got:\n%s", body2)
	}
	if !strings.Contains(body2, `"added":["ui/packages/app/AGENTS.md"]`) {
		t.Fatalf("expected diff metadata with added subdir file, got:\n%s", body2)
	}

	// Modifying the subdir AGENTS.md is picked up cleanly on next reminder.
	if err := os.WriteFile(subAgents, []byte("# App Rules\nUse SolidJS + Query."), 0o600); err != nil {
		t.Fatalf("rewrite sub AGENTS.md: %v", err)
	}
	body3, _ := tracker.Reminder(nil)
	if !strings.Contains(body3, `"changed":["ui/packages/app/AGENTS.md"]`) {
		t.Fatalf("expected diff metadata with changed subdir file, got:\n%s", body3)
	}
}

func TestTrackerLoadsConfiguredExtraInstructions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	extraDir := t.TempDir()
	extraFile := filepath.Join(extraDir, "team-conventions.md")
	if err := os.WriteFile(extraFile, []byte("# Team Rules\nAlways write race tests."), 0o600); err != nil {
		t.Fatalf("write extra file: %v", err)
	}
	extraSubDir := filepath.Join(extraDir, "shared")
	if err := os.MkdirAll(extraSubDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(extraSubDir, "AGENTS.md"), []byte("# Shared Dir\nNo CGO."), 0o600); err != nil {
		t.Fatalf("write shared AGENTS.md: %v", err)
	}

	tracker := NewTracker(root, extraFile, extraSubDir)
	body, ok := tracker.Reminder(nil)
	if !ok {
		t.Fatalf("expected extra instructions to load")
	}
	if !strings.Contains(body, "Always write race tests.") || !strings.Contains(body, "No CGO.") {
		t.Fatalf("expected both extra file and extra dir AGENTS.md in reminder, got:\n%s", body)
	}
}
