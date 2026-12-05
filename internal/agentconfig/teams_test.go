package agentconfig

import (
	"strings"
	"testing"
)

func catalog() TeamCatalog {
	return TeamCatalog{
		Models: []string{"zc/claude-opus-5.5", "local/qwen3-flash", "deepseek/deepseek-flash"},
		Skills: []string{"rpa-feat", "vue-best-practices"},
		MCPServers: map[string][]string{
			"jetbrains": {"list_files", "get_symbol"},
			"memory":    {"recall", "store"},
		},
	}
}

func validTeam() Team {
	return Team{
		Name: "feature-crew",
		Leadership: Leadership{
			Lead:  Member{Model: "zc/claude-opus-5.5"},
			Scope: Scope{Skills: []string{"rpa-feat"}, MCP: []string{"jetbrains/list_files"}},
		},
		Staff: Staff{
			Members: []Member{{Model: "local/qwen3-flash"}, {Model: "deepseek/deepseek-flash"}},
			Scope:   Scope{MCP: []string{"memory/*"}},
		},
	}
}

func TestValidateTeamsAcceptsACompleteTeam(t *testing.T) {
	cfg := Config{Teams: []Team{validTeam()}}

	warnings, err := cfg.ValidateTeams(catalog())
	if err != nil {
		t.Fatalf("ValidateTeams: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("a resolvable team produced warnings: %+v", warnings)
	}

	// 两个组的知悉范围各自独立，原样搬出来，不互相影响。
	team, ok := cfg.Team("feature-crew")
	if !ok {
		t.Fatal("Team did not find the team it just validated")
	}
	if got := team.Leadership.Scope.Skills; len(got) != 1 || got[0] != "rpa-feat" {
		t.Fatalf("leadership skills = %v", got)
	}
	if got := team.Staff.Scope.MCP; len(got) != 1 || got[0] != "memory/*" {
		t.Fatalf("staff mcp = %v", got)
	}
	if got := team.Staff.Members; len(got) != 2 {
		t.Fatalf("staff members = %v", got)
	}
}

func TestValidateTeamsRefusesDuplicateNames(t *testing.T) {
	cfg := Config{Teams: []Team{validTeam(), validTeam()}}

	_, err := cfg.ValidateTeams(catalog())
	if err == nil || !strings.Contains(err.Error(), "defined twice") {
		t.Fatalf("duplicate names were accepted: %v", err)
	}
}

func TestValidateTeamsRequiresALeadModel(t *testing.T) {
	team := validTeam()
	team.Leadership.Lead.Model = ""

	_, err := Config{Teams: []Team{team}}.ValidateTeams(catalog())
	if err == nil || !strings.Contains(err.Error(), "lead.model is required") {
		t.Fatalf("a team without a lead was accepted: %v", err)
	}
}

func TestValidateTeamsRefusesUnknownModels(t *testing.T) {
	team := validTeam()
	team.Staff.Members[1].Model = "local/gone"

	_, err := Config{Teams: []Team{team}}.ValidateTeams(catalog())
	if err == nil || !strings.Contains(err.Error(), "local/gone") {
		t.Fatalf("an unknown member model was accepted: %v", err)
	}
}

func TestValidateTeamsRefusesUnknownSkills(t *testing.T) {
	team := validTeam()
	team.Leadership.Scope.Skills = []string{"not-installed"}

	_, err := Config{Teams: []Team{team}}.ValidateTeams(catalog())
	if err == nil || !strings.Contains(err.Error(), "not-installed") {
		t.Fatalf("an unknown skill was accepted: %v", err)
	}
}

func TestValidateTeamsRefusesAMalformedMCPEntry(t *testing.T) {
	for _, entry := range []string{"jetbrains", "jetbrains/", "/list_files", "a/b/c"} {
		team := validTeam()
		team.Staff.Scope.MCP = []string{entry}

		_, err := Config{Teams: []Team{team}}.ValidateTeams(catalog())
		if err == nil {
			t.Fatalf("mcp entry %q was accepted", entry)
		}
	}
}

// MCP 是运行时连的：服务器现在没起，不该让配置存不进去。
func TestValidateTeamsWarnsAboutDisconnectedMCPInsteadOfFailing(t *testing.T) {
	team := validTeam()
	team.Leadership.Scope.MCP = []string{"goland/list_files"}

	warnings, err := Config{Teams: []Team{team}}.ValidateTeams(catalog())
	if err != nil {
		t.Fatalf("a disconnected server refused the save: %v", err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0].Detail, "not connected") {
		t.Fatalf("warnings = %+v", warnings)
	}
	if warnings[0].Team != "feature-crew" || warnings[0].Field != "leadership.scope.mcp" {
		t.Fatalf("a warning did not name its origin: %+v", warnings[0])
	}
}

func TestValidateTeamsWarnsAboutAnUnknownMCPTool(t *testing.T) {
	team := validTeam()
	team.Staff.Scope.MCP = []string{"jetbrains/nonexistent"}

	warnings, err := Config{Teams: []Team{team}}.ValidateTeams(catalog())
	if err != nil {
		t.Fatalf("an unknown tool refused the save: %v", err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0].Detail, "nonexistent") {
		t.Fatalf("warnings = %+v", warnings)
	}
}

// 没有梯队的部署必须与今天完全一致：校验通过、无警告、Team() 找不到东西。
func TestValidateTeamsOnAnEmptyConfig(t *testing.T) {
	warnings, err := Config{}.ValidateTeams(catalog())
	if err != nil || len(warnings) != 0 {
		t.Fatalf("empty config: warnings=%+v err=%v", warnings, err)
	}
	if _, ok := (Config{}).Team("anything"); ok {
		t.Fatal("an empty config reported a team")
	}
}
