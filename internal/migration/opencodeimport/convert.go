package opencodeimport

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/model"
	"auth/service/project"
	"auth/service/session"
)

const maxImportAttachmentBytes = 32 << 20

func defaultImportCWD() string {
	return filepath.Join(os.TempDir(), "opencode-imported")
}

// DeterministicSessionID maps an OpenCode session ID to a stable PineCode
// session ID so repeat imports reliably detect duplicates without colliding
// with native or coddy-agent sessions.
func DeterministicSessionID(sourceID string) string {
	sum := sha256.Sum256([]byte("opencode-session:" + strings.TrimSpace(sourceID)))
	return "ses_opencode_" + hex.EncodeToString(sum[:8])
}

func deterministicEntryID(sessionID string, seq int64) string {
	short := strings.TrimPrefix(sessionID, "ses_opencode_")
	if short == sessionID {
		short = strings.TrimPrefix(sessionID, "ses_")
	}
	if len(short) > 16 {
		short = short[:16]
	}
	return fmt.Sprintf("msg_oc_%s_%06d", short, seq)
}

func isRootPath(p string) bool {
	cleaned := filepath.Clean(strings.TrimSpace(p))
	return cleaned == "" || cleaned == "." || cleaned == "/" || cleaned == "\\"
}

func dirExists(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	info, err := os.Stat(p) //nolint:gosec // probing local workspace path from opencode.db
	return err == nil && info.IsDir()
}

// resolveSessionDirs returns:
//   - groupDir: canonical project directory used to group in Scan and resolve ProjectID
//   - sessionDir: directory stored on the PineCode session row
func resolveSessionDirs(s ocSession) (groupDir, sessionDir string) {
	rawDir := strings.TrimSpace(s.Directory)
	rawWorktree := strings.TrimSpace(s.ProjectWorktree)

	if rawDir != "" && dirExists(rawDir) {
		sessionDir = filepath.Clean(rawDir)
		if resolved, err := project.ResolveDirectory(sessionDir); err == nil && strings.TrimSpace(resolved.Canonical) != "" {
			groupDir = resolved.Canonical
		} else {
			groupDir = sessionDir
		}
		return groupDir, sessionDir
	}

	// If the session's directory was a deleted worktree, fall back to the
	// project's main worktree recorded in opencode.db so the session still
	// groups under its real repository and can be resumed.
	if !isRootPath(rawWorktree) {
		cleanWT := filepath.Clean(rawWorktree)
		if dirExists(cleanWT) {
			if resolved, err := project.ResolveDirectory(cleanWT); err == nil && strings.TrimSpace(resolved.Canonical) != "" {
				return resolved.Canonical, cleanWT
			}
		}
		return cleanWT, cleanWT
	}

	if rawDir != "" {
		cleanDir := filepath.Clean(rawDir)
		return cleanDir, cleanDir
	}

	fallback := defaultImportCWD()
	return fallback, fallback
}

func normalizeCWDKey(cwd string) string {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return defaultImportCWD()
	}
	return filepath.Clean(trimmed)
}

func parseSessionModelRef(raw string) *ocModelRef {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var ref ocModelRef
	if err := json.Unmarshal([]byte(trimmed), &ref); err == nil {
		if ref.ProviderID != "" || ref.resolvedModelID() != "" {
			return &ref
		}
	}
	// Accept plain "provider/model" strings if present.
	if parts := strings.SplitN(trimmed, "/", 2); len(parts) == 2 {
		return &ocModelRef{ProviderID: strings.TrimSpace(parts[0]), ID: strings.TrimSpace(parts[1])}
	}
	return nil
}

func formatModelSelector(ref *ocModelRef) string {
	if ref == nil {
		return ""
	}
	prov := strings.TrimSpace(ref.ProviderID)
	mod := strings.TrimSpace(ref.resolvedModelID())
	if prov != "" && mod != "" {
		if strings.HasPrefix(mod, prov+"/") {
			return mod
		}
		return prov + "/" + mod
	}
	if mod != "" {
		return mod
	}
	return prov
}

// providerIndex resolves OpenCode "provider/model" references against
// PineCode's configured provider rows.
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

func (idx *providerIndex) resolveModel(ref *ocModelRef, modelMap map[string]string) (providerID, modelID, variant string, matched bool) {
	if ref == nil {
		return "", "", "", false
	}
	variant = strings.TrimSpace(ref.Variant)
	selector := formatModelSelector(ref)
	if selector == "" {
		return "", "", variant, false
	}
	if modelMap != nil {
		if mapped, ok := modelMap[selector]; ok && strings.TrimSpace(mapped) != "" {
			selector = strings.TrimSpace(mapped)
		}
	}
	parts := strings.SplitN(selector, "/", 2)
	if len(parts) != 2 {
		return "", selector, variant, false
	}
	provRaw := strings.TrimSpace(parts[0])
	provKey := strings.ToLower(provRaw)
	modelID = strings.TrimSpace(parts[1])
	if idx != nil {
		if row, ok := idx.byID[provKey]; ok {
			return row.ID, modelID, variant, true
		}
		if row, ok := idx.byName[provKey]; ok {
			return row.ID, modelID, variant, true
		}
		if row, ok := idx.byDisplayName[provKey]; ok {
			return row.ID, modelID, variant, true
		}
	}
	return provRaw, modelID, variant, false
}

type convertedSession struct {
	Session    model.SessionModel
	Entries    []model.SessionEntryModel
	MediaSaved int
}

func convertSession(
	s ocSession,
	msgs []ocMessageRow,
	projectID string,
	directory string,
	providers *providerIndex,
	opts ImportOptions,
) (*convertedSession, error) {
	sessionID := DeterministicSessionID(s.ID)
	parentSessionID := ""
	if strings.TrimSpace(s.ParentID) != "" {
		parentSessionID = DeterministicSessionID(s.ParentID)
	}

	now := model.CurrentTimeMillis()
	created := s.TimeCreated
	updated := s.TimeUpdated
	if created <= 0 && len(msgs) > 0 {
		created = msgs[0].TimeCreated
	}
	if updated <= 0 && len(msgs) > 0 {
		updated = msgs[len(msgs)-1].TimeUpdated
		if updated <= 0 {
			updated = msgs[len(msgs)-1].TimeCreated
		}
	}
	if created <= 0 {
		created = updated
	}
	if created <= 0 {
		created = now
	}
	if updated <= 0 {
		updated = created
	}

	timeIdle := s.TimeIdle
	if timeIdle <= 0 {
		timeIdle = updated
	}
	timeViewed := s.TimeViewed
	if timeViewed <= 0 {
		timeViewed = updated
	}

	title := strings.TrimSpace(s.Title)
	agentID := strings.TrimSpace(s.Agent)
	if agentID == "" {
		agentID = "build"
	}

	// Build session.model JSON when a configured provider matches (or via ModelMap).
	modelJSON := ""
	parsedModel := parseSessionModelRef(s.ModelRaw)
	if parsedModel != nil {
		if provID, modID, variant, ok := providers.resolveModel(parsedModel, opts.ModelMap); ok && provID != "" && modID != "" {
			ref := contract.ModelRef{
				ID:         provID + "/" + modID,
				ProviderID: contract.ProviderID(provID),
			}
			if variant != "" {
				ref.Variant = &variant
			}
			if enc, err := json.Marshal(ref); err == nil {
				modelJSON = string(enc)
			}
		}
	}

	importMeta := map[string]any{
		"source":          "opencode",
		"sourceId":        s.ID,
		"sourceSchema":    int(s.Schema),
		"sourceUpdatedAt": s.TimeUpdated,
		"importedAt":      now,
	}
	if s.Version != "" {
		importMeta["sourceVersion"] = s.Version
	}
	if s.Slug != "" {
		importMeta["originalSlug"] = s.Slug
	}
	if sel := formatModelSelector(parsedModel); sel != "" {
		importMeta["originalModel"] = sel
	}
	if origDir := strings.TrimSpace(s.Directory); origDir != "" && filepath.Clean(origDir) != filepath.Clean(directory) {
		importMeta["originalDirectory"] = origDir
	}
	metaBytes, _ := json.Marshal(map[string]any{"opencodeImport": importMeta})

	builder := &entryBuilder{
		sessionID: sessionID,
		providers: providers,
		opts:      opts,
		baseTime:  created,
		lastTime:  created,
	}
	entries := builder.build(msgs)

	var leafPtr *string
	if len(entries) > 0 {
		leaf := entries[len(entries)-1].ID
		leafPtr = &leaf
	}

	outcome := strings.TrimSpace(s.IdleOutcome)
	if outcome == "" && len(entries) > 0 {
		outcome = "succeeded"
	}

	// Use session-level token/cost aggregates, falling back to summed message totals if zero.
	cost := s.Cost
	tokIn := s.TokensInput
	tokOut := s.TokensOutput
	tokReason := s.TokensReasoning
	tokCacheR := s.TokensCacheRead
	tokCacheW := s.TokensCacheWrite
	if tokIn == 0 && tokOut == 0 && tokReason == 0 && tokCacheR == 0 && tokCacheW == 0 {
		tokIn = builder.sumTokensInput
		tokOut = builder.sumTokensOutput
		tokReason = builder.sumTokensReasoning
		tokCacheR = builder.sumTokensCacheRead
		tokCacheW = builder.sumTokensCacheWrite
	}
	if cost == 0 && builder.sumCost > 0 {
		cost = builder.sumCost
	}

	row := model.SessionModel{
		ID:             sessionID,
		ProjectID:      projectID,
		ParentID:       parentSessionID,
		Directory:      directory,
		Subpath:        strings.TrimSpace(s.Subpath),
		TitleAttempted: title != "",
		Title:          title,
		Slug:           strings.ReplaceAll(sessionID, "_", "-"),
		Version:        session.ContractVersion,
		AgentID:        agentID,
		Model:          modelJSON,
		Metadata:       string(metaBytes),
		Cost:           cost,
		TokensInput:    tokIn,
		TokensOutput:   tokOut,
		TokensReason:   tokReason,
		TokensCacheR:   tokCacheR,
		TokensCacheW:   tokCacheW,
		TimeCreated:    created,
		TimeUpdated:    updated,
		TimeIdle:       timeIdle,
		TimeViewed:     timeViewed,
		TimeArchived:   s.TimeArchived,
		Outcome:        outcome,
		LeafID:         leafPtr,
	}

	return &convertedSession{
		Session:    row,
		Entries:    entries,
		MediaSaved: builder.mediaSaved,
	}, nil
}

type pendingCompaction struct {
	entryIdx int
}

type entryBuilder struct {
	sessionID           string
	providers           *providerIndex
	opts                ImportOptions
	baseTime            int64
	lastTime            int64
	seq                 int64
	entries             []model.SessionEntryModel
	pendingCompactions  []pendingCompaction
	pendingSnapshotFile []string
	mediaSaved          int
	inTurn              bool

	sumCost             float64
	sumTokensInput      int64
	sumTokensOutput     int64
	sumTokensReasoning  int64
	sumTokensCacheRead  int64
	sumTokensCacheWrite int64
}

func (b *entryBuilder) stamp(candidates ...int64) int64 {
	for _, ts := range candidates {
		if ts > 0 {
			if ts > b.lastTime {
				b.lastTime = ts
			}
			return ts
		}
	}
	b.lastTime++
	return b.lastTime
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
	// the first real post-compaction message lands so replayMessages() folds cleanly.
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

func (b *entryBuilder) build(rows []ocMessageRow) []model.SessionEntryModel {
	for _, row := range rows {
		switch row.Type {
		case "user":
			b.emitUser(row)
		case "assistant":
			b.emitAssistant(row)
		case "idle":
			b.emitIdle(row)
		case "compaction":
			b.emitCompaction(row)
		default:
			// system, synthetic, model-switched, agent-switched, location-switched:
			// skipped so they do not pollute transcript bubbles or LLM replay.
		}
	}

	if b.inTurn {
		payload := map[string]any{"outcome": "succeeded"}
		if len(b.pendingSnapshotFile) > 0 {
			payload["files"] = b.pendingSnapshotFile
			b.pendingSnapshotFile = nil
		}
		b.emit("idle", b.lastTime+1, payload)
		b.inTurn = false
	}

	return b.entries
}

func (b *entryBuilder) emitUser(row ocMessageRow) {
	var u ocUserData
	if err := json.Unmarshal([]byte(row.Data), &u); err != nil {
		return
	}
	ts := b.stamp(int64(u.Time.Created), row.TimeCreated, row.TimeUpdated)

	var blocks []piagent.Content
	var files []contract.PromptFileAttachment

	if len(u.Files) > 0 {
		if u.Text != "" {
			blocks = append(blocks, piagent.TextContent{Text: u.Text})
		}
		for _, f := range u.Files {
			raw, mimeType, name, ok := decodeAttachment(f)
			if !ok {
				continue
			}
			encoded := base64.StdEncoding.EncodeToString(raw)
			if strings.HasPrefix(strings.ToLower(mimeType), "image/") {
				blocks = append(blocks, piagent.ImageContent{
					Data:     encoded,
					MIMEType: mimeType,
					Name:     name,
				})
			}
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
		payload["content"] = u.Text
	}
	if len(files) > 0 {
		pp := contract.SessionInboxUserPayload{
			Text:  u.Text,
			Files: files,
		}
		payload["promptPayload"] = pp
	}

	b.emit("message", ts, payload)
	b.inTurn = true
}

func (b *entryBuilder) emitAssistant(row ocMessageRow) {
	var a ocAssistantData
	if err := json.Unmarshal([]byte(row.Data), &a); err != nil {
		return
	}

	started := int64(a.Time.Created)
	if started <= 0 {
		started = row.TimeCreated
	}
	completed := int64(a.Time.Completed)
	if completed <= 0 {
		completed = row.TimeUpdated
	}
	if completed <= 0 {
		completed = started
	}
	if started <= 0 {
		started = b.stamp(completed)
	} else if completed > b.lastTime {
		b.lastTime = completed
	}
	if completed < started {
		completed = started
	}

	streamed := int64(a.Time.Streamed)
	if streamed <= 0 {
		streamed = completed
	}
	firstToken := int64(a.Time.FirstToken)

	type queuedToolResult struct {
		msg piagent.ToolResultMessage
		ts  int64
	}

	blocks := make([]any, 0, len(a.Content))
	var toolResults []queuedToolResult

	for idx, part := range a.Content {
		switch part.Type {
		case "reasoning", "thinking":
			tb := map[string]any{
				"type":     "thinking",
				"thinking": part.Text,
			}
			if part.Time != nil {
				rStart := part.Time.Created
				if rStart <= 0 {
					rStart = part.Time.Start
				}
				rEnd := part.Time.Completed
				if rEnd <= 0 {
					rEnd = part.Time.End
				}
				if rStart > 0 {
					tm := map[string]any{"created": rStart}
					if rEnd > 0 {
						tm["completed"] = rEnd
					}
					tb["time"] = tm
				}
			}
			blocks = append(blocks, tb)

		case "text":
			blocks = append(blocks, map[string]any{
				"type": "text",
				"text": part.Text,
			})

		case "tool":
			callID := strings.TrimSpace(part.ID)
			if callID == "" {
				callID = fmt.Sprintf("oc_call_%d_%d", row.Seq, idx)
			}
			toolName, normInput := normalizeToolCall(part.Name, toolInputFromState(part.State))
			blocks = append(blocks, map[string]any{
				"type":      "toolCall",
				"id":        callID,
				"name":      toolName,
				"arguments": json.RawMessage(normInput),
			})

			trMsg, trTS := buildToolResult(callID, toolName, part, completed)
			toolResults = append(toolResults, queuedToolResult{msg: trMsg, ts: trTS})
		}
	}

	stopReason := mapFinishReason(a.Finish, len(toolResults) > 0, a.Error != nil)
	agentName := strings.TrimSpace(a.Agent)
	if agentName == "" {
		agentName = "build"
	}

	payload := map[string]any{
		"role":       "assistant",
		"content":    blocks,
		"stopReason": string(stopReason),
		"timestamp":  started,
		"started":    started,
		"streamed":   streamed,
		"agent":      agentName,
	}
	if firstToken > 0 {
		payload["firstToken"] = firstToken
	}
	if rawFinish := strings.TrimSpace(a.RawFinish); rawFinish != "" {
		payload["rawStopReason"] = rawFinish
	}
	if a.Model != nil {
		provID, modID, variant, _ := b.providers.resolveModel(a.Model, b.opts.ModelMap)
		if provID != "" {
			payload["provider"] = provID
		}
		if modID != "" {
			payload["model"] = modID
		}
		if variant != "" {
			payload["variant"] = variant
		}
	}
	if a.Cost > 0 {
		payload["cost"] = a.Cost
		b.sumCost += a.Cost
	}
	if a.Tokens != nil {
		// OpenCode v2 stores net non-cached input and net non-reasoning output.
		// PineCode's tokensFromPayload() subtracts cacheRead+cacheWrite from
		// usage.input and reasoning from usage.output, so we add them back here
		// to preserve exact token counts after projection.
		rawInput := a.Tokens.Input + a.Tokens.Cache.Read + a.Tokens.Cache.Write
		rawOutput := a.Tokens.Output + a.Tokens.Reasoning
		payload["usage"] = map[string]any{
			"input":      rawInput,
			"output":     rawOutput,
			"reasoning":  a.Tokens.Reasoning,
			"cacheRead":  a.Tokens.Cache.Read,
			"cacheWrite": a.Tokens.Cache.Write,
		}
		b.sumTokensInput += int64(a.Tokens.Input)
		b.sumTokensOutput += int64(a.Tokens.Output)
		b.sumTokensReasoning += int64(a.Tokens.Reasoning)
		b.sumTokensCacheRead += int64(a.Tokens.Cache.Read)
		b.sumTokensCacheWrite += int64(a.Tokens.Cache.Write)
	}
	if a.Error != nil {
		if errType, errMsg := a.Error.normalized(); errMsg != "" {
			payload["error"] = map[string]any{
				"type":    errType,
				"message": errMsg,
			}
			payload["errorMessage"] = errMsg
		}
	}

	if a.Snapshot != nil && len(a.Snapshot.Files) > 0 {
		b.pendingSnapshotFile = append([]string(nil), a.Snapshot.Files...)
	}

	// Row.Created represents the completion timestamp in PineCode's message projector.
	b.emit("message", completed, payload)
	b.inTurn = true

	for _, tr := range toolResults {
		b.emit("message", tr.ts, tr.msg)
	}
}

func (b *entryBuilder) emitIdle(row ocMessageRow) {
	var idle ocIdleData
	_ = json.Unmarshal([]byte(row.Data), &idle)
	ts := b.stamp(int64(idle.Time.Created), row.TimeCreated, row.TimeUpdated)

	outcome := strings.TrimSpace(idle.Outcome)
	if outcome == "" {
		outcome = "succeeded"
	}
	payload := map[string]any{
		"outcome": outcome,
	}
	if idle.Error != nil {
		if errType, errMsg := idle.Error.normalized(); errMsg != "" {
			payload["error"] = map[string]any{
				"type":    errType,
				"message": errMsg,
			}
		}
	}
	if len(b.pendingSnapshotFile) > 0 {
		payload["files"] = b.pendingSnapshotFile
		b.pendingSnapshotFile = nil
	}
	b.emit("idle", ts, payload)
	b.inTurn = false
}

func (b *entryBuilder) emitCompaction(row ocMessageRow) {
	var c ocCompactionData
	if err := json.Unmarshal([]byte(row.Data), &c); err != nil {
		return
	}
	ts := b.stamp(int64(c.Time.Created), row.TimeCreated, row.TimeUpdated)
	summary := strings.TrimSpace(c.Summary)
	if summary == "" {
		summary = strings.TrimSpace(c.Recent)
	}
	if summary == "" {
		return
	}

	reason := strings.TrimSpace(c.Reason)
	if reason == "" {
		reason = "auto"
	}
	payload := map[string]any{
		"summary":          summary,
		"firstKeptEntryID": "",
		"status":           "completed",
		"reason":           reason,
	}
	if c.Model != nil {
		provID, modID, variant, _ := b.providers.resolveModel(c.Model, b.opts.ModelMap)
		if provID != "" || modID != "" {
			m := map[string]any{"providerID": provID, "id": modID}
			if variant != "" {
				m["variant"] = variant
			}
			payload["model"] = m
		}
	}
	if c.Tokens != nil {
		payload["tokens"] = c.Tokens
	}
	if c.Cost > 0 {
		payload["cost"] = c.Cost
	}

	b.emit("compaction", ts, payload)
	b.pendingCompactions = append(b.pendingCompactions, pendingCompaction{entryIdx: len(b.entries) - 1})
}

func mapFinishReason(finish string, hasTools, hasError bool) piagent.StopReason {
	switch strings.ToLower(strings.TrimSpace(finish)) {
	case "tool-calls", "tool_calls", "tooluse":
		return piagent.StopToolUse
	case "stop", "end_turn":
		return piagent.StopStop
	case "length", "max_tokens":
		return piagent.StopLength
	case "aborted", "cancelled":
		return piagent.StopAborted
	case "error":
		return piagent.StopError
	}
	if hasError {
		return piagent.StopError
	}
	if hasTools {
		return piagent.StopToolUse
	}
	return piagent.StopStop
}

func normalizeToolCall(name string, rawInput []byte) (string, []byte) {
	normName := strings.TrimSpace(name)
	switch strings.ToLower(normName) {
	case "bash":
		normName = "shell"
	case "patch":
		normName = "apply_patch"
	}
	if normName == "" {
		normName = "tool"
	}

	obj := normalizeJSONObject(rawInput)
	// Normalize legacy OpenCode v1 filePath -> path on filesystem tools.
	switch strings.ToLower(normName) {
	case "read", "write", "edit":
		var fields map[string]json.RawMessage
		if json.Unmarshal(obj, &fields) == nil {
			if fp, hasFP := fields["filePath"]; hasFP {
				if _, hasPath := fields["path"]; !hasPath {
					fields["path"] = fp
				}
				delete(fields, "filePath")
				if reencoded, err := json.Marshal(fields); err == nil {
					obj = reencoded
				}
			}
		}
	}
	return normName, obj
}

func toolInputFromState(st *ocToolState) []byte {
	if st == nil || len(st.Input) == 0 {
		return []byte("{}")
	}
	return st.Input
}

func normalizeJSONObject(raw []byte) []byte {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []byte("{}")
	}
	if json.Valid([]byte(trimmed)) && strings.HasPrefix(trimmed, "{") {
		return []byte(trimmed)
	}
	wrapped, _ := json.Marshal(map[string]string{"input": trimmed})
	return wrapped
}

func buildToolResult(callID, toolName string, part ocContentPart, fallbackTS int64) (piagent.ToolResultMessage, int64) {
	ts := fallbackTS
	var durationMs *int64

	// Extract timing from either part.Time or state.Time.
	tm := part.Time
	if tm == nil && part.State != nil {
		tm = part.State.Time
	}
	if tm != nil {
		end := int64(tm.Completed)
		if end <= 0 {
			end = int64(tm.End)
		}
		if end > 0 {
			ts = end
		}
		start := int64(tm.Ran)
		if start <= 0 {
			start = int64(tm.Created)
		}
		if start <= 0 {
			start = int64(tm.Start)
		}
		if start > 0 && end >= start {
			d := end - start
			durationMs = &d
		}
	}

	var details json.RawMessage
	if part.State != nil && len(part.State.Metadata) > 0 {
		if enc, err := json.Marshal(part.State.Metadata); err == nil {
			details = enc
		}
	}

	status := ""
	if part.State != nil {
		status = strings.ToLower(strings.TrimSpace(part.State.Status))
	}

	switch status {
	case "completed":
		content := extractToolResultContent(part.State)
		return piagent.ToolResultMessage{
			ToolCallID: callID,
			ToolName:   toolName,
			Content:    content,
			Details:    details,
			IsError:    false,
			Timestamp:  ts,
			DurationMs: durationMs,
		}, ts

	case "error":
		errMsg := extractToolErrorMessage(part.State.Error)
		if errMsg == "" {
			errMsg = strings.TrimSpace(part.State.Output)
		}
		if errMsg == "" {
			errMsg = "Tool execution failed"
		}
		return piagent.ToolResultMessage{
			ToolCallID: callID,
			ToolName:   toolName,
			Content:    piagent.ContentList{piagent.TextContent{Text: errMsg}},
			Details:    details,
			IsError:    true,
			Timestamp:  ts,
			DurationMs: durationMs,
		}, ts

	default:
		return piagent.ToolResultMessage{
			ToolCallID: callID,
			ToolName:   toolName,
			Content:    piagent.ContentList{piagent.TextContent{Text: "[migrated from opencode: tool result unavailable or turn interrupted]"}},
			Details:    details,
			IsError:    true,
			Timestamp:  ts,
			DurationMs: durationMs,
		}, ts
	}
}

func extractToolResultContent(st *ocToolState) piagent.ContentList {
	if st == nil {
		return piagent.ContentList{piagent.TextContent{Text: "(no output)"}}
	}
	var out piagent.ContentList
	for _, c := range st.Content {
		switch c.Type {
		case "text":
			if c.Text != "" {
				out = append(out, piagent.TextContent{Text: c.Text})
			}
		case "file", "image":
			raw, mimeType, name, ok := decodeAttachment(ocFileAttachment{
				Data: c.Data,
				URI:  c.URI,
				Mime: c.Mime,
				Name: c.Name,
			})
			if ok && strings.HasPrefix(strings.ToLower(mimeType), "image/") {
				out = append(out, piagent.ImageContent{
					Data:     base64.StdEncoding.EncodeToString(raw),
					MIMEType: mimeType,
					Name:     name,
				})
			} else if name != "" || mimeType != "" {
				out = append(out, piagent.TextContent{Text: fmt.Sprintf("[file: %s (%s)]", name, mimeType)})
			}
		}
	}
	if len(out) == 0 && st.Output != "" {
		out = append(out, piagent.TextContent{Text: st.Output})
	}
	if len(out) == 0 {
		out = append(out, piagent.TextContent{Text: "(no output)"})
	}
	return out
}

func extractToolErrorMessage(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return strings.TrimSpace(plain)
	}
	var oe ocError
	if json.Unmarshal(raw, &oe) == nil {
		_, msg := oe.normalized()
		if msg != "" {
			return msg
		}
	}
	return trimmed
}

func decodeAttachment(att ocFileAttachment) (data []byte, mimeType, name string, ok bool) {
	mimeType = strings.TrimSpace(att.Mime)
	name = strings.TrimSpace(att.Name)

	// Try data URI in URI / URL / Data first, then raw base64 in Data.
	for _, candidate := range []string{att.URI, att.URL, att.Data} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if strings.HasPrefix(candidate, "data:") {
			if decoded, detectedMime, err := decodeDataURI(candidate); err == nil && len(decoded) > 0 {
				if len(decoded) > maxImportAttachmentBytes {
					return nil, "", "", false
				}
				data = decoded
				if mimeType == "" {
					mimeType = detectedMime
				}
				break
			}
		}
	}

	if len(data) == 0 && strings.TrimSpace(att.Data) != "" && !strings.HasPrefix(strings.TrimSpace(att.Data), "data:") {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(att.Data)); err == nil && len(decoded) > 0 {
			if len(decoded) > maxImportAttachmentBytes {
				return nil, "", "", false
			}
			data = decoded
		}
	}

	if len(data) == 0 {
		return nil, "", "", false
	}
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	if name == "" {
		name = "attachment"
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
