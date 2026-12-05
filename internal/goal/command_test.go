package goal

import (
	"strings"
	"testing"
)

func TestParseGoalCommand(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Command
	}{
		{"", Command{Action: "status"}}, {"status", Command{Action: "status"}}, {"pause", Command{Action: "pause"}}, {"resume", Command{Action: "resume"}}, {"stop", Command{Action: "clear"}}, {"off", Command{Action: "clear"}}, {"reset", Command{Action: "clear"}}, {"none", Command{Action: "clear"}}, {"cancel", Command{Action: "clear"}}, {"clear", Command{Action: "clear"}},
		{"--replace --tokens 2k --model fixture 检查  --model 参数", Command{Action: "set", Replace: true, Model: "fixture", TokenBudget: 2000, HasTokenBudget: true, Objective: "检查  --model 参数"}}, {strings.Repeat("字", 4000), Command{Action: "set", Objective: strings.Repeat("字", 4000)}},
	} {
		got, err := ParseCommand(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseCommand(%q)=%+v, %v", tc.in, got, err)
		}
	}
	for _, v := range []string{strings.Repeat("字", 4001), "--tokens -1 test", "--tokens 999999999999999999m test", "--model", "--tokens 1k", "--other test"} {
		if _, err := ParseCommand(v); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
}
