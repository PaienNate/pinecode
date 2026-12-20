package contractimpl

import (
	"context"
	"runtime"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/piagentcoddy"
	"auth/internal/core/prompts"
	"auth/internal/llm"
	"auth/model"
)

// Side questions share the main turn's model, system prompt (for prompt-cache
// reuse), and replay rules, but never enter its inbox or append messages.
// Optional ephemeral History enables multi-turn /btw follow-up questions.
func (d Deps) sessionGenerate(ctx context.Context, req *contract.SessionGenerateRequest) (*contract.SessionGenerateResponse2, error) {
	question := strings.TrimSpace(req.Body.Prompt)
	if question == "" {
		return nil, humaBadRequest("a prompt is required")
	}
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	id := string(req.SessionID)
	row, err := d.sessionAt(db, id)
	if err != nil {
		return nil, err
	}
	p, _, modelID, err := d.summarizerFor(db, *row)
	if err != nil {
		return nil, err
	}
	history, err := replayMessages(db, id)
	if err != nil {
		return nil, err
	}
	visible := make([]piagent.Message, 0, len(history)+1)
	if sysPrompt := buildSideQuestionSystemPrompt(ctx, db, *row); sysPrompt != "" {
		visible = append(visible, piagent.SystemMessage{Content: sysPrompt})
	}
	for _, m := range history {
		if msg, ok := m.(piagent.Message); ok {
			visible = append(visible, msg)
		}
	}
	messages, err := piagentcoddy.ToLLMMessages(visible)
	if err != nil {
		return nil, err
	}
	for _, turn := range req.Body.History {
		body := strings.TrimSpace(turn.Content)
		if body == "" {
			continue
		}
		switch turn.Role {
		case "user":
			messages = append(messages, llm.Message{Role: llm.RoleUser, Content: body})
		case "assistant":
			messages = append(messages, llm.Message{Role: llm.RoleAssistant, Content: body})
		}
	}
	messages = append(messages, llm.Message{Role: llm.RoleUser, Content: question})
	response, err := p.Complete(ctx, messages, nil)
	if err != nil {
		return nil, err
	}
	if response == nil || strings.TrimSpace(response.Content) == "" {
		return nil, huma.Error502BadGateway("no text returned for side question")
	}
	piUsage := piagent.Usage{
		Input:     response.InputTokens,
		Output:    response.OutputTokens,
		CacheRead: response.CachedInputTokens,
	}
	if response.ReasoningTokens > 0 {
		r := response.ReasoningTokens
		piUsage.Reasoning = &r
	}
	input, output, reasoning, cacheRead, cacheWrite := disjointUsage(piUsage)
	usage := contract.TokenUsageInfo{
		Input:     float64(input),
		Output:    float64(output),
		Reasoning: float64(reasoning),
		Cache:     contract.TokenUsageInfoCache{Read: float64(cacheRead), Write: float64(cacheWrite)},
	}
	recordSessionUsage(db, id, modelID, piUsage)
	out := &contract.SessionGenerateResponse2{}
	out.Body.Data = contract.SessionGenerateResponseData{Text: response.Content, Tokens: usage}
	return out, nil
}

// buildSideQuestionSystemPrompt renders the same base system prompt prefix as
// the main turn so /btw requests reuse the provider's prompt cache instead of
// paying a cold prefill on the full session history.
func buildSideQuestionSystemPrompt(ctx context.Context, db *gorm.DB, row model.SessionModel) string {
	templates, err := readTemplates(db)
	if err != nil {
		return ""
	}
	shellName, shellGuidance := resolvedShellPrompt(agentConfig().Shell.Command)
	templateData := prompts.TemplateData{
		CWD:           row.Directory,
		OS:            prompts.OSName(runtime.GOOS),
		Shell:         prompts.ShellName(shellName),
		ShellGuidance: shellGuidance,
		Language:      prompts.LanguageLabel(preferredLanguage(ctx)),
	}
	base, err := prompts.RenderSource("agent", prompts.Source("agent", templates.Overrides), templateData)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(base)
}
