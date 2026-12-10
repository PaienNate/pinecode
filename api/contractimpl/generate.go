package contractimpl

import (
	"context"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/llm"
	"auth/internal/piagent"
	"auth/internal/piagentcoddy"
)

// Side questions share the main turn's model and replay rules but never enter
// its inbox or append messages. Only the provider's token usage is durable.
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
	visible := make([]piagent.Message, 0, len(history))
	for _, m := range history {
		if msg, ok := m.(piagent.Message); ok {
			visible = append(visible, msg)
		}
	}
	messages, err := piagentcoddy.ToLLMMessages(visible)
	if err != nil {
		return nil, err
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
