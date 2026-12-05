package contractimpl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"auth/api/contract"
	"auth/internal/llm"
	"auth/internal/piagent"
	"auth/model"
	"auth/service/provider"
	"gorm.io/gorm"
)

func titleText(message piagent.AgentMessage) string {
	u, ok := message.(piagent.UserMessage)
	if !ok {
		return ""
	}
	switch c := u.Content.(type) {
	case piagent.UserText:
		return strings.TrimSpace(string(c))
	case piagent.UserBlocks:
		var parts []string
		for _, b := range c {
			if t, ok := b.(piagent.TextContent); ok {
				parts = append(parts, t.Text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}

func generateSessionTitle(parent context.Context, db *gorm.DB, row model.SessionModel, text string) error {
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	cfg := agentConfig()
	rows, err := provider.List(db)
	if err != nil {
		return err
	}
	selected, id, err := pickProviderModel(rows, row.Model)
	variant := sessionModelVariant(row.Model)
	if configured := strings.TrimSpace(cfg.Agents["title"].Model); configured != "" {
		var ref string
		ref, variant, _ = strings.Cut(configured, "#")
		selected, id, err = resolveTeamModel(rows, ref)
	}
	if err != nil {
		return err
	}
	if !selected.Enabled {
		return errors.New("标题模型的供应商未启用")
	}
	settings, _ := cfg.ModelSettingsFor(modelReference(selected, id))
	if variant == "off" {
		settings.ReasoningDefault = ""
	} else if variant != "" {
		settings.ReasoningDefault = variant
	}
	p, err := llm.NewProvider(providerInputFromRow(selected, id, settings))
	if err != nil {
		return err
	}
	runes := []rune(text)
	if len(runes) > 2000 {
		runes = runes[:2000]
	}
	response, err := p.Complete(ctx, []llm.Message{{Role: llm.RoleSystem, Content: "根据用户的请求生成简短的会话标题。只返回一行标题，不添加引号或解释。"}, {Role: llm.RoleUser, Content: string(runes)}}, nil)
	if err != nil {
		return fmt.Errorf("生成标题: %w", err)
	}
	if response == nil || strings.TrimSpace(response.Content) == "" {
		return errors.New("标题模型未返回文本")
	}
	line, _, _ := strings.Cut(strings.TrimSpace(response.Content), "\n")
	title := []rune(strings.TrimSpace(strings.Trim(line, "\"“”")))
	if len(title) > 80 {
		title = title[:80]
	}
	if len(title) == 0 {
		return errors.New("标题为空")
	}
	q := db.WithContext(ctx).Model(&model.SessionModel{}).Where("id = ? AND title = ?", row.ID, row.Title).Updates(map[string]any{"title": string(title), "time_updated": time.Now().UnixMilli()})
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected > 0 {
		contract.PublishTypedEvent("session.renamed", map[string]any{"sessionID": row.ID, "title": string(title)})
	}
	return nil
}

func regenerateSessionTitle(ctx context.Context, db *gorm.DB, row model.SessionModel) error {
	if row.ParentID != "" {
		return humaBadRequest("子会话不支持重新生成标题")
	}
	var rows []model.SessionEntryModel
	// Read in bounded pages; the first usable user text can follow system or tool entries.
	for seq := int64(0); ; {
		if err := db.Where("session_id = ? AND type = ? AND seq > ?", row.ID, "message", seq).Order("seq ASC").Limit(32).Find(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			seq = r.Seq
			m, err := piagent.DecodeAgentMessage([]byte(r.Data))
			if err != nil {
				return err
			}
			if text := titleText(m); text != "" {
				return generateSessionTitle(ctx, db, row, text)
			}
		}
		if len(rows) < 32 {
			return humaBadRequest("会话没有可用于生成标题的用户文本")
		}
	}
}
