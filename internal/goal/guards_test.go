package goal

import (
	"context"
	"errors"
	"strconv"
	"syscall"
	"testing"

	"github.com/openai/openai-go"
)

func TestGoalGuards(t *testing.T) {
	g := State{Status: "active", MaxRounds: 8}
	for i := range 8 {
		g = Advance(g, Verdict{Verdict: "not_met", Reason: strconv.Itoa(i)}, 0, 3)
		if i < 7 && g.Status != "active" {
			t.Fatal(i, g)
		}
	}
	if g.Status != "paused" || g.Rounds != 8 {
		t.Fatal(g)
	}
	g = State{Status: "active", MaxRounds: 8}
	for range 3 {
		g = Advance(g, Verdict{Verdict: "not_met", Reason: "same failure"}, 0, 3)
	}
	if g.Status != "paused" || g.Stalls != 3 {
		t.Fatal(g)
	}
	g = State{Status: "active", MaxRounds: 8, Rounds: 7, Stalls: 2}
	g = Advance(g, Verdict{Verdict: "not_met", Reason: "again"}, 1, 3)
	if g.Status != "active" || g.Rounds != 0 || g.Stalls != 0 || g.TotalRounds != 1 {
		t.Fatal(g)
	}
	// TotalRounds still bounds autonomous loops even when tools succeed every round.
	capped := State{Status: "active", MaxRounds: 2}
	for range 8 {
		capped = Advance(capped, Verdict{Verdict: "not_met", Reason: "spinning"}, 1, 3)
	}
	if capped.Status != "paused" || capped.TotalRounds != 8 {
		t.Fatalf("expected goal to pause at MaxRounds*4 total rounds, got %+v", capped)
	}
	g.TokenBudget = 12
	g.TokensUsed = 12
	if g.NextKind() != "wrapup" {
		t.Fatal(g)
	}
	g = EndBudget(g)
	if g.Status != "paused" || g.NextKind() != "" {
		t.Fatal(g)
	}
}

func TestGoalFailurePolicy(t *testing.T) {
	for _, tc := range []struct {
		err     error
		retries int
		want    string
	}{{&openai.Error{StatusCode: 401}, 0, "clear"}, {&openai.Error{StatusCode: 429}, 0, "pause"}, {&openai.Error{StatusCode: 503}, 0, "retry"}, {&openai.Error{StatusCode: 503}, 2, "pause"}, {errors.New("maximum context length exceeded"), 0, "pause"}, {syscall.ENOSPC, 0, "clear"}, {context.Canceled, 0, "pause"}} {
		if got := FailurePolicy(tc.err, tc.retries); got != tc.want {
			t.Errorf("%T: got %s want %s", tc.err, got, tc.want)
		}
	}
}
