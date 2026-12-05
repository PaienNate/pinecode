package contractimpl

import (
	"auth/internal/agent"
	"strings"
	"testing"
)

func TestRuntimePromptsUsePineCode(t *testing.T) {
	for _, p := range []string{systemPromptFor(nil, ""), agent.SummaryRequest(nil, "")[0].Content, agent.SummaryRequest(nil, "旧摘要")[0].Content} {
		if !strings.Contains(p, "PineCode") {
			t.Errorf("missing PineCode identity: %.60s", p)
		}
	}
}
