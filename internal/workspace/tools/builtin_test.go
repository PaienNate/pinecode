package tools

import (
	"testing"

	"auth/internal/workspace/jobs"
	"auth/internal/workspace/tooling"
)

func TestLoadoutKeepsTheBuiltInTools(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir()}

	loadout := Loadout(env, Face{})
	if len(loadout) == 0 {
		t.Fatal("the loadout is empty")
	}

	names := make(map[string]bool, len(loadout))
	for _, tool := range loadout {
		names[tool.Name()] = true
	}

	// The MCP pool appends to this list. A workspace with no servers must still
	// get exactly the built-in set, so the append may not disturb it.
	//
	// `list` and `skill` carry those names because the session UI keeps a
	// dedicated renderer for each; `todowrite`, `webfetch` and `question` are the
	// tools that renderer set was built for.
	for _, name := range []string{
		"read", "list", "glob", "grep",
		"write", "edit", "apply_patch", "mkdir", "mv", "rm", "rmdir", "touch",
		"shell", "skill",
		"todowrite", "webfetch", "question",
	} {
		if !names[name] {
			t.Fatalf("%q is missing from the loadout: %v", name, names)
		}
	}
}

// A restricted face is the only thing standing between "the leadership group
// has no write tool" and a model that calls one anyway. So it is asserted from
// both sides here: what a face names arrives, what it does not name does not.
func TestLoadoutRoundTripsARestrictedFace(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir()}

	face := []string{"read", "grep"}
	loadout := Loadout(env, Face{Tools: face})

	got := make(map[string]bool, len(loadout))
	for _, tool := range loadout {
		got[tool.Name()] = true
	}

	if len(got) != len(face) {
		t.Fatalf("restricted loadout has %d tools, want %d: %v", len(got), len(face), got)
	}
	for _, name := range face {
		if !got[name] {
			t.Errorf("%q was named by the face but is not in the loadout", name)
		}
	}
	for _, name := range []string{"write", "edit", "apply_patch", "mkdir", "mv", "rm", "rmdir", "touch", "shell"} {
		if got[name] {
			t.Errorf("%q leaked into a restricted loadout that never named it", name)
		}
	}
}

// An empty (but non-nil) face is a legitimate answer: "this role gets nothing".
// It must not be confused with nil, which means "every tool".
func TestLoadoutTreatsAnEmptyFaceAsNothing(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir()}

	if loadout := Loadout(env, Face{Tools: []string{}}); len(loadout) != 0 {
		t.Fatalf("an empty face produced %d tools: %v", len(loadout), loadout)
	}
	if loadout := Loadout(env, Face{}); len(loadout) == 0 {
		t.Fatal("a nil face must offer every built-in tool")
	}
}

func TestLoadoutOffersProposeOnlyInPlanMode(t *testing.T) {
	has := func(env *tooling.Env, wanted string) bool {
		for _, tool := range Loadout(env, Face{}) {
			if tool.Name() == wanted {
				return true
			}
		}
		return false
	}
	if has(&tooling.Env{CWD: t.TempDir()}, "propose") {
		t.Fatal("propose was offered outside plan mode")
	}
	if !has(&tooling.Env{CWD: t.TempDir(), PlanMode: true}, "propose") {
		t.Fatal("propose was missing in plan mode")
	}
}

func TestLoadoutOffersJobOnlyWithManager(t *testing.T) {
	has := func(env *tooling.Env, wanted string) bool {
		for _, tool := range Loadout(env, Face{}) {
			if tool.Name() == wanted {
				return true
			}
		}
		return false
	}
	if has(&tooling.Env{CWD: t.TempDir()}, "job") {
		t.Fatal("job was offered without a job manager")
	}
	mgr := jobs.NewManager(jobs.ManagerConfig{})
	defer mgr.Shutdown()
	if !has(&tooling.Env{CWD: t.TempDir(), Jobs: mgr}, "job") {
		t.Fatal("job was missing when job manager is attached")
	}
}
