package contractimpl

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/agent"
	"auth/internal/core/planmode"
	"auth/internal/core/prewalk"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools"
	"auth/model"
	"auth/utils"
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
	if err := db.Model(&model.SessionModel{}).Where("id = ?", id).Updates(map[string]any{
		"agent": planmode.AgentID, "pre_plan_model": `{"id":"prior","providerID":"prv"}`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER reject_model_switch BEFORE UPDATE OF model ON session BEGIN SELECT RAISE(ABORT, 'test model update failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	extra := map[string]any{"agent": planmode.BuildAgentID, "pre_plan_model": ""}
	if err := recordPrewalkHandoffArmWith(db, id, prewalk.Arm{Target: target}, extra, planApprovalEntry("sample")); err == nil {
		t.Fatal("expected model update to fail")
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if planApproved(db, id) || prewalkSpent(db, id) || row.AgentID != planmode.AgentID || row.PrePlanModel == "" {
		t.Fatalf("failed model update left partial state: %+v", row)
	}
	if err := db.Exec(`DROP TRIGGER reject_model_switch`).Error; err != nil {
		t.Fatal(err)
	}
	if err := recordPrewalkHandoffArmWith(db, id, prewalk.Arm{Target: target}, extra, planApprovalEntry("sample")); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if !planApproved(db, id) || !prewalkSpent(db, id) || row.Model == "" || row.AgentID != planmode.BuildAgentID || row.PrePlanModel != "" {
		t.Fatalf("incomplete approval and model commit: %+v", row)
	}
}

func TestParseModelRefString(t *testing.T) {
	ref := parseModelRefString("openai/gpt-5#high")
	if ref == nil || ref.ProviderID != "openai" || ref.ID != "gpt-5" || ref.Variant == nil || *ref.Variant != "high" {
		t.Fatalf("parseModelRefString = %+v", ref)
	}
	if parseModelRefString("bare-model") != nil {
		t.Fatal("model selector without a provider should not produce a reference")
	}
}

func TestAgentListExposesPlanAlongsideBuild(t *testing.T) {
	d := Deps{Directory: t.TempDir()}
	res, err := d.agentList(&contract.AgentListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	out := res.(*contract.AgentListResponse)
	ids := make([]string, 0, len(out.Body.Data))
	var plan *contract.AgentInfo
	for i := range out.Body.Data {
		info := out.Body.Data[i]
		ids = append(ids, string(info.ID))
		if planmode.Active(string(info.ID)) {
			plan = &out.Body.Data[i]
		}
	}
	if !strings.Contains(strings.Join(ids, ","), string(defaultAgent().ID)) || plan == nil {
		t.Fatalf("agent list = %v, want build and plan", ids)
	}
	if plan.Mode != "primary" || plan.Hidden {
		t.Fatalf("plan agent = %+v, want visible primary agent", plan)
	}
}

func TestSwitchSessionAgentSnapshotsAndRestoresModel(t *testing.T) {
	db := newCompactionDB(t)
	const id = "ses_test"
	buildModel := `{"id":"build-model","providerID":"prv","variant":"high"}`
	if err := db.Model(&model.SessionModel{}).Where("id = ?", id).Updates(map[string]any{
		"agent": planmode.BuildAgentID, "model": buildModel,
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := switchSessionAgent(db, id, planmode.AgentID); err != nil {
		t.Fatal(err)
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.AgentID != planmode.AgentID || row.PrePlanModel != buildModel || row.Model != buildModel {
		t.Fatalf("entering plan = %+v", row)
	}

	if err := switchSessionAgent(db, id, planmode.BuildAgentID); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.AgentID != planmode.BuildAgentID || row.PrePlanModel != "" || row.Model != buildModel {
		t.Fatalf("leaving plan = %+v", row)
	}
}

func TestRecordPlanApprovalSwitchesBackToBuildAndRestoresModel(t *testing.T) {
	db := newCompactionDB(t)
	const id = "ses_test"
	buildModel := `{"id":"build-model","providerID":"prv"}`
	planModel := `{"id":"plan-model","providerID":"prv"}`
	if err := db.Model(&model.SessionModel{}).Where("id = ?", id).Updates(map[string]any{
		"agent": planmode.AgentID, "model": planModel, "pre_plan_model": buildModel,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := recordPlanApproval(db, id, "sample"); err != nil {
		t.Fatal(err)
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.AgentID != planmode.BuildAgentID || row.PrePlanModel != "" || row.Model != buildModel || !planApproved(db, id) {
		t.Fatalf("approved session = %+v", row)
	}
}

func TestPlanCommandTogglesCurrentSessionAgent(t *testing.T) {
	db := newCompactionDB(t)
	const id = "ses_test"
	d := Deps{Directory: t.TempDir()}
	if text, err := d.planCommand(db, id, "on"); err != nil || !strings.Contains(text, "turned on") {
		t.Fatalf("plan on = %q, %v", text, err)
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.AgentID != planmode.AgentID {
		t.Fatalf("agent after /plan on = %q", row.AgentID)
	}
	if text, err := d.planCommand(db, id, "status"); err != nil || !strings.Contains(text, "on") {
		t.Fatalf("plan status = %q, %v", text, err)
	}
	if text, err := d.planCommand(db, id, "off"); err != nil || !strings.Contains(text, "turned off") {
		t.Fatalf("plan off = %q, %v", text, err)
	}
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.AgentID != planmode.BuildAgentID {
		t.Fatalf("agent after /plan off = %q", row.AgentID)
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

func TestPlanCommandOnClearsYoloAndSwitchRestoresTeam(t *testing.T) {
	cfgDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfgDir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cfgDir)
	t.Cleanup(func() {
		_ = setPlanModeYolo(false)
	})

	db := newCompactionDB(t)
	const id = "ses_test"
	buildModel := `{"id":"build-model","providerID":"prv"}`
	if err := db.Model(&model.SessionModel{}).Where("id = ?", id).Updates(map[string]any{
		"agent": planmode.BuildAgentID,
		"model": buildModel,
		"team":  "cadre-alpha",
	}).Error; err != nil {
		t.Fatal(err)
	}

	d := Deps{Directory: t.TempDir()}
	if text, err := d.planCommand(db, id, "yolo"); err != nil || !strings.Contains(text, "yolo") {
		t.Fatalf("plan yolo = %q, %v", text, err)
	}
	if !utils.Current().Agent.PlanMode.Yolo {
		t.Fatal("expected PlanMode.Yolo = true after /plan yolo")
	}

	if text, err := d.planCommand(db, id, "on"); err != nil || !strings.Contains(text, "turned on") {
		t.Fatalf("plan on = %q, %v", text, err)
	}
	if utils.Current().Agent.PlanMode.Yolo {
		t.Fatal("expected /plan on to clear PlanMode.Yolo")
	}

	// Simulate entering Plan with a configured plan model and returning to Build:
	// pre_plan_team should be restored alongside pre_plan_model.
	if err := db.Model(&model.SessionModel{}).Where("id = ?", id).Updates(map[string]any{
		"agent":          planmode.AgentID,
		"model":          `{"id":"plan-model","providerID":"prv"}`,
		"team":           "",
		"pre_plan_model": buildModel,
		"pre_plan_team":  "cadre-alpha",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := switchSessionAgent(db, id, planmode.BuildAgentID); err != nil {
		t.Fatalf("switchSessionAgent back to build: %v", err)
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.Model != buildModel || row.Team != "cadre-alpha" || row.PrePlanTeam != "" {
		t.Fatalf("restored session = %+v", row)
	}
}
