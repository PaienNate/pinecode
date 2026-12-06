package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/internal/prompts"
)

func testData() prompts.TemplateData {
	return prompts.TemplateData{
		CWD:      "/tmp/project",
		OS:       "Linux",
		Shell:    "zsh",
		Time:     "2026-12-06 03:29 UTC",
		Language: "zh-CN",
	}
}

// 没有梯队的会话必须和加这个功能之前完全一样：一个字节都不动。
func TestSystemPromptReturnsBaseUntouchedForAnOrdinarySession(t *testing.T) {
	base := "You are a coding agent.\n\nTools in this session: `read`, `grep`\n"

	got, err := SystemPrompt(SystemPromptRequest{
		Role:      RoleOrdinary,
		Base:      base,
		Templates: prompts.Templates{},
		Data:      testData(),
	})
	if err != nil {
		t.Fatalf("SystemPrompt: %v", err)
	}
	if got != base {
		t.Fatalf("an ordinary session's prompt changed:\n--- want ---\n%s\n--- got ---\n%s", base, got)
	}
}

func TestLeaderPromptCarriesTheRoster(t *testing.T) {
	got, err := SystemPrompt(SystemPromptRequest{
		Role:      RoleLeader,
		Base:      "BASE PROMPT",
		Templates: prompts.Templates{},
		Data:      testData(),
		Staff: []StaffEntry{
			{Model: "qwen3-flash", NetTokens: 26000, Price: "¥0.9/M"},
			{Model: "gemma-4", NetTokens: 6000, Price: "本地"},
		},
	})
	if err != nil {
		t.Fatalf("SystemPrompt: %v", err)
	}

	for _, want := range []string{
		"BASE PROMPT",
		"- qwen3-flash · net 26k · ¥0.9/M",
		"- gemma-4 · net 6k · 本地",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the leader prompt is missing %q:\n%s", want, got)
		}
	}
}

func TestStaffPromptIsItsSeatAndNothingElse(t *testing.T) {
	got, err := SystemPrompt(SystemPromptRequest{
		Role:      RoleStaff,
		Base:      "BASE PROMPT",
		Templates: prompts.Templates{},
		Data:      testData(),
		Staff:     []StaffEntry{{Model: "qwen3-flash", NetTokens: 26000}},
	})
	if err != nil {
		t.Fatalf("SystemPrompt: %v", err)
	}

	if strings.Contains(got, "BASE PROMPT") {
		t.Error("a member inherited the planner's mode prompt; its window is the scarce resource")
	}

	// 认知边界：成员不知道梯队，不知道别人，不知道计划。
	for _, banned := range []string{"Members (net", "qwen3-flash"} {
		if strings.Contains(got, banned) {
			t.Errorf("the staff prompt leaks %q", banned)
		}
	}
}

func TestRosterIsEmptyWithoutMembers(t *testing.T) {
	if got := Roster(nil); got != "" {
		t.Fatalf("an empty roster rendered %q", got)
	}

	got, err := SystemPrompt(SystemPromptRequest{
		Role:      RoleLeader,
		Base:      "BASE",
		Templates: prompts.Templates{},
		Data:      testData(),
	})
	if err != nil {
		t.Fatalf("SystemPrompt: %v", err)
	}
	if !strings.Contains(got, "no members") {
		t.Errorf("a leader with no members was not told so:\n%s", got)
	}
}

func TestFormatTokens(t *testing.T) {
	cases := map[int]string{
		0:     "0",
		999:   "999",
		6000:  "6k",
		26000: "26k",
		26400: "26.4k",
		12800: "12.8k",
	}
	for in, want := range cases {
		if got := formatTokens(in); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestUnknownRoleIsAnError(t *testing.T) {
	if _, err := SystemPrompt(SystemPromptRequest{Role: "marshal", Base: "BASE"}); err == nil {
		t.Fatal("an unknown role rendered a prompt instead of failing")
	}
}

// writeFile drops one file into dir for the override tests.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// prompts.dir 可覆盖角色块，这与 agent.md 等模式模板是同一套约定。
func TestRoleSourcePrefersTheConfiguredDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "leader.md", "CUSTOM LEADER {{.Subagents}}")

	src, err := prompts.RoleSource(prompts.RoleLeader, prompts.Templates{Dir: dir})
	if err != nil {
		t.Fatalf("RoleSource: %v", err)
	}
	if !strings.HasPrefix(src, "CUSTOM LEADER") {
		t.Fatalf("prompts.dir did not override the leader block: %q", src)
	}

	got, err := SystemPrompt(SystemPromptRequest{
		Role:      RoleLeader,
		Base:      "BASE",
		Templates: prompts.Templates{Dir: dir},
		Data:      testData(),
		Staff:     []StaffEntry{{Model: "qwen3-flash", NetTokens: 26000}},
	})
	if err != nil {
		t.Fatalf("SystemPrompt: %v", err)
	}
	if !strings.Contains(got, "CUSTOM LEADER") || !strings.Contains(got, "qwen3-flash") {
		t.Errorf("a custom block did not receive the roster:\n%s", got)
	}
}
