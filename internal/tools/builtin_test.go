package tools

import (
	"testing"

	"auth/internal/tooling"
)

func TestLoadoutKeepsTheBuiltInTools(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir()}

	loadout := Loadout(env)
	if len(loadout) == 0 {
		t.Fatal("the loadout is empty")
	}

	names := make(map[string]bool, len(loadout))
	for _, tool := range loadout {
		names[tool.Name()] = true
	}

	// The MCP pool appends to this list. A workspace with no servers must still
	// get exactly the built-in set, so the append may not disturb it.
	for _, name := range []string{"read", "write", "edit", "shell", "load_skill"} {
		if !names[name] {
			t.Fatalf("%q is missing from the loadout: %v", name, names)
		}
	}
}
