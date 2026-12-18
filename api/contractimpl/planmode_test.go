package contractimpl

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/core/agent"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools"
	"auth/model"
)

func TestPlanProposalBindsReviewedContent(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample-plan.md")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("Implement the agreed change.")
	var proposal planProposal
	ask := func(choice string) tooling.AskQuestions {
		return func(_ context.Context, prompts []tooling.QuestionPrompt) (tooling.QuestionAnswer, error) {
			if len(prompts) != 1 || prompts[0].Question != "Implement the agreed change." {
				t.Fatalf("unexpected approval prompt: %+v", prompts)
			}
			return tooling.QuestionAnswer{Answers: [][]string{{choice}}}, nil
		}
	}
	if _, err := proposal.propose(context.Background(), "sample", root, false, ask("Keep planning")); err == nil || proposal.slug != "" {
		t.Fatalf("declined proposal was staged: %v", err)
	}
	if _, err := proposal.propose(context.Background(), "sample", root, false, ask("Approve")); err != nil {
		t.Fatal(err)
	}
	if got, err := proposal.verify(root); err != nil || got != "Implement the agreed change." {
		t.Fatalf("verify = %q, %v", got, err)
	}
	write("A different plan.")
	if _, err := proposal.verify(root); err == nil {
		t.Fatal("accepted a changed plan")
	}
}

func TestPlanToolSurfaceSavesAndRestoresOriginalTools(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir(), PlanMode: true}
	full := tools.Loadout(env, tools.Face{})
	surface, restricted := enterPlanToolSurface(full, env)

	has := func(list []piagent.AgentTool, name string) bool {
		for _, tool := range list {
			if tool.Name() == name {
				return true
			}
		}
		return false
	}

	if has(restricted, "shell") || has(restricted, "rm") {
		t.Fatal("plan mode restricted surface leaked mutating tools")
	}
	if !has(restricted, "propose") || !has(restricted, "read") || !has(restricted, "write") {
		t.Fatal("plan mode restricted surface missing required planning tools")
	}

	restored := surface.restore()
	if !has(restored, "shell") || !has(restored, "rm") {
		t.Fatal("restored tool surface lost pre-plan tools")
	}
	if has(restored, "propose") {
		t.Fatal("restored post-plan tool surface retained propose")
	}
}

func TestPlanYoloApprovalAndModelCommitTogether(t *testing.T) {
	db := newCompactionDB(t)
	const id = "ses_test"
	target := piagent.ModelRef{ID: "implementation", Provider: "prv_target"}
	if err := db.Exec(`CREATE TRIGGER reject_model_switch BEFORE UPDATE OF model ON session BEGIN SELECT RAISE(ABORT, 'test model update failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if err := recordPrewalkHandoff(db, id, target, planApprovalEntry("sample")); err == nil {
		t.Fatal("expected model update to fail")
	}
	if planApproved(db, id) || prewalkSpent(db, id) {
		t.Fatal("failed model update left a plan approval or handoff marker")
	}
	if err := db.Exec(`DROP TRIGGER reject_model_switch`).Error; err != nil {
		t.Fatal(err)
	}
	if err := recordPrewalkHandoff(db, id, target, planApprovalEntry("sample")); err != nil {
		t.Fatal(err)
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if !planApproved(db, id) || !prewalkSpent(db, id) || row.Model == "" {
		t.Fatalf("incomplete approval and model commit: %q", row.Model)
	}
}

func TestPlanToolSurfaceUnblocksTeamLeaderAndRestoresWriteFreeFace(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir(), PlanMode: true}
	leaderLoadout := tools.Loadout(env, tools.Face{Tools: agent.LeaderTools()})
	surface, restricted := enterPlanToolSurface(leaderLoadout, env)

	has := func(list []piagent.AgentTool, name string) bool {
		for _, tool := range list {
			if tool.Name() == name {
				return true
			}
		}
		return false
	}

	// During plan mode, leader receives local://-confined write/edit + propose.
	for _, want := range []string{"read", "todowrite", "question", "write", "edit", "propose"} {
		if !has(restricted, want) {
			t.Fatalf("team leader plan surface missing %q", want)
		}
	}
	if has(restricted, "shell") {
		t.Fatal("plan surface leaked shell")
	}

	// Upon approval, leader is restored to its original write-free face.
	restored := surface.restore()
	for _, forbidden := range []string{"write", "edit", "propose"} {
		if has(restored, forbidden) {
			t.Fatalf("restored leader surface leaked %q", forbidden)
		}
	}
	for _, keep := range []string{"read", "todowrite", "question", "shell"} {
		if !has(restored, keep) {
			t.Fatalf("restored leader surface lost %q", keep)
		}
	}
}
