package prewalk

import "testing"

// The threshold is the safety rail: a `prewalk` verdict below it counts as a no,
// because a wrong hand-off is paid in a model that cannot finish what it
// inherited.
func TestClassifyOnlyArmsAboveTheThreshold(t *testing.T) {
	if decision := Classify(0.55, 0.70); decision.Armed {
		t.Error("a below-threshold prewalk verdict armed")
	}
	if decision := Classify(0.84, 0.70); !decision.Armed {
		t.Error("a confident prewalk verdict did not arm")
	}
	if decision := Classify(0.70, 0.70); !decision.Armed {
		t.Error("the threshold itself did not arm")
	}
}

// The report is the whole point of suggest: a deployment reads it for a while
// and only then turns the feature on.
func TestClassifyReportsWhatItDecided(t *testing.T) {
	cases := []struct {
		probability float64
		want        string
	}{
		{0.84, "prewalk 0.84"},
		{0.55, "primary (prewalk 0.55)"},
		{0.06, "primary (prewalk 0.06)"},
		{1.0, "prewalk 1.00"},
		{0.0, "primary (prewalk 0.00)"},
		{1.25, "prewalk 1.00"},
	}

	for _, tc := range cases {
		if got := Classify(tc.probability, 0.70).Reported; got != tc.want {
			t.Errorf("report for %v = %q, want %q", tc.probability, got, tc.want)
		}
	}
}

// A follow-up like "do that" cannot be judged alone, so the context travels
// with it — and the current request stays last, because it is authoritative.
func TestStateCarriesTheFollowUpContext(t *testing.T) {
	state := State("do that", "fix the login bug", "I looked at it")

	if state == "" {
		t.Fatal("empty state")
	}
	if indexOf(state, "Current request") < indexOf(state, "Previous request") {
		t.Errorf("the current request is not last:\n%s", state)
	}
	if indexOf(state, "fix the login bug") < 0 {
		t.Errorf("the previous request is missing:\n%s", state)
	}
}

// A first task has no context, and an empty header would only add noise.
func TestStateOmitsEmptyParts(t *testing.T) {
	state := State("fix the bug", "", "")

	if indexOf(state, "Previous request") >= 0 {
		t.Errorf("an empty previous request was rendered:\n%s", state)
	}
	if indexOf(state, "fix the bug") < 0 {
		t.Errorf("the request is missing:\n%s", state)
	}
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
