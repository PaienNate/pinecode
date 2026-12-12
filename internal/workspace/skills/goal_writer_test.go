package skills

import (
	"strings"
	"testing"
)

func TestGoalWriter(t *testing.T) {
	s, ok := Find(Bundled(), "goal-writer")
	if !ok || s.Scope != ScopeBundled || !strings.Contains(s.Content, "/goal") {
		t.Fatalf("missing bundled goal writer: %+v", s)
	}
}
