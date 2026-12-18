package skills

import (
	"strings"
	"testing"

	extskills "github.com/PaienNate/pineagent/skills"
)

func TestGoalWriter(t *testing.T) {
	s, ok := extskills.Find(Bundled(), "goal-writer")
	if !ok || s.Scope != extskills.ScopeBundled || !strings.Contains(s.Content, "/goal") {
		t.Fatalf("missing bundled goal writer: %+v", s)
	}
}
