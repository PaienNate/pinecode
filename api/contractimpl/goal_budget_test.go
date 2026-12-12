package contractimpl

import (
	"context"
	"os"
	"testing"

	"auth/api/contract"
	"auth/internal/core/goal"
	"auth/utils"
)

func TestGoalCommandPersistsTokenBudget(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("data", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("data/config.yaml", []byte("goal:\n  token_budget: 7300\n"), 0600); err != nil {
		t.Fatal(err)
	}
	previous := *utils.Current()
	cfg, err := utils.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { *cfg = previous })
	if cfg.Goal.TokenBudget != 7300 {
		t.Errorf("configured budget = %d, want 7300", cfg.Goal.TokenBudget)
	}
	for _, tc := range []struct {
		name, text, objective string
		budget                int64
	}{
		{"inherited", "document --tokens 0 literally", "document --tokens 0 literally", 7300},
		{"explicit_zero", "--tokens 0 verify CLI", "verify CLI", 0},
		{"explicit_positive", "--tokens 2k verify CLI", "verify CLI", 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newCompactionDB(t)
			runs := newRunRegistry()
			// Keep the wake on an existing worker: this test checks admission, not execution.
			runs.workers["ses_test"] = false
			call := New(Deps{DB: db, Runs: runs})
			_, err := call(context.Background(), "session.command", &contract.SessionCommandRequest{SessionID: "ses_test", Body: contract.SessionCommandRequestBody{Name: "goal", Text: tc.text}})
			if err != nil {
				t.Fatal(err)
			}
			g, err := goal.Latest(db, "ses_test")
			if err != nil || g == nil {
				t.Fatalf("read goal: %v, %v", g, err)
			}
			if g.TokenBudget != tc.budget || g.Objective != tc.objective {
				t.Fatalf("persisted (%q, %d), want (%q, %d)", g.Objective, g.TokenBudget, tc.objective, tc.budget)
			}
			t.Logf("persisted objective=%q budget=%d", g.Objective, g.TokenBudget)
		})
	}
}
