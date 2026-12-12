package contractimpl

import (
	"testing"

	"auth/api/contract"
	"auth/internal/core/agent"
	"auth/internal/host/agentconfig"
	"auth/model"
)

func TestTeamFromInfoKeepsTheConfiguredHalvesOnly(t *testing.T) {
	info := contract.TeamSaveTeam{
		Name: "  feature-crew  ",
		Leadership: contract.TeamSaveGroup{
			Members: []contract.TeamSaveMember{{Model: "zc/claude-opus-5.5"}},
			Scope:   contract.TeamSaveScope{Skills: []string{"rpa-feat", " "}, MCP: []string{"jetbrains/list_files"}},
		},
		Staff: contract.TeamSaveGroup{
			Members: []contract.TeamSaveMember{{Model: "local/qwen3-flash"}, {Model: "  "}},
			Scope:   contract.TeamSaveScope{},
		},
	}

	team := teamFromInfo(info)
	if team.Name != "feature-crew" {
		t.Fatalf("name = %q", team.Name)
	}
	if team.Leadership.Lead.Model != "zc/claude-opus-5.5" {
		t.Fatalf("lead = %q", team.Leadership.Lead.Model)
	}
	if len(team.Staff.Members) != 1 || team.Staff.Members[0].Model != "local/qwen3-flash" {
		t.Fatalf("members = %+v", team.Staff.Members)
	}
	// 空白项在保存前就该消失，否则界面上会多出一条看不见的技能。
	if len(team.Leadership.Scope.Skills) != 1 {
		t.Fatalf("skills = %v", team.Leadership.Scope.Skills)
	}
	if len(team.Staff.Scope.Skills) != 0 {
		t.Fatalf("empty staff skills = %v", team.Staff.Scope.Skills)
	}
}

func TestSplitModelRef(t *testing.T) {
	if name, model := splitModelRef("zc/claude-opus-5.5"); name != "zc" || model != "claude-opus-5.5" {
		t.Fatalf("splitModelRef = %q, %q", name, model)
	}
	if name, model := splitModelRef("local-only"); name != "" || model != "local-only" {
		t.Fatalf("splitModelRef = %q, %q", name, model)
	}
}

// 净值必须是"窗口减掉这一组的开销"之后的数：一把手与成员的工具面不同，
// 同一个窗口算出来就该不同；窗口小到装不下开销时给 0，而不是负数。
func TestNetTokensAccountsForTheRoleOverhead(t *testing.T) {
	leader := netTokens(200000, agent.LeaderTools())
	staff := netTokens(200000, agent.StaffTools())

	if leader <= 0 || staff <= 0 {
		t.Fatalf("leader=%d staff=%d", leader, staff)
	}
	if leader == staff {
		t.Fatal("two different tool faces produced the same net figure; the schemas are not being counted")
	}
	if leader < 100000 {
		t.Fatalf("a 200k window left only %d tokens; the overhead estimate is eating the window", leader)
	}
	if got := netTokens(1024, agent.StaffTools()); got != 0 {
		t.Fatalf("a window smaller than the overhead reported %d", got)
	}
	if got := netTokens(0, agent.StaffTools()); got != 0 {
		t.Fatalf("an unknown window reported %d", got)
	}
}

func TestTeamWindowUsesThePickerCatalogForBothRefForms(t *testing.T) {
	rows := []model.ProviderModel{{ID: "prv_fixture", Name: "legacy", SelectedModels: `[{"id":"unknown","context_window":27000}]`}}
	for _, ref := range []string{"prv_fixture/unknown", "legacy/unknown"} {
		info := memberInfo(rows, agentconfig.Member{Model: ref}, agent.StaffTools())
		if info.ContextWindow != 27000 || info.Model != "prv_fixture/unknown" {
			t.Fatalf("%s: %+v", ref, info)
		}
	}
}

func TestResolveTeamModelNamesTheProblem(t *testing.T) {
	providers := []model.ProviderModel{{ID: "prv_1", Name: "zc"}}

	if row, apiModel, err := resolveTeamModel(providers, "zc/claude-opus-5.5"); err != nil || row.ID != "prv_1" || apiModel != "claude-opus-5.5" {
		t.Fatalf("resolveTeamModel = %v %q %v", row.ID, apiModel, err)
	}
	if _, _, err := resolveTeamModel(providers, "gone/model"); err == nil {
		t.Fatal("an unconfigured provider resolved")
	}
	if _, _, err := resolveTeamModel(providers, "model-without-provider"); err == nil {
		t.Fatal("a reference without a provider resolved")
	}
}
