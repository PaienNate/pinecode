package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"
	"github.com/PaienNate/pineagent/redact"

	"auth/internal/host/search"
	"auth/internal/workspace/tooling"
	"auth/model"
	"auth/service/session"
)

func (d Deps) sessionSearchFunc(db *gorm.DB, currentSessionID, projectID string) func(context.Context, tooling.SessionSearchRequest) ([]tooling.SessionSearchHit, error) {
	return func(ctx context.Context, req tooling.SessionSearchRequest) ([]tooling.SessionSearchHit, error) {
		query := strings.TrimSpace(req.Query)
		if query == "" {
			return nil, errors.New("query is required")
		}
		targetProject := ""
		if req.Scope != "all" {
			targetProject = projectID
		}
		limit := req.Limit
		if limit <= 0 {
			limit = 8
		}

		redactor := redact.Default()

		// Primary path: fast FTS5 global search index when enabled & ready.
		if d.Search != nil {
			res, err := d.Search.Search(ctx, search.QueryRequest{
				Query:     query,
				Role:      req.Role,
				ProjectID: targetProject,
				GroupBy:   "message",
				Sort:      "relevance",
				Limit:     limit + 4, // buffer for filtering out current session
			})
			if err == nil && res.Enabled && (res.State == search.StateReady || res.State == search.StateIndexing) {
				hits := make([]tooling.SessionSearchHit, 0, min(limit, len(res.Messages)))
				for _, m := range res.Messages {
					if !req.IncludeCurrent && m.SessionID == currentSessionID {
						continue
					}
					hits = append(hits, tooling.SessionSearchHit{
						SessionID:    m.SessionID,
						SessionTitle: redactor.RedactString(m.SessionTitle),
						EntryID:      m.MessageID,
						Role:         m.Role,
						CreatedAt:    m.Created,
						Snippet:      redactor.RedactString(flattenHighlightSegments(m.Snippet)),
						ProjectName:  m.ProjectName,
					})
					if len(hits) >= limit {
						break
					}
				}
				return hits, nil
			}
		}

		// Fallback path: direct bounded SQLite query when FTS5 index is disabled or unavailable.
		return fallbackSQLiteSessionSearch(ctx, db, currentSessionID, targetProject, req, redactor)
	}
}

func flattenHighlightSegments(segs []search.HighlightSegment) string {
	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.Text)
	}
	return strings.TrimSpace(b.String())
}

func fallbackSQLiteSessionSearch(
	ctx context.Context,
	db *gorm.DB,
	currentSessionID, projectID string,
	req tooling.SessionSearchRequest,
	redactor *redact.Redactor,
) ([]tooling.SessionSearchHit, error) {
	if db == nil {
		return nil, nil
	}
	q := db.WithContext(ctx).Model(&model.SessionModel{}).Order("updated_at DESC").Limit(50)
	if projectID != "" {
		q = q.Where("project_id = ?", projectID)
	}
	if !req.IncludeCurrent && currentSessionID != "" {
		q = q.Where("id <> ?", currentSessionID)
	}
	var sessions []model.SessionModel
	if err := q.Find(&sessions).Error; err != nil {
		return nil, err
	}
	if len(sessions) == 0 {
		return nil, nil
	}
	titleByID := make(map[string]string, len(sessions))
	ids := make([]string, 0, len(sessions))
	for _, s := range sessions {
		titleByID[s.ID] = s.Title
		ids = append(ids, s.ID)
	}

	like := "%" + strings.ToLower(strings.TrimSpace(req.Query)) + "%"
	var rows []model.SessionEntryModel
	if err := db.WithContext(ctx).
		Where("session_id IN ? AND type = ? AND LOWER(data) LIKE ?", ids, "message", like).
		Order("created DESC").
		Limit(req.Limit * 3).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	needle := strings.ToLower(strings.TrimSpace(req.Query))
	hits := make([]tooling.SessionSearchHit, 0, req.Limit)
	for _, row := range rows {
		msg, err := piagent.DecodeAgentMessage(json.RawMessage(row.Data))
		if err != nil {
			continue
		}
		role := msg.Role()
		if req.Role == "user" && role != "user" {
			continue
		}
		if req.Role == "assistant" && role != "assistant" {
			continue
		}
		text := renderSessionMessageText(msg)
		if text == "" {
			continue
		}
		idx := strings.Index(strings.ToLower(text), needle)
		if idx < 0 {
			continue
		}
		start := max(0, idx-80)
		end := min(len(text), idx+len(needle)+140)
		snippet := strings.TrimSpace(text[start:end])
		if start > 0 {
			snippet = "..." + snippet
		}
		if end < len(text) {
			snippet += "..."
		}
		hits = append(hits, tooling.SessionSearchHit{
			SessionID:    row.SessionID,
			SessionTitle: redactor.RedactString(titleByID[row.SessionID]),
			EntryID:      row.ID,
			Role:         role,
			CreatedAt:    row.Created,
			Snippet:      redactor.RedactString(snippet),
		})
		if len(hits) >= req.Limit {
			break
		}
	}
	return hits, nil
}

func (d Deps) sessionReadFunc(db *gorm.DB) func(context.Context, tooling.SessionReadRequest) (tooling.SessionReadResult, error) {
	return func(ctx context.Context, req tooling.SessionReadRequest) (tooling.SessionReadResult, error) {
		if db == nil {
			return tooling.SessionReadResult{}, errors.New("database unavailable")
		}
		ctxDB := db.WithContext(ctx)
		var sess model.SessionModel
		if err := ctxDB.Where("id = ?", req.SessionID).First(&sess).Error; err != nil {
			return tooling.SessionReadResult{}, fmt.Errorf("session %q not found", req.SessionID)
		}

		rows, err := session.ListEntries(ctxDB, req.SessionID, "desc", 500)
		if err != nil {
			return tooling.SessionReadResult{}, err
		}
		slices.Reverse(rows)

		redactor := redact.Default()
		all := make([]tooling.SessionReadEntry, 0, len(rows))
		anchor := -1
		for _, row := range rows {
			if row.Type != "message" {
				continue
			}
			msg, decErr := piagent.DecodeAgentMessage(json.RawMessage(row.Data))
			if decErr != nil {
				continue
			}
			text := strings.TrimSpace(renderSessionMessageText(msg))
			if text == "" {
				continue
			}
			if len(text) > 4000 {
				text = text[:4000] + "\n...[truncated]"
			}
			if req.AroundEntryID != "" && row.ID == req.AroundEntryID {
				anchor = len(all)
			}
			all = append(all, tooling.SessionReadEntry{
				EntryID:   row.ID,
				Role:      msg.Role(),
				CreatedAt: row.Created,
				Text:      redactor.RedactString(text),
			})
		}

		total := len(all)
		if total == 0 {
			return tooling.SessionReadResult{
				SessionID:    sess.ID,
				SessionTitle: redactor.RedactString(sess.Title),
				TotalEntries: 0,
			}, nil
		}

		var start, end int
		if anchor >= 0 {
			start = max(0, anchor-req.Before)
			end = min(total, anchor+req.After+1)
		} else {
			window := max(1, req.Before+req.After+1)
			start = max(0, total-window)
			end = total
		}
		return tooling.SessionReadResult{
			SessionID:    sess.ID,
			SessionTitle: redactor.RedactString(sess.Title),
			TotalEntries: total,
			Entries:      all[start:end],
		}, nil
	}
}

func renderSessionMessageText(msg piagent.AgentMessage) string {
	switch m := msg.(type) {
	case piagent.UserMessage:
		switch c := m.Content.(type) {
		case piagent.UserText:
			return string(c)
		case piagent.UserBlocks:
			var b strings.Builder
			for _, blk := range c {
				if tc, ok := blk.(piagent.TextContent); ok {
					b.WriteString(tc.Text)
				}
			}
			return b.String()
		}
	case piagent.AssistantMessage:
		var b strings.Builder
		for _, blk := range m.Content {
			switch p := blk.(type) {
			case piagent.TextContent:
				b.WriteString(p.Text)
			case piagent.ToolCall:
				fmt.Fprintf(&b, "\n[called %s]", p.Name)
			}
		}
		return b.String()
	case piagent.ToolResultMessage:
		var b strings.Builder
		for _, blk := range m.Content {
			if tc, ok := blk.(piagent.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		txt := strings.TrimSpace(b.String())
		if len(txt) > 800 {
			txt = txt[:800] + "..."
		}
		if txt == "" {
			return ""
		}
		return fmt.Sprintf("[%s result] %s", m.ToolName, txt)
	}
	return ""
}
