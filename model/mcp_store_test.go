package model

import (
	"path/filepath"
	"testing"

	"auth/utils"
)

// openTestDB initializes a private database for one test.
func openTestDB(t *testing.T) {
	t.Helper()

	cfg := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "store.db"),
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := DBInit(cfg); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	t.Cleanup(DBClose)
}

func TestMCPStoreRoundTripsSwitches(t *testing.T) {
	openTestDB(t)
	store := NewMCPStore()

	if err := store.SetServerDisabled("/work/a", "ide", true); err != nil {
		t.Fatalf("set disabled: %v", err)
	}
	if err := store.SetDisabledTools("/work/a", "ide", []string{"write_file", "run"}); err != nil {
		t.Fatalf("set tools: %v", err)
	}

	states, err := store.ServerState("/work/a")
	if err != nil {
		t.Fatalf("state: %v", err)
	}

	state, ok := states["ide"]
	if !ok {
		t.Fatalf("state = %+v, want an entry for ide", states)
	}
	if !state.Disabled {
		t.Fatal("disabled did not round trip")
	}
	if len(state.DisabledTools) != 2 || state.DisabledTools[0] != "write_file" {
		t.Fatalf("tools = %v", state.DisabledTools)
	}
}

func TestMCPStoreKeepsTheTwoColumnsApart(t *testing.T) {
	openTestDB(t)
	store := NewMCPStore()

	// Setting one column must not clear the other: switching a server off is not a
	// reason to forget the tools the reader had already trimmed, and vice versa.
	if err := store.SetDisabledTools("/work/a", "ide", []string{"write_file"}); err != nil {
		t.Fatalf("set tools: %v", err)
	}
	if err := store.SetServerDisabled("/work/a", "ide", true); err != nil {
		t.Fatalf("set disabled: %v", err)
	}

	states, _ := store.ServerState("/work/a")
	if len(states["ide"].DisabledTools) != 1 {
		t.Fatalf("tools were cleared by the disabled write: %+v", states["ide"])
	}

	if err := store.SetDisabledTools("/work/a", "ide", nil); err != nil {
		t.Fatalf("clear tools: %v", err)
	}

	states, _ = store.ServerState("/work/a")
	if !states["ide"].Disabled {
		t.Fatalf("disabled was cleared by the tools write: %+v", states["ide"])
	}
}

func TestMCPStoreIsolatesWorkspaces(t *testing.T) {
	openTestDB(t)
	store := NewMCPStore()

	if err := store.SetServerDisabled("/work/a", "ide", true); err != nil {
		t.Fatalf("set: %v", err)
	}

	// Approving or switching off in one checkout says nothing about another.
	other, _ := store.ServerState("/work/b")
	if _, ok := other["ide"]; ok {
		t.Fatalf("state leaked between workspaces: %+v", other)
	}
}

func TestMCPStoreApprovesExactlyOneDeclaration(t *testing.T) {
	openTestDB(t)
	store := NewMCPStore()

	if store.Approved("/work/a", "ide", "fingerprint-1") {
		t.Fatal("approved before any approval was recorded")
	}

	if err := store.Approve("/work/a", "ide", "fingerprint-1"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	if !store.Approved("/work/a", "ide", "fingerprint-1") {
		t.Fatal("the recorded approval is not reported")
	}

	// A different declaration is a different decision.
	if store.Approved("/work/a", "ide", "fingerprint-2") {
		t.Fatal("an approval covered a declaration it never saw")
	}
	if store.Approved("/work/b", "ide", "fingerprint-1") {
		t.Fatal("an approval leaked to another workspace")
	}

	// Re-approving replaces rather than accumulates, so an edit withdraws the old
	// approval instead of leaving both valid.
	if err := store.Approve("/work/a", "ide", "fingerprint-2"); err != nil {
		t.Fatalf("re-approve: %v", err)
	}
	if store.Approved("/work/a", "ide", "fingerprint-1") {
		t.Fatal("the superseded approval still covers the old declaration")
	}
	if !store.Approved("/work/a", "ide", "fingerprint-2") {
		t.Fatal("the new approval is missing")
	}
}

func TestMCPStoreTreatsACorruptToolListAsNone(t *testing.T) {
	openTestDB(t)

	// A row written by something older or broken must not take the page down:
	// offering every tool is the recoverable direction.
	if err := GetDB().Create(&MCPServerStateModel{
		WorkspaceID:   "/work/a",
		Server:        "ide",
		DisabledTools: "{not json",
	}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	states, err := NewMCPStore().ServerState("/work/a")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if len(states["ide"].DisabledTools) != 0 {
		t.Fatalf("tools = %v, want none", states["ide"].DisabledTools)
	}
}
