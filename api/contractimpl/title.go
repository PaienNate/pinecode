package contractimpl

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/prompts"
	"auth/internal/llm"
	"auth/internal/llm/statistics"
	"auth/model"
	"auth/service/provider"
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
		// promptMessage puts the composer's text first; later blocks are skills or attachments.
		if len(c) > 0 {
			if first, ok := c[0].(piagent.TextContent); ok {
				return strings.TrimSpace(first.Text)
			}
		}
	}
	return ""
}

// Claim once before starting inference. A retry, fork or later turn must not
// spend a second title request, even if the first provider call failed.
func startSessionTitle(db *gorm.DB, row model.SessionModel, text string, stats ...*statistics.Store) <-chan struct{} {
	if row.ParentID != "" || row.Title != "" || row.TitleAttempted || text == "" {
		return nil
	}
	var statsStore *statistics.Store
	if len(stats) > 0 {
		statsStore = stats[0]
	}
	claim := db.Model(&model.SessionModel{}).Where("id = ? AND title = '' AND title_attempted = ?", row.ID, false).UpdateColumn("title_attempted", true)
	if claim.Error != nil {
		log.Printf("session %s title claim: %v", row.ID, claim.Error)
		return nil
	}
	if claim.RowsAffected == 0 {
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := generateSessionTitle(context.Background(), db, row, text, statsStore); err != nil {
			log.Printf("session %s title: %v", row.ID, err)
		}
	}()
	return done
}

func generateSessionTitle(parent context.Context, db *gorm.DB, row model.SessionModel, text string, stats ...*statistics.Store) error {
	var statsStore *statistics.Store
	if len(stats) > 0 {
		statsStore = stats[0]
	}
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
	// ACP agents only answer inside a session and cannot serve one-shot title
	// calls. Prefer any enabled non-ACP provider when no dedicated title model
	// was configured; otherwise derive a concise title from the first prompt.
	if selected.Type == "acp" {
		if fallbackRow, fallbackID, ok := pickNonACPProviderModel(rows); ok {
			selected, id, variant = fallbackRow, fallbackID, ""
		} else {
			return saveFallbackSessionTitle(ctx, db, row, text)
		}
	}
	settings, _ := cfg.ModelSettingsFor(modelReference(selected, id))
	if variant != "" && variant != "inherit" {
		settings.ReasoningDefault = variant
	}
	p, err := llm.NewProvider(withSessionIdentity(providerInputFromRow(selected, id, settings), &row))
	if err != nil {
		return err
	}
	runes := []rune(text)
	if len(runes) > 2000 {
		runes = runes[:2000]
	}
	templates, err := readTemplates(db)
	if err != nil {
		return err
	}
	started := time.Now()
	response, err := p.Complete(ctx, []llm.Message{{Role: llm.RoleSystem, Content: prompts.Source("title", templates.Overrides)}, {Role: llm.RoleUser, Content: string(runes)}}, nil)
	recordBackgroundCompleteUsage(ctx, statsStore, statistics.Event{
		Session:  row.ID,
		Project:  row.ProjectID,
		Provider: selected.Name,
		Model:    id,
		Source:   "title",
		Requests: 1,
	}, variant, started, response, err)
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
	finalTitle := string(title)
	q := db.WithContext(ctx).Model(&model.SessionModel{}).Where("id = ? AND title = ?", row.ID, row.Title).Updates(map[string]any{"title": finalTitle, "time_updated": time.Now().UnixMilli()})
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected > 0 {
		notifyGlobalSearchTitleChanged(row.ID)
		contract.PublishTypedEvent("session.renamed", map[string]any{"sessionID": row.ID, "title": finalTitle})
	}
	return nil
}

func pickNonACPProviderModel(rows []model.ProviderModel) (model.ProviderModel, string, bool) {
	nonACP := make([]model.ProviderModel, 0, len(rows))
	for _, r := range rows {
		if r.Enabled && r.Type != "acp" {
			nonACP = append(nonACP, r)
		}
	}
	if len(nonACP) == 0 {
		return model.ProviderModel{}, "", false
	}
	r, id, err := pickProviderModel(nonACP, "")
	if err != nil {
		return model.ProviderModel{}, "", false
	}
	return r, id, true
}

func fallbackTitleFromText(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	title := []rune(strings.TrimSpace(line))
	if len(title) > 48 {
		title = append(title[:48], '…')
	}
	return string(title)
}

func saveFallbackSessionTitle(ctx context.Context, db *gorm.DB, row model.SessionModel, text string) error {
	title := fallbackTitleFromText(text)
	if title == "" {
		return nil
	}
	q := db.WithContext(ctx).Model(&model.SessionModel{}).Where("id = ? AND title = ?", row.ID, row.Title).Updates(map[string]any{"title": title, "time_updated": time.Now().UnixMilli()})
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected > 0 {
		notifyGlobalSearchTitleChanged(row.ID)
		contract.PublishTypedEvent("session.renamed", map[string]any{"sessionID": row.ID, "title": title})
	}
	return nil
}

func regenerateSessionTitle(ctx context.Context, db *gorm.DB, row model.SessionModel, stats ...*statistics.Store) error {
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
				return generateSessionTitle(ctx, db, row, text, stats...)
			}
		}
		if len(rows) < 32 {
			return humaBadRequest("会话没有可用于生成标题的用户文本")
		}
	}
}
