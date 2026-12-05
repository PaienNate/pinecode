package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/internal/prompts"
)

func testData() prompts.TemplateData {
	return prompts.TemplateData{CWD: "/tmp/project"}
}

// 没有梯队的会话必须和加这个功能之前完全一样：一个字节都不动。
// 这条比任何新功能都重要，所以放在第一个。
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

func TestLeaderPromptCarriesTheRosterAndItsOwnSeat(t *testing.T) {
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

	// 三层都在：模式提示、角色块、编制。
	for _, want := range []string{
		"BASE PROMPT",
		"你是这个梯队的一把手",
		"- qwen3-flash · 净 26k · ¥0.9/M",
		"- gemma-4 · 净 6k · 本地",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the leader prompt is missing %q:\n%s", want, got)
		}
	}

	// 成员的交付规则不该出现在一把手这里：那是另一个人的职责。
	if strings.Contains(got, "只回一个结果") {
		t.Error("the leader prompt carries the staff reporting rules")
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
	if !strings.Contains(got, "只回一个结果") {
		t.Errorf("the staff prompt is missing its reporting rules:\n%s", got)
	}

	// 认知边界：成员不知道梯队，不知道别人，不知道计划。
	for _, banned := range []string{"成员（净值", "一把手", "qwen3-flash"} {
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
	if !strings.Contains(got, "本梯队没有成员") {
		t.Errorf("a leader with no members was not told so:\n%s", got)
	}
}

// 系统提示是 provider 的缓存前缀：里面混进任何每回合变化的东西，症状是
// "变慢变贵"，不会报错。所以渲染必须可重复，且不含时钟。
func TestSystemPromptIsFrozenAcrossRenders(t *testing.T) {
	req := SystemPromptRequest{
		Role:      RoleLeader,
		Base:      "BASE",
		Templates: prompts.Templates{},
		Data:      testData(),
		Staff:     []StaffEntry{{Model: "qwen3-flash", NetTokens: 26000, Price: "¥0.9/M"}},
	}

	first, err := SystemPrompt(req)
	if err != nil {
		t.Fatalf("SystemPrompt: %v", err)
	}
	second, err := SystemPrompt(req)
	if err != nil {
		t.Fatalf("SystemPrompt: %v", err)
	}
	if first != second {
		t.Fatal("two renders of the same request differ; the cache prefix would move every turn")
	}
	if strings.Contains(first, "20") && strings.Contains(first, "T") && strings.Contains(first, "Z") {
		t.Logf("prompt mentions a date-like sequence; check that it is not a clock:\n%s", first)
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

// 文风：短、实、新，反对长、空、假。禁用词是这条规则唯一可测的部分——
// 它们让要求变成背景噪音，强模型读成可选项，弱模型读成装饰。
func TestRoleBlocksKeepTheWritingStyle(t *testing.T) {
	banned := []string{"务必", "非常重要", "请确保", "尽可能", "一般来说"}

	for _, role := range []string{prompts.RoleLeader, prompts.RoleStaff} {
		source, err := prompts.DefaultRoleSource(role)
		if err != nil {
			t.Fatalf("DefaultRoleSource(%s): %v", role, err)
		}
		for _, word := range banned {
			if strings.Contains(source, word) {
				t.Errorf("the %s block carries %q", role, word)
			}
		}
	}
}

// 成员的信封逐字段单行：多行字段会把"五个字段"变成一堆散文。
func TestStaffBlockStatesTheOneLineRule(t *testing.T) {
	source, err := prompts.DefaultRoleSource(prompts.RoleStaff)
	if err != nil {
		t.Fatalf("DefaultRoleSource: %v", err)
	}
	for _, want := range []string{"status", "did", "files", "checks", "blocked", "400"} {
		if !strings.Contains(source, want) {
			t.Errorf("the staff block is missing %q", want)
		}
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
