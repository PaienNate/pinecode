package mcp

import "testing"

// latch is a settled channel a test can inspect.
func latch() chan struct{} { return make(chan struct{}) }

// catalog is a retained payload a test can recognize.
func catalog(tool string) *Catalog {
	return &Catalog{Tools: []ToolInfo{{Server: "s", Name: tool}}}
}

func TestAdvanceStartingKeepsItsOwnWindow(t *testing.T) {
	settled := latch()
	first := Advance(Idle{}, Connecting{Started: 100, Settled: settled})

	starting, ok := first.(Starting)
	if !ok {
		t.Fatalf("%T, want Starting", first)
	}
	if starting.Started != 100 || starting.Settled != settled {
		t.Fatalf("starting = %+v, want the attempt handed in", starting)
	}

	// A second Connecting during the same attempt must not restart the clock:
	// a reconnect loop would otherwise extend the grace window forever.
	again := Advance(first, Connecting{Started: 999, Settled: latch()})
	if same, ok := again.(Starting); !ok || same.Started != 100 || same.Settled != settled {
		t.Fatalf("again = %+v, want the original attempt", again)
	}

	// A retry carries the previous attempt count across the new attempt.
	failed := Failed{Error: "boom", Retry: &Retry{Attempt: 3, RetryAt: 100}}
	retrying := Advance(failed, Connecting{Started: 2, Settled: latch()})
	if started, ok := retrying.(Starting); !ok || started.Retry == nil || started.Retry.Attempt != 3 {
		t.Fatalf("retrying = %+v, want the previous retry carried into the attempt", retrying)
	}
}

func TestAdvanceSettledOnlyLeavesStarting(t *testing.T) {
	started := Advance(Idle{}, Connecting{Started: 1, Settled: latch()})
	idle := Advance(started, Settled{})
	if _, ok := idle.(Idle); !ok {
		t.Fatalf("%T, want Idle", idle)
	}

	// Settled on anything else is not a state change.
	if got := Advance(Disabled{}, Settled{}); !IsDisabled(got) {
		t.Fatalf("%+v, want Disabled kept", got)
	}
	if got := Advance(Failed{Error: "x"}, Settled{}); RetainedOf(got) != nil || got.(Failed).Error != "x" {
		t.Fatalf("%+v, want the failure kept", got)
	}
}

func TestAdvanceRetainRefusesDisabled(t *testing.T) {
	// The reason the phases are types: a disabled row must not carry tools,
	// because a call through it would run a server the reader switched off.
	got := Advance(Disabled{}, Retain{Catalog: catalog("read")})
	if RetainedOf(got) != nil {
		t.Fatalf("%+v, want no retained tools", got)
	}
}

func TestAdvanceRetainKeepsThePhase(t *testing.T) {
	for name, phase := range map[string]Phase{
		"idle":      Idle{},
		"failed":    Failed{Error: "boom"},
		"needsAuth": NeedsAuth{Error: "sign in"},
	} {
		got := Advance(phase, Retain{Catalog: catalog("read")})
		retained := RetainedOf(got)
		if retained == nil || len(retained.Tools) != 1 {
			t.Fatalf("%s: %+v, want the catalog kept", name, got)
		}
	}

	// A nil catalog keeps what was already held rather than clearing it.
	held := Advance(Idle{Retained: catalog("read")}, Retain{})
	if RetainedOf(held) == nil {
		t.Fatal("a Retain with no catalog cleared the tools")
	}
}

func TestAdvanceFailAndAuthKeepTools(t *testing.T) {
	held := Idle{Retained: catalog("read")}

	failed := Advance(held, Fail{Error: "broke", Retry: &Retry{Attempt: 1, RetryAt: 50}})
	if typed, ok := failed.(Failed); !ok || typed.Error != "broke" || typed.Retry == nil {
		t.Fatalf("%+v, want a failed phase with a retry", failed)
	}
	if RetainedOf(failed) == nil {
		t.Fatal("a failure dropped the tools the model was told about")
	}

	auth := Advance(held, RequireAuth{Error: "401"})
	if typed, ok := auth.(NeedsAuth); !ok || typed.Error != "401" {
		t.Fatalf("%+v, want needs_auth", auth)
	}
	if RetryOf(auth) != nil {
		t.Fatal("needs_auth must not carry a retry: a login is not a retry")
	}
}

func TestAdvanceResetClearsTools(t *testing.T) {
	got := Advance(Failed{Error: "x", Retained: catalog("read")}, Reset{})
	if _, ok := got.(Idle); !ok {
		t.Fatalf("%T, want Idle", got)
	}
	if RetainedOf(got) != nil {
		t.Fatal("reset kept tools")
	}

	// Reset never revives a server the reader switched off.
	if got := Advance(Disabled{}, Reset{}); !IsDisabled(got) {
		t.Fatalf("%+v, want Disabled kept", got)
	}
}

func TestStatusOf(t *testing.T) {
	cases := []struct {
		name      string
		phase     Phase
		connected bool
		want      string
		error     string
	}{
		{"idle open", Idle{}, true, StatusConnected, ""},
		{"idle closed", Idle{}, false, StatusPending, ""},
		{"starting", Starting{Started: 1}, false, StatusPending, ""},
		{"disabled", Disabled{}, false, StatusDisabled, ""},
		{"needs auth", NeedsAuth{Error: "401"}, false, StatusNeedsAuth, "401"},
		{"failed", Failed{Error: "boom"}, false, StatusFailed, "boom"},
		// A failed server that still has tools reports failed, and its tools stay
		// callable. A consumer must not read "failed" as "no tools".
		{"failed with tools", Failed{Error: "boom", Retained: catalog("read")}, false, StatusFailed, "boom"},
	}

	for _, test := range cases {
		got := StatusOf(test.phase, test.connected)
		if got.Status != test.want || got.Error != test.error {
			t.Fatalf("%s: got %+v, want %s/%q", test.name, got, test.want, test.error)
		}
	}
}

func TestUnavailableNamesTheProblem(t *testing.T) {
	if got := Unavailable("goland", Failed{Error: "broke", Retry: &Retry{}}); !contains(got, "reconnects on the next call") {
		t.Fatalf("retrying failure = %q", got)
	}
	if got := Unavailable("goland", Failed{Error: "broke"}); !contains(got, "is not connected") {
		t.Fatalf("dead failure = %q", got)
	}
	if got := Unavailable("goland", Disabled{}); !contains(got, "switched off") {
		t.Fatalf("disabled = %q", got)
	}
	if got := Unavailable("goland", NeedsAuth{Error: "401"}); !contains(got, "sign-in") {
		t.Fatalf("needs auth = %q", got)
	}
}

// contains keeps the assertions readable without pulling in strings just for this.
func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
