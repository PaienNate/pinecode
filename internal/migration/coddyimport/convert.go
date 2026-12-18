package coddyimport

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"
)

const defaultImportCWD = "/tmp/coddy-imported"

var safeToolIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// DeterministicSessionID maps a coddy-agent session ID to a stable PineCode
// session ID so re-running an import detects duplicates reliably.
func DeterministicSessionID(sourceID string) string {
	sum := sha256.Sum256([]byte("coddy-session:" + strings.TrimSpace(sourceID)))
	return "ses_coddy_" + hex.EncodeToString(sum[:8])
}

func deterministicEntryID(sessionID string, seq int64) string {
	short := strings.TrimPrefix(sessionID, "ses_")
	if len(short) > 14 {
		short = short[:14]
	}
	return fmt.Sprintf("msg_%s_%06d", short, seq)
}

func parseTimeMillis(raw string, fallback int64) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000Z07:00",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UnixMilli()
		}
	}
	return fallback
}

// providerIndex resolves coddy-agent "provider/model" strings against PineCode's
// configured provider rows.
type providerIndex struct {
	byID          map[string]model.ProviderModel
	byName        map[string]model.ProviderModel
	byDisplayName map[string]model.ProviderModel
}

func newProviderIndex(rows []model.ProviderModel) *providerIndex {
	idx := &providerIndex{
		byID:          make(map[string]model.ProviderModel, len(rows)),
		byName:        make(map[string]model.ProviderModel, len(rows)),
		byDisplayName: make(map[string]model.ProviderModel, len(rows)),
	}
	for _, row := range rows {
		if row.ID != "" {
			idx.byID[strings.ToLower(row.ID)] = row
		}
		if row.Name != "" {
			idx.byName[strings.ToLower(row.Name)] = row
		}
		if row.DisplayName != "" {
			idx.byDisplayName[strings.ToLower(row.DisplayName)] = row
		}
	}
	return idx
}

// resolveModel maps a coddy model selector (optionally overridden by modelMap)
// to a PineCode (providerID, modelID) pair. ok is true when a live provider matched.
func (idx *providerIndex) resolveModel(raw string, modelMap map[string]string) (providerID, modelID string, matched bool) {
	ref := strings.TrimSpace(raw)
	if ref == "" {
		return "", "", false
	}
	if modelMap != nil {
		if mapped, ok := modelMap[ref]; ok && strings.TrimSpace(mapped) != "" {
			ref = strings.TrimSpace(mapped)
		}
	}
	parts := strings.SplitN(ref, "/", 2)
	if len(parts) != 2 {
		return "", ref, false
	}
	provKey := strings.ToLower(strings.TrimSpace(parts[0]))
	modelID = strings.TrimSpace(parts[1])
	if idx != nil {
		if row, ok := idx.byID[provKey]; ok {
			return row.ID, modelID, true
		}
		if row, ok := idx.byName[provKey]; ok {
			return row.ID, modelID, true
		}
		if row, ok := idx.byDisplayName[provKey]; ok {
			return row.ID, modelID, true
		}
	}
	return strings.TrimSpace(parts[0]), modelID, false
}

type convertedBundle struct {
	Session    model.SessionModel
	Entries    []model.SessionEntryModel
	MediaSaved int
}

func convertBundle(
	b discoveredBundle,
	projectID string,
	directory string,
	providers *providerIndex,
	opts ImportOptions,
) (*convertedBundle, error) {
	rawMsgs, err := readMessagesFile(b.Dir)
	if err != nil {
		return nil, err
	}

	sessionID := DeterministicSessionID(b.SourceID)
	parentSessionID := ""
	if b.ParentSourceID != "" {
		parentSessionID = DeterministicSessionID(b.ParentSourceID)
	}

	now := model.CurrentTimeMillis()
	created := parseTimeMillis(b.Meta.CreatedAt, 0)
	updated := parseTimeMillis(b.Meta.UpdatedAt, 0)
	if created == 0 && len(rawMsgs) > 0 {
		created = parseTimeMillis(rawMsgs[0].CreatedAt, 0)
	}
	if updated == 0 && len(rawMsgs) > 0 {
		updated = parseTimeMillis(rawMsgs[len(rawMsgs)-1].CreatedAt, 0)
	}
	if created == 0 {
		created = updated
	}
	if created == 0 {
		created = now
	}
	if updated == 0 {
		updated = created
	}
	archived := int64(0)
	if b.Meta.Archived {
		archived = parseTimeMillis(b.Meta.ArchivedAt, updated)
	}
	viewed := parseTimeMillis(b.Meta.LastUsedAt, updated)

	title := strings.TrimSpace(b.Meta.TitlePinned)
	if title == "" {
		title = strings.TrimSpace(b.Meta.Title)
	}
	if title == "" && b.Meta.SubagentName != "" {
		title = b.Meta.SubagentName
	}

	// Build session.model JSON if the selected model matches a configured provider.
	modelJSON := ""
	if sel := strings.TrimSpace(b.Meta.SelectedModelID); sel != "" {
		if provID, modID, ok := providers.resolveModel(sel, opts.ModelMap); ok && provID != "" && modID != "" {
			ref := contract.ModelRef{
				ID:         provID + "/" + modID,
				ProviderID: contract.ProviderID(provID),
			}
			if r := strings.TrimSpace(b.Meta.SelectedReasoning); r != "" {
				ref.Variant = &r
			}
			if enc, mErr := json.Marshal(ref); mErr == nil {
				modelJSON = string(enc)
			}
		}
	}

	// Read optional todos/active.md (read-only) to preserve in metadata.
	activeTodo := ""
	if todoBytes, readErr := os.ReadFile(filepath.Join(b.Dir, "todos", "active.md")); readErr == nil {
		activeTodo = strings.TrimSpace(string(todoBytes))
	}

	importMeta := map[string]any{
		"source":          "coddy-agent",
		"sourceId":        b.SourceID,
		"sourceUpdatedAt": b.Meta.UpdatedAt,
		"importedAt":      now,
	}
	if b.Meta.SelectedModelID != "" {
		importMeta["originalModel"] = b.Meta.SelectedModelID
	}
	if len(b.Meta.Tags) > 0 {
		importMeta["tags"] = b.Meta.Tags
	}
	if b.Meta.Pinned {
		importMeta["pinned"] = true
	}
	if b.Meta.SubagentName != "" {
		importMeta["subagentName"] = b.Meta.SubagentName
	}
	if activeTodo != "" {
		importMeta["activeTodo"] = activeTodo
	}
	metaJSONBytes, _ := json.Marshal(map[string]any{"coddyImport": importMeta})

	// Merge consecutive truncated assistant fragments before entry emission so
	// LLM replay never sees illegal back-to-back assistant continuation rows.
	merged := mergeTruncatedAssistants(rawMsgs)

	builder := &entryBuilder{
		sessionID: sessionID,
		bundleDir: b.Dir,
		providers: providers,
		opts:      opts,
		baseTime:  created,
		lastTime:  created,
	}
	entries := builder.build(merged)

	var leafPtr *string
	if len(entries) > 0 {
		leaf := entries[len(entries)-1].ID
		leafPtr = &leaf
	}

	outcome := ""
	if len(entries) > 0 {
		outcome = "succeeded"
	}

	row := model.SessionModel{
		ID:             sessionID,
		ProjectID:      projectID,
		ParentID:       parentSessionID,
		Directory:      directory,
		TitleAttempted: title != "",
		Title:          title,
		Slug:           strings.ReplaceAll(sessionID, "_", "-"),
		Version:        session.ContractVersion,
		AgentID:        "build",
		Model:          modelJSON,
		Metadata:       string(metaJSONBytes),
		TokensReason:   builder.totalReasoningTokens,
		TimeCreated:    created,
		TimeUpdated:    updated,
		TimeIdle:       updated,
		TimeViewed:     viewed,
		TimeArchived:   archived,
		Outcome:        outcome,
		LeafID:         leafPtr,
	}

	return &convertedBundle{
		Session:    row,
		Entries:    entries,
		MediaSaved: builder.mediaSaved,
	}, nil
}

func mergeTruncatedAssistants(msgs []coddyMessage) []coddyMessage {
	if len(msgs) < 2 {
		return msgs
	}
	out := make([]coddyMessage, 0, len(msgs))
	for i := 0; i < len(msgs); i++ {
		cur := msgs[i]
		if cur.Role == "assistant" && cur.Truncated {
			for i+1 < len(msgs) && msgs[i+1].Role == "assistant" && len(cur.ToolCalls) == 0 {
				next := msgs[i+1]
				cur.Content += next.Content
				if next.Reasoning != "" {
					if cur.Reasoning != "" {
						cur.Reasoning += "\n"
					}
					cur.Reasoning += next.Reasoning
				}
				cur.ReasoningTokens += next.ReasoningTokens
				cur.ReasoningDurationMs += next.ReasoningDurationMs
				cur.ToolCalls = append(cur.ToolCalls, next.ToolCalls...)
				cur.AgentTools = append(cur.AgentTools, next.AgentTools...)
				if next.CreatedAt != "" {
					cur.CreatedAt = next.CreatedAt
				}
				cur.Truncated = next.Truncated
				i++
				if !next.Truncated {
					break
				}
			}
		}
		out = append(out, cur)
	}
	return out
}

type pendingCompaction struct {
	entryIdx int
}

type entryBuilder struct {
	sessionID            string
	bundleDir            string
	providers            *providerIndex
	opts                 ImportOptions
	baseTime             int64
	lastTime             int64
	seq                  int64
	entries              []model.SessionEntryModel
	pendingTools         []pendingToolCall
	toolNameByID         map[string]string
	pendingCompactions   []pendingCompaction
	mediaSaved           int
	totalReasoningTokens int64
	inTurn               bool
}

type pendingToolCall struct {
	id   string
	name string
}

func (b *entryBuilder) nextTime(raw string) int64 {
	ts := parseTimeMillis(raw, 0)
	if ts <= 0 {
		ts = b.lastTime + 1
	}
	if ts < b.lastTime {
		ts = b.lastTime
	}
	b.lastTime = ts
	return ts
}

func (b *entryBuilder) emit(entryType string, created int64, payload any) string {
	b.seq++
	id := deterministicEntryID(b.sessionID, b.seq)
	parentID := ""
	if len(b.entries) > 0 {
		parentID = b.entries[len(b.entries)-1].ID
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		encoded = []byte("{}")
	}
	b.entries = append(b.entries, model.SessionEntryModel{
		ID:        id,
		SessionID: b.sessionID,
		ParentID:  parentID,
		Seq:       b.seq,
		Type:      entryType,
		Created:   created,
		Data:      string(encoded),
	})

	// Back-fill firstKeptEntryID on any preceding compaction entry as soon as
	// the first real post-compaction message lands.
	if entryType == "message" && len(b.pendingCompactions) > 0 {
		for _, pc := range b.pendingCompactions {
			var data map[string]any
			if json.Unmarshal([]byte(b.entries[pc.entryIdx].Data), &data) == nil {
				data["firstKeptEntryID"] = id
				if updated, mErr := json.Marshal(data); mErr == nil {
					b.entries[pc.entryIdx].Data = string(updated)
				}
			}
		}
		b.pendingCompactions = nil
	}

	return id
}

func (b *entryBuilder) flushOrphanedTools(ts int64) {
	if len(b.pendingTools) == 0 {
		return
	}
	for _, tc := range b.pendingTools {
		res := piagent.ToolResultMessage{
			ToolCallID: tc.id,
			ToolName:   tc.name,
			Content:    piagent.ContentList{piagent.TextContent{Text: "[migrated from coddy-agent: tool result unavailable or turn interrupted]"}},
			IsError:    true,
			Timestamp:  ts,
		}
		b.emit("message", ts, res)
	}
	b.pendingTools = nil
}

func (b *entryBuilder) closeTurn(ts int64) {
	b.flushOrphanedTools(ts)
	if !b.inTurn {
		return
	}
	b.emit("idle", ts, map[string]any{
		"outcome": "succeeded",
	})
	b.inTurn = false
}

func (b *entryBuilder) build(msgs []coddyMessage) []model.SessionEntryModel {
	b.toolNameByID = make(map[string]string)

	for i := 0; i < len(msgs); i++ {
		msg := msgs[i]
		ts := b.nextTime(msg.CreatedAt)

		// Compaction summary / block rows map directly to PineCode's "compaction"
		// entry so replayMessages() honours the fold boundary and UI renders the
		// compaction divider cleanly.
		if msg.CompactionSummary || msg.CompactionBlock {
			b.closeTurn(ts)
			summaryParts := []string{strings.TrimSpace(msg.Content)}
			for i+1 < len(msgs) && (msgs[i+1].CompactionSummary || msgs[i+1].CompactionBlock) {
				i++
				if part := strings.TrimSpace(msgs[i].Content); part != "" {
					summaryParts = append(summaryParts, part)
				}
				ts = b.nextTime(msgs[i].CreatedAt)
			}
			summary := strings.TrimSpace(strings.Join(summaryParts, "\n\n---\n\n"))
			if summary != "" {
				b.emit("compaction", ts, map[string]any{
					"summary":          summary,
					"firstKeptEntryID": "",
					"status":           "completed",
					"reason":           "auto",
				})
				b.pendingCompactions = append(b.pendingCompactions, pendingCompaction{entryIdx: len(b.entries) - 1})
			}
			continue
		}

		switch msg.Role {
		case "user":
			if !msg.FollowUp && b.inTurn {
				b.closeTurn(ts)
			} else if msg.FollowUp {
				b.flushOrphanedTools(ts)
			}
			b.emitUser(msg, ts)
			b.inTurn = true

		case "assistant":
			// Ensure any dangling tool calls from an earlier assistant step are
			// closed before a new assistant message appears.
			b.flushOrphanedTools(ts)
			b.emitAssistant(msg, ts)
			b.inTurn = true

		case "tool":
			b.emitToolResult(msg, ts)
		}
	}

	b.closeTurn(b.lastTime + 1)
	return b.entries
}

func (b *entryBuilder) emitUser(msg coddyMessage, ts int64) {
	text := msg.Content
	if msg.PlanDocument != nil {
		planText := strings.TrimSpace(msg.PlanDocument.Body)
		if planText == "" {
			planText = strings.TrimSpace(msg.PlanDocument.Content)
		}
		if planText != "" && !strings.Contains(text, planText) {
			if strings.TrimSpace(text) != "" {
				text += "\n\n" + planText
			} else {
				text = planText
			}
		}
	}

	// Build blocks & UI promptPayload when images exist.
	var blocks []piagent.Content
	var files []contract.PromptFileAttachment
	if len(msg.ImageParts) > 0 {
		if text != "" {
			blocks = append(blocks, piagent.TextContent{Text: text})
		}
		for _, part := range msg.ImageParts {
			raw, mimeType, name, ok := b.readImagePart(part)
			if !ok {
				continue
			}
			encoded := base64.StdEncoding.EncodeToString(raw)
			blocks = append(blocks, piagent.ImageContent{
				Data:     encoded,
				MIMEType: mimeType,
				Name:     name,
			})
			filename := name
			source := map[string]string{"type": "inline"}
			if b.opts.SaveMedia != nil {
				if hash, err := b.opts.SaveMedia(mimeType, raw); err == nil && hash != "" {
					b.mediaSaved++
					source["mediaHash"] = hash
				}
			}
			files = append(files, contract.PromptFileAttachment{
				Data:   contract.PromptBase64(encoded),
				Mime:   mimeType,
				Name:   &filename,
				Source: source,
			})
		}
	}

	payload := map[string]any{
		"role":      "user",
		"timestamp": ts,
	}
	if len(blocks) > 0 {
		payload["content"] = piagent.ContentList(blocks)
	} else {
		payload["content"] = text
	}
	if len(files) > 0 {
		payload["promptPayload"] = contract.SessionInboxUserPayload{
			Text:  text,
			Files: files,
		}
	}
	if msg.GoalTurn != nil {
		kind := msg.GoalTurn.Kind
		if kind == "" {
			kind = "continue"
		}
		payload["goal_turn"] = map[string]any{"kind": kind}
		payload["description"] = "Goal: " + kind
	} else if len(msg.BackgroundWake) > 0 && string(msg.BackgroundWake) != "null" {
		payload["goal_turn"] = map[string]any{"kind": "background_wake"}
		payload["description"] = "Background task wake"
	}

	b.emit("message", ts, payload)
}

func (b *entryBuilder) emitAssistant(msg coddyMessage, ts int64) {
	blocks := make([]any, 0, len(msg.ToolCalls)+2)

	if msg.Reasoning != "" || msg.ReasoningSignature != "" {
		tb := map[string]any{
			"type":     "thinking",
			"thinking": msg.Reasoning,
		}
		if msg.ReasoningSignature != "" {
			tb["thinkingSignature"] = msg.ReasoningSignature
		}
		if msg.ReasoningDurationMs > 0 {
			start := max(int64(1), ts-msg.ReasoningDurationMs)
			tb["time"] = map[string]any{
				"created":   float64(start),
				"completed": float64(ts),
			}
		}
		blocks = append(blocks, tb)
	}

	if msg.Content != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": msg.Content,
		})
	}

	for _, tc := range msg.ToolCalls {
		callID := strings.TrimSpace(tc.ID)
		if callID == "" {
			callID = fmt.Sprintf("call_%d_%d", b.seq, len(blocks))
		}
		args := b.resolveToolArgs(callID, tc.InputJSON)
		blocks = append(blocks, map[string]any{
			"type":      "toolCall",
			"id":        callID,
			"name":      tc.Name,
			"arguments": json.RawMessage(args),
		})
		b.toolNameByID[callID] = tc.Name
		b.pendingTools = append(b.pendingTools, pendingToolCall{id: callID, name: tc.Name})
	}

	// ACP agent_tools are self-contained tool executions reported inside an
	// assistant turn. Persist them under the assistant entry's "agentTools" key
	// (matching native PineCode ACP turns) so UI reloads render the same tool
	// cards without injecting megabytes of synthetic toolCall/toolResult rows
	// into LLM replay.
	var agentTools []map[string]any
	for idx, at := range msg.AgentTools {
		rawID := strings.TrimSpace(at.ID)
		callID := rawID
		if callID == "" {
			callID = fmt.Sprintf("acp_%d_%d", b.seq, idx)
		} else if !strings.HasPrefix(callID, "acp_") {
			callID = "acp_" + callID
		}
		title := strings.TrimSpace(at.Title)
		kind := strings.TrimSpace(at.Kind)
		name := title
		if name == "" {
			name = kind
		}
		if name == "" {
			name = "acp_tool"
		}
		var inputMap map[string]any
		if rawArgs := strings.TrimSpace(at.Input); rawArgs != "" {
			_ = json.Unmarshal(normalizeJSONObject(rawArgs), &inputMap)
		}
		outText := at.Output
		if strings.TrimSpace(outText) == "" && rawID != "" {
			if diskOut := b.readToolResultFile(rawID); diskOut != "" {
				outText = diskOut
			}
		}
		status := strings.ToLower(strings.TrimSpace(at.Status))
		if status == "" {
			status = "completed"
		}
		item := map[string]any{
			"id":        callID,
			"name":      name,
			"status":    status,
			"created":   ts,
			"completed": ts,
		}
		if title != "" {
			item["title"] = title
		}
		if kind != "" {
			item["kind"] = kind
		}
		if len(inputMap) > 0 {
			item["input"] = inputMap
		}
		if outText != "" {
			item["output"] = outText
		}
		agentTools = append(agentTools, item)
	}

	stopReason := piagent.StopStop
	if len(msg.ToolCalls) > 0 {
		stopReason = piagent.StopToolUse
	}
	provID, modID, _ := b.providers.resolveModel(msg.Model, b.opts.ModelMap)
	b.totalReasoningTokens += int64(msg.ReasoningTokens)

	payload := map[string]any{
		"role":       "assistant",
		"content":    blocks,
		"stopReason": string(stopReason),
		"timestamp":  ts,
		"started":    ts,
		"streamed":   ts,
		"agent":      "build",
	}
	if len(agentTools) > 0 {
		payload["agentTools"] = agentTools
	}
	if provID != "" {
		payload["provider"] = provID
	}
	if modID != "" {
		payload["model"] = modID
	}
	if msg.ReasoningTokens > 0 {
		payload["usage"] = map[string]any{
			"input":      0,
			"output":     msg.ReasoningTokens,
			"reasoning":  msg.ReasoningTokens,
			"cacheRead":  0,
			"cacheWrite": 0,
		}
	}

	b.emit("message", ts, payload)
}

func (b *entryBuilder) emitToolResult(msg coddyMessage, ts int64) {
	callID := strings.TrimSpace(msg.ToolCallID)
	meta := b.readToolMeta(callID)

	toolName := b.toolNameByID[callID]
	if toolName == "" && meta != nil {
		toolName = meta.Name
	}
	if toolName == "" {
		toolName = "tool"
	}

	text := msg.Content
	if strings.TrimSpace(text) == "" {
		if diskOut := b.readToolResultFile(callID); diskOut != "" {
			text = diskOut
		}
	}
	if strings.TrimSpace(msg.Rules) != "" {
		if text != "" {
			text += "\n\n" + msg.Rules
		} else {
			text = msg.Rules
		}
	}

	isError := false
	var durationMs *int64
	if meta != nil {
		isError = strings.EqualFold(meta.Status, "failed") || strings.EqualFold(meta.Status, "error")
		start := parseTimeMillis(meta.StartedAt, 0)
		end := parseTimeMillis(meta.FinishedAt, 0)
		if start > 0 && end >= start {
			d := end - start
			durationMs = &d
		}
	}

	// Remove from pendingTools so we know it was paired.
	if len(b.pendingTools) > 0 {
		filtered := b.pendingTools[:0]
		for _, p := range b.pendingTools {
			if p.id != callID {
				filtered = append(filtered, p)
			}
		}
		b.pendingTools = filtered
	}

	res := piagent.ToolResultMessage{
		ToolCallID: callID,
		ToolName:   toolName,
		Content:    piagent.ContentList{piagent.TextContent{Text: text}},
		IsError:    isError,
		Timestamp:  ts,
		DurationMs: durationMs,
	}
	b.emit("message", ts, res)
}

func (b *entryBuilder) toolCallDir(callID string) string {
	id := strings.TrimSpace(callID)
	if id == "" {
		return ""
	}
	dirName := id
	if len(id) > 128 || !safeToolIDPattern.MatchString(id) || id == "." || id == ".." {
		sum := sha256.Sum256([]byte(id))
		dirName = "tc_" + hex.EncodeToString(sum[:16])
	}
	return filepath.Join(b.bundleDir, "tool_calls", dirName)
}

func (b *entryBuilder) readToolMeta(callID string) *coddyToolMeta {
	dir := b.toolCallDir(callID)
	if dir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil
	}
	var m coddyToolMeta
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return &m
}

func (b *entryBuilder) readToolResultFile(callID string) string {
	dir := b.toolCallDir(callID)
	if dir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, "result.md"))
	if err != nil {
		return ""
	}
	return string(raw)
}

func (b *entryBuilder) resolveToolArgs(callID, inline string) []byte {
	raw := strings.TrimSpace(inline)
	if raw == "" {
		if dir := b.toolCallDir(callID); dir != "" {
			if disk, err := os.ReadFile(filepath.Join(dir, "args.json")); err == nil {
				raw = strings.TrimSpace(string(disk))
			}
		}
	}
	return normalizeJSONObject(raw)
}

func normalizeJSONObject(raw string) []byte {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []byte("{}")
	}
	if json.Valid([]byte(trimmed)) && strings.HasPrefix(trimmed, "{") {
		return []byte(trimmed)
	}
	wrapped, _ := json.Marshal(map[string]string{"input": trimmed})
	return wrapped
}

func (b *entryBuilder) readImagePart(part coddyImagePart) (data []byte, mimeType, name string, ok bool) {
	const maxImportImageBytes = 32 << 20
	name = strings.TrimSpace(part.Name)
	mimeType = strings.TrimSpace(part.MIMEType)

	// 1. Confine disk reads strictly inside b.bundleDir so untrusted bundles cannot read arbitrary host files.
	if b.bundleDir != "" {
		if root, err := os.OpenRoot(b.bundleDir); err == nil {
			defer root.Close()
			candidates := make([]string, 0, 2)
			if p := strings.TrimSpace(part.FilePath); p != "" {
				if rel, relErr := filepath.Rel(b.bundleDir, p); relErr == nil && filepath.IsLocal(rel) {
					candidates = append(candidates, rel)
				} else if filepath.IsLocal(p) {
					candidates = append(candidates, p)
				}
				candidates = append(candidates, filepath.Join("assets", filepath.Base(p)))
			} else if name != "" {
				candidates = append(candidates, filepath.Join("assets", filepath.Base(name)))
			}
			for _, relPath := range candidates {
				if !filepath.IsLocal(relPath) {
					continue
				}
				f, openErr := root.Open(relPath)
				if openErr != nil {
					continue
				}
				info, statErr := f.Stat()
				if statErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxImportImageBytes {
					_ = f.Close()
					continue
				}
				raw, readErr := io.ReadAll(io.LimitReader(f, maxImportImageBytes+1))
				_ = f.Close()
				if readErr == nil && len(raw) > 0 && len(raw) <= maxImportImageBytes {
					data = raw
					if name == "" {
						name = filepath.Base(relPath)
					}
					break
				}
			}
		}
	}

	// 2. Fallback to inline data_url.
	if len(data) == 0 && strings.HasPrefix(part.DataURL, "data:") {
		if decoded, detectedMime, err := decodeDataURI(part.DataURL); err == nil && len(decoded) > 0 {
			data = decoded
			if mimeType == "" {
				mimeType = detectedMime
			}
		}
	}
	if len(data) == 0 {
		return nil, "", "", false
	}
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	if name == "" {
		name = "image"
	}
	return data, mimeType, name, true
}

func decodeDataURI(uri string) ([]byte, string, error) {
	comma := strings.IndexByte(uri, ',')
	if comma < 0 {
		return nil, "", errors.New("invalid data URI")
	}
	header := strings.TrimPrefix(uri[:comma], "data:")
	payload := uri[comma+1:]
	mimeType := strings.Split(header, ";")[0]
	if strings.Contains(header, ";base64") {
		decoded, err := base64.StdEncoding.DecodeString(payload)
		return decoded, mimeType, err
	}
	return []byte(payload), mimeType, nil
}

func readMessagesFile(bundleDir string) ([]coddyMessage, error) {
	raw, err := os.ReadFile(filepath.Join(bundleDir, "messages.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read messages.json: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var doc coddyMessagesFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse messages.json: %w", err)
	}
	return doc.Messages, nil
}
