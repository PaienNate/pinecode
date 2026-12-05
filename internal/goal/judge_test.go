package goal

import (
	"strings"
	"testing"
)

func TestGoalVerdict(t *testing.T) {
	for _, tc := range []struct{ in, want string }{{"bad", "not_met"}, {`{"verdict":"met","checklist":[]}`, "not_met"}, {`{"verdict":"met","checklist":[{"text":"lint","status":"unmet","evidence":"failed"}]}`, "not_met"}, {"```json\n" + `{"verdict":"met","reason":"ok","checklist":[{"text":"lint","status":"met","evidence":"tool #1 exit 0"}],"remaining":"none"}` + "\n```", "met"}, {`{"verdict":"needs_user","reason":"which config?"}`, "needs_user"}} {
		if got := ParseVerdict(tc.in); got.Verdict != tc.want {
			t.Errorf("%s: %+v", tc.in, got)
		}
	}
}
func TestGoalDigest(t *testing.T) {
	rows := []Evidence{{Goal: "other", Role: "toolResult", Content: "private"}, {Goal: "g", Role: "assistant", Content: "I passed"}, {Goal: "g", Role: "toolResult", Tool: "shell", Content: "exit 0: lint clean"}}
	d := BuildDigest("g", rows, 1000)
	if strings.Contains(d, "private") || !strings.Contains(d, "claims, not evidence") || !strings.Contains(d, "lint clean") {
		t.Fatal(d)
	}
	for i := 0; i < 50; i++ {
		rows = append(rows, Evidence{Goal: "g", Role: "toolResult", Tool: "shell", Content: "recent output 中文"})
	}
	d = BuildDigest("g", rows, 420)
	if len(d) > 420 || !strings.Contains(d, "omitted") || !strings.Contains(d, "recent output") {
		t.Fatal(d)
	}
}
