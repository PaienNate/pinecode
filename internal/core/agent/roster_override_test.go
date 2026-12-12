package agent

import (
	"strings"
	"testing"

	"auth/internal/core/prompts"
)

func TestLeaderOverrideRetainsEffectiveRoster(t *testing.T) {
	prompt, err := SystemPrompt(SystemPromptRequest{Role: RoleLeader, Templates: prompts.Templates{Overrides: map[string]string{RoleLeader: "先审查验收条件。"}}, Staff: []StaffEntry{{Model: "test/member", NetTokens: 20000}}})
	if err != nil || strings.Count(prompt, "test/member") != 1 {
		t.Fatalf("override lost the roster: %q, %v", prompt, err)
	}
}
