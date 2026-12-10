package contractimpl

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/llm"
	"auth/internal/piagent"
	"auth/internal/piagentcoddy"
	"auth/model"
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
	p, _, _, err := d.summarizerFor(db, *row)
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
		return nil, errors.New("no text returned for side question")
	}
	usage := contract.TokenUsageInfo{Input: float64(response.InputTokens), Output: float64(response.OutputTokens), Reasoning: float64(response.ReasoningTokens), Cache: contract.TokenUsageInfoCache{Read: float64(response.CachedInputTokens)}}
	result := db.Model(&model.SessionModel{}).Where("id = ?", id).Updates(map[string]any{"tokens_input": gorm.Expr("tokens_input + ?", response.InputTokens), "tokens_output": gorm.Expr("tokens_output + ?", response.OutputTokens), "tokens_reasoning": gorm.Expr("tokens_reasoning + ?", response.ReasoningTokens), "tokens_cache_read": gorm.Expr("tokens_cache_read + ?", response.CachedInputTokens)})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, sessionNotFound(id)
	}
	out := &contract.SessionGenerateResponse2{}
	out.Body.Data = contract.SessionGenerateResponseData{Text: response.Content, Tokens: usage}
	return out, nil
}
