package contractimpl

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"
)

// defaultMessagePage is the page size used when the request names none.
const defaultMessagePage = 200

// toolRef points at one tool part inside an already projected assistant message.
type toolRef struct {
	message int
	part    int
}

// info wraps a concrete message in the contract's message union.
//
// The union carries the payload untouched on the wire; constructing it here is
// what keeps the projection free to build each message as its own struct.
func info(v any) contract.SessionMessageInfo {
	return contract.SessionMessageInfo{Value: v}
}

// contentOf wraps one assistant content part in the contract's content union.
func contentOf(v any) contract.SessionMessageAssistantContent {
	return contract.SessionMessageAssistantContent{Value: v}
}

// sessionMessageList projects a session's append-only log onto the contract's
// message list.
//
// The log is stored the way pi writes it (one entry per record, tool results as
// their own entry); the projection merges a tool result into the assistant
// message that called the tool, because that is how the UI renders a turn.
func (d Deps) sessionMessageList(in any) (any, error) {
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}

	req, ok := in.(*contract.SessionMessageListRequest)
	if !ok {
		return nil, humaBadRequest("invalid message list request")
	}
	sessionID := string(req.SessionID)

	sessionRow, err := session.Get(rdb, sessionID)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, sessionNotFound(sessionID)
		}
		return nil, err
	}

	limit := defaultMessagePage
	if parsed, convErr := strconv.Atoi(req.Limit); convErr == nil && parsed > 0 {
		limit = parsed
	}

	// Virtual projection for agy ACP subagent child sessions: read live steps
	// directly from the subagent's local transcript.jsonl without duplicating
	// entries into SQLite.
	if b, ok := parseAgySubagentBinding(parseMetadataMap(sessionRow.Metadata)); ok && b.Kind == acpSubagentKindAgy {
		projected, _, projErr := projectAgySubagentTranscript(
			b.ConversationID,
			b.LogPath,
			sessionRow.Directory,
			b.ProviderID,
			sessionRow.AgentID,
		)
		if projErr != nil && !errors.Is(projErr, os.ErrNotExist) {
			return nil, projErr
		}
		enrichACPSubagentTools(rdb, sessionRow, projected)
		page, pageErr := messagePage(projected, req, limit)
		if pageErr != nil {
			return nil, pageErr
		}
		return &contract.SessionMessageListResponse{Body: page}, nil
	}

	liveSnap := d.liveAssistantSnapshot(sessionID)
	order := req.Order
	if order == "" {
		order = "desc"
	}
	var cacheKey messagePageCacheKey
	canCache := d.MsgCache != nil && req.Cursor == "" && liveSnap == nil && sessionRow.LeafID != nil && *sessionRow.LeafID != ""
	if canCache {
		cacheKey = messagePageCacheKey{
			sessionID: sessionID,
			leafID:    *sessionRow.LeafID,
			limit:     limit,
			order:     order,
			msgType:   req.Type,
		}
		if cached, ok := d.MsgCache.get(cacheKey); ok {
			return &contract.SessionMessageListResponse{Body: cached}, nil
		}
	}

	cacheAndReturn := func(page contract.SessionMessagesResponse, skipCache bool) (*contract.SessionMessageListResponse, error) {
		if canCache && !skipCache {
			d.MsgCache.put(cacheKey, page)
		}
		return &contract.SessionMessageListResponse{Body: page}, nil
	}

	// Fast path for opening a session (latest page, descending, no cursor/type
	// filter): start with a tight tail window sized to limit and widen
	// progressively only if high tool-result density prevents filling the page.
	// This avoids reading and projecting hundreds of discarded older entries on
	// initial load (typically limit=20..40).
	if req.Cursor == "" && req.Type == "" && order == "desc" {
		windows := progressiveTailWindows(limit)
		for _, window := range windows {
			tailRows, hasOlder, err := session.ListEntriesTail(rdb, sessionID, window)
			if err != nil {
				return nil, err
			}
			if !hasOlder {
				projected := d.appendLiveAssistant(sessionID, projectEntriesInDir(tailRows, sessionRow.Directory))
				enrichACPSubagentTools(rdb, sessionRow, projected)
				page, err := messagePage(projected, req, limit)
				if err != nil {
					return nil, err
				}
				return cacheAndReturn(page, hasRunningACPSubagent(projected))
			}
			// Align the slice start to a non-toolResult row so no leading toolResult
			// is orphaned from its calling assistant message.
			start := firstNonToolResultIndex(tailRows)
			if start < len(tailRows) {
				hasRealIdle := hasIdleRow(tailRows)
				if !hasRealIdle {
					hasRealIdle, _ = session.HasEntryType(rdb, sessionID, "idle")
				}
				projected := d.appendLiveAssistant(sessionID, projectEntriesInDirWithIdle(tailRows[start:], sessionRow.Directory, hasRealIdle))
				if len(projected) >= limit+2 {
					enrichACPSubagentTools(rdb, sessionRow, projected)
					page, err := messagePage(projected, req, limit)
					if err != nil {
						return nil, err
					}
					return cacheAndReturn(page, hasRunningACPSubagent(projected))
				}
			}
		}
	}

	rows, err := session.ListEntries(rdb, sessionID, "asc", 0)
	if err != nil {
		return nil, err
	}
	projected := projectEntriesInDir(rows, sessionRow.Directory)
	if req.Cursor == "" {
		projected = d.appendLiveAssistant(sessionID, projected)
	}
	enrichACPSubagentTools(rdb, sessionRow, projected)
	page, err := messagePage(projected, req, limit)
	if err != nil {
		return nil, err
	}
	return cacheAndReturn(page, hasRunningACPSubagent(projected))
}

func progressiveTailWindows(limit int) []int {
	w1 := max(limit*3, 64)
	w2 := max(limit*8, 240)
	w3 := max(limit*20, 640)
	if w1 >= w2 {
		return []int{w1}
	}
	if w2 >= w3 {
		return []int{w1, w2}
	}
	return []int{w1, w2, w3}
}

func (d Deps) liveAssistantSnapshot(sessionID string) *contract.SessionMessageAssistant {
	if d.Runs != nil {
		if snap := d.Runs.activeAssistantSnapshot(sessionID); snap != nil {
			return snap
		}
	}
	return acpDetachedSnapshot(sessionID)
}

func (d Deps) appendLiveAssistant(sessionID string, projected []contract.SessionMessageInfo) []contract.SessionMessageInfo {
	snap := d.liveAssistantSnapshot(sessionID)
	if snap == nil || snap.ID == "" {
		return projected
	}
	snapID := string(snap.ID)
	for _, existing := range projected {
		if projectedMessageID(existing) == snapID {
			return projected
		}
	}
	return append(projected, info(snap))
}

type messageCursor struct {
	Direction, Anchor, Kind string
	Before                  bool
}

func (c messageCursor) encode() *string {
	raw, _ := json.Marshal(c)
	token := base64.RawURLEncoding.EncodeToString(raw)
	return &token
}

// Tool results may follow the assistant entry across a page boundary. Page the
// projected messages, not the underlying agent log, and anchor by stable ID.
func messagePage(messages []contract.SessionMessageInfo, req *contract.SessionMessageListRequest, limit int) (contract.SessionMessagesResponse, error) {
	page := contract.SessionMessagesResponse{Data: []contract.SessionMessageInfo{}}
	c := messageCursor{Direction: req.Order, Kind: req.Type}
	if c.Direction == "" {
		c.Direction = "desc"
	}
	if req.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(req.Cursor)
		if err != nil || json.Unmarshal(raw, &c) != nil || c.Anchor == "" {
			return page, humaBadRequest("invalid message cursor")
		}
	}
	if c.Direction != "asc" && c.Direction != "desc" {
		return page, humaBadRequest("invalid message order")
	}
	if c.Kind != "" {
		messages = slices.DeleteFunc(messages, func(m contract.SessionMessageInfo) bool { return projectedType(m) != c.Kind })
	}
	if c.Direction == "desc" {
		slices.Reverse(messages)
	}
	first, last := 0, len(messages)
	if c.Anchor != "" {
		i := slices.IndexFunc(messages, func(m contract.SessionMessageInfo) bool { return projectedMessageID(m) == c.Anchor })
		if i < 0 {
			// Anchor was pruned/reverted: return an empty 200 page rather than 400
			// so pagination clients stop cleanly.
			return page, nil
		}
		if c.Before {
			last = i
			first = max(0, last-limit)
		} else {
			first = i + 1
		}
	}
	last = first + min(last-first, limit)
	page.Data = messages[first:last]
	if first < last {
		if last < len(messages) {
			c.Before = false
			c.Anchor = projectedMessageID(messages[last-1])
			page.Cursor.Next = c.encode()
		}
		if first > 0 {
			c.Before = true
			c.Anchor = projectedMessageID(messages[first])
			page.Cursor.Previous = c.encode()
		}
	}
	return page, nil
}

func projectedType(m contract.SessionMessageInfo) string {
	switch v := m.Value.(type) {
	case *contract.SessionMessageAssistant:
		return v.Type
	case contract.SessionMessageUser:
		return v.Type
	case contract.SessionMessageSynthetic:
		return v.Type
	case contract.SessionMessageIdle:
		return v.Type
	case contract.SessionMessageShell:
		return v.Type
	case map[string]any:
		return stringOf(v["type"])
	default:
		return ""
	}
}

// projectEntries turns stored entries into contract messages.
func projectEntries(rows []model.SessionEntryModel) []contract.SessionMessageInfo {
	return projectEntriesInDir(rows, "")
}

// projectEntriesInDir turns stored entries into contract messages, normalizing
// ACP tool file paths relative to cwd when available.
func projectEntriesInDir(rows []model.SessionEntryModel, cwd string) []contract.SessionMessageInfo {
	return projectEntriesInDirWithIdle(rows, cwd, hasIdleRow(rows))
}

func hasIdleRow(rows []model.SessionEntryModel) bool {
	for _, row := range rows {
		if row.Type == "idle" {
			return true
		}
	}
	return false
}

// isToolResultEntry reports whether a raw session_entry row is a toolResult
// message without full JSON decoding of potentially huge non-toolResult payloads.
func isToolResultEntry(row model.SessionEntryModel) bool {
	if row.Type != "message" || row.Data == "" {
		return false
	}
	if !strings.Contains(row.Data, `"role":"toolResult"`) && !strings.Contains(row.Data, `"role": "toolResult"`) {
		return false
	}
	var head struct {
		Role string `json:"role"`
	}
	return json.Unmarshal([]byte(row.Data), &head) == nil && head.Role == "toolResult"
}

func firstNonToolResultIndex(rows []model.SessionEntryModel) int {
	for i, row := range rows {
		if !isToolResultEntry(row) {
			return i
		}
	}
	return len(rows)
}

func projectEntriesInDirWithIdle(rows []model.SessionEntryModel, cwd string, hasRealIdle bool) []contract.SessionMessageInfo {
	out := make([]contract.SessionMessageInfo, 0, len(rows))
	tools := map[string]toolRef{}

	// Legacy sessions written before idle markers were persisted have no idle
	// rows at all; only synthesize implied boundaries for those sessions so
	// modern sessions with real idle markers never split steered turns.
	lastWasAssistant := false
	var lastAssistant *contract.SessionMessageAssistant

	for _, row := range rows {
		var payload map[string]any
		if row.Data != "" {
			_ = json.Unmarshal([]byte(row.Data), &payload)
		}

		switch row.Type {
		case "message":
			role := stringOf(payload["role"])
			if !hasRealIdle && role == "user" && lastWasAssistant {
				out = append(out, info(contract.SessionMessageIdle{
					ID:      contract.SessionMessageID("msg_" + strings.TrimPrefix(row.ID, "msg_") + "_idle"),
					Type:    "idle",
					Outcome: "succeeded",
					Time:    contract.SessionMessageIdleTime{Created: float64(row.Created)},
				}))
			}
			prevLen := len(out)
			projectMessageInDir(payload, row, cwd, &out, tools)
			if role == "assistant" && len(out) > prevLen {
				if a, ok := out[len(out)-1].Value.(*contract.SessionMessageAssistant); ok {
					lastAssistant = a
				}
			}
			lastWasAssistant = role == "assistant"
		case "idle":
			if lastAssistant != nil {
				if rawFiles, ok := payload["files"].([]any); ok && len(rawFiles) > 0 {
					files := make([]contract.RelativePath, 0, len(rawFiles))
					for _, f := range rawFiles {
						if s := stringOf(f); s != "" {
							files = append(files, contract.RelativePath(s))
						}
					}
					if len(files) > 0 {
						if lastAssistant.Snapshot == nil {
							lastAssistant.Snapshot = &contract.SessionMessageAssistantSnapshot{}
						}
						lastAssistant.Snapshot.Files = files
					}
				}
			}
			projectIdle(payload, row, &out)
			lastWasAssistant = false
			lastAssistant = nil
		case "bash_execution", "bashExecution":
			projectBashExecution(payload, row, &out)
		case "compaction", "compaction_summary":
			projectCompaction(payload, row, &out)
		}
	}
	return out
}

// sessionMessageGet reads one message of a session.
//
// A tool result merges into the part that called it, so the log is projected up
// to the wanted row rather than looked up on its own.
func (d Deps) sessionMessageGet(in any) (any, error) {
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}

	req, ok := in.(*contract.SessionMessageGetRequest)
	if !ok {
		return nil, humaBadRequest("invalid message request")
	}

	sessionID := string(req.SessionID)
	messageID := string(req.MessageID)

	sessionRow, err := session.Get(rdb, sessionID)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, sessionNotFound(sessionID)
		}
		return nil, err
	}

	// Fast path: locate the target entry on the active branch and read only its
	// immediately following toolResult/idle rows instead of scanning the entire
	// session log. Synthetic legacy idle IDs (ending in "_idle") fall back below.
	const singleMessageWindow = 256
	if slice, err := session.ListEntriesFromEntry(rdb, sessionID, messageID, singleMessageWindow); err == nil && len(slice) > 0 {
		// Keep target + consecutive toolResults + an immediately trailing idle
		// row (which may attach Snapshot.Files to the assistant message).
		end := 1
		complete := len(slice) < singleMessageWindow
		for end < len(slice) {
			if isToolResultEntry(slice[end]) {
				end++
				continue
			}
			if slice[end].Type == "idle" {
				end++
			}
			complete = true
			break
		}
		if complete {
			for _, message := range projectEntriesInDir(slice[:end], sessionRow.Directory) {
				if projectedMessageID(message) != messageID {
					continue
				}
				out := &contract.SessionMessageGetResponse{}
				out.Body = contract.SessionMessageGetResponseBody{Data: message}
				return out, nil
			}
		}
	}

	rows, err := session.ListEntries(rdb, sessionID, "asc", 0)
	if err != nil {
		return nil, err
	}

	for _, message := range projectEntriesInDir(rows, sessionRow.Directory) {
		if projectedMessageID(message) != messageID {
			continue
		}

		out := &contract.SessionMessageGetResponse{}
		out.Body = contract.SessionMessageGetResponseBody{Data: message}
		return out, nil
	}

	if snap := d.liveAssistantSnapshot(sessionID); snap != nil && string(snap.ID) == messageID {
		out := &contract.SessionMessageGetResponse{}
		out.Body = contract.SessionMessageGetResponseBody{Data: info(snap)}
		return out, nil
	}

	return nil, messageNotFound(sessionID, messageID)
}

// projectedMessageID reads the id out of a projected message.
//
// The union wrapper hides the variant and the variants spell their id with
// different types, so the id comes off the encoded shape rather than a switch
// over every kind.
func projectedMessageID(message contract.SessionMessageInfo) string {
	encoded, err := json.Marshal(message.Value)
	if err != nil {
		return ""
	}

	var probe struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(encoded, &probe); err != nil {
		return ""
	}

	return probe.ID
}

// projectIdle renders a stored turn boundary.
//
// The marker closes a turn: every step since the previous one belongs to it,
// including prompts steered in while it ran. Readers measure a turn from its
// prompt to the last step before the next marker, so without a stored marker
// those measurements drift back to the first prompt of the conversation.
func projectIdle(payload map[string]any, row model.SessionEntryModel, out *[]contract.SessionMessageInfo) {
	outcome := stringOf(payload["outcome"])
	if outcome == "" {
		outcome = "succeeded"
	}

	*out = append(*out, info(contract.SessionMessageIdle{
		ID:      messageID(row.ID),
		Type:    "idle",
		Outcome: outcome,
		Error:   idleError(payload),
		Time:    contract.SessionMessageIdleTime{Created: float64(row.Created)},
	}))
}

// idleError reads the failure a marker stored.
//
// A marker that only remembered its outcome left the transcript's Error row empty
// after a reload: the text lives in the structured error, so it has to survive the
// projection as well as the write.
func idleError(payload map[string]any) *contract.SessionStructuredError {
	raw, exists := payload["error"]
	if !exists || raw == nil {
		return nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var failure contract.SessionStructuredError
	if err := json.Unmarshal(encoded, &failure); err != nil || failure.Message == "" {
		return nil
	}
	return &failure
}

// projectMessageInDir handles the role-tagged entries: user, assistant and tool result.
func projectMessageInDir(payload map[string]any, row model.SessionEntryModel, cwd string, out *[]contract.SessionMessageInfo, tools map[string]toolRef) {
	role, _ := payload["role"].(string)
	created := createdAt(payload, row)

	switch role {
	case "user":
		if marker, ok := payload["goal_turn"].(map[string]any); ok {
			desc := stringOf(payload["description"])
			*out = append(*out, info(contract.SessionMessageSynthetic{ID: messageID(row.ID), Type: "synthetic", Text: flattenText(payload["content"]), Description: &desc, Metadata: map[string]contract.JSONValue{"source": {Value: "goal"}, "kind": {Value: marker["kind"]}}, Time: contract.SessionMessageSyntheticTime{Created: created}}))
			return
		}
		if raw, ok := payload["syntheticPayload"]; ok {
			var sp contract.SessionInboxSyntheticPayload
			if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &sp) == nil {
				*out = append(*out, info(contract.SessionMessageSynthetic{
					ID:          messageID(row.ID),
					Type:        "synthetic",
					Text:        sp.Text,
					Description: sp.Description,
					Metadata:    sp.Metadata,
					Time:        contract.SessionMessageSyntheticTime{Created: created},
				}))
				return
			}
		}
		if raw, ok := payload["promptPayload"]; ok {
			var p contract.SessionInboxUserPayload
			if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &p) == nil {
				*out = append(*out, info(contract.SessionMessageUser{ID: messageID(row.ID), Type: "user", Text: p.Text, Agents: p.Agents, Skills: p.Skills, Files: p.Files, Metadata: p.Metadata, Time: contract.SessionMessageUserTime{Created: created}}))
				return
			}
		}
		*out = append(*out, info(contract.SessionMessageUser{
			ID:   messageID(row.ID),
			Type: "user",
			Text: flattenText(payload["content"]),
			Time: contract.SessionMessageUserTime{Created: created},
		}))

	case "assistant":
		// Every turn runs on the one agent this server offers, so an entry that
		// does not name one still resolves in the UI.
		agent := stringOf(payload["agent"])
		if agent == "" {
			agent = string(defaultAgent().ID)
		}

		// The entry is appended when the message finished, so its row time is
		// the completion time. Without it the client cannot measure a turn: it
		// falls back to the nearest input it can find, which after a reload is a
		// message from an earlier turn.
		completed := float64(row.Created)
		// A stored turn records its dispatch time, which is where the turn and its
		// first-token wait are measured from.
		if stamp, ok := payload["started"].(float64); ok && stamp > 0 {
			created = stamp
		}
		// The first token exists only when the turn streamed output at all, so it
		// stays nil for an empty answer instead of claiming a zero wait.
		var firstToken *float64
		if stamp, ok := payload["firstToken"].(float64); ok && stamp > 0 {
			firstToken = &stamp
		}
		streamed := completed
		if stamp, ok := payload["streamed"].(float64); ok && stamp > 0 {
			streamed = stamp
		}
		message := &contract.SessionMessageAssistant{
			ID:      messageID(row.ID),
			Type:    "assistant",
			Model:   modelFromPayload(payload),
			Agent:   contract.AgentID(agent),
			Content: []contract.SessionMessageAssistantContent{},
			Time: contract.SessionMessageAssistantTime{
				Created:    created,
				Completed:  &completed,
				Streamed:   &streamed,
				FirstToken: firstToken,
			},
		}
		messageIndex := len(*out)
		*out = append(*out, info(message))
		message.Tokens = tokensFromPayload(payload["usage"])
		if cost, ok := payload["cost"].(float64); ok && cost > 0 {
			c := contract.MoneyUSD(cost)
			message.Cost = &c
		}
		if finish := stringOf(payload["stopReason"]); finish != "" {
			message.Finish = &finish
		}
		if rawFinish := stringOf(payload["rawStopReason"]); rawFinish != "" {
			message.RawFinish = &rawFinish
		}
		if errObj := mapOfAny(payload["error"]); len(errObj) > 0 {
			errType := stringOf(errObj["type"])
			if errType == "" {
				errType = "unknown"
			}
			message.Error = &contract.SessionStructuredError{
				Type:    errType,
				Message: stringOf(errObj["message"]),
			}
		} else if errMsg := stringOf(payload["errorMessage"]); errMsg != "" && (stringOf(payload["stopReason"]) == "error" || stringOf(payload["stopReason"]) == "aborted") {
			errType := "provider"
			if stringOf(payload["stopReason"]) == "aborted" {
				errType = "aborted"
			}
			message.Error = &contract.SessionStructuredError{
				Type:    errType,
				Message: errMsg,
			}
		}
		projectAssistantContent(message, payload["content"], row, messageIndex, tools)
		projectAgentTools(message, payload["agentTools"], cwd, row)

	case "toolResult", "tool_result":
		// Merge into the assistant message that called the tool, so a tool call
		// renders as one card with its result.
		callID := stringOf(payload["toolCallId"])
		if callID == "" {
			callID = stringOf(payload["tool_call_id"])
		}
		ref, ok := tools[callID]
		if !ok {
			return
		}
		applyToolResult(*out, ref, payload, created)
	}
}

// projectAssistantContent fills the assistant's content parts and remembers
// where each tool part sits so its result can be attached later.
func projectAssistantContent(message *contract.SessionMessageAssistant, content any, row model.SessionEntryModel, messageIndex int, tools map[string]toolRef) {
	parts, ok := content.([]any)
	if !ok {
		// A plain string is still a valid body: treat it as one text part.
		if text, ok := content.(string); ok && text != "" {
			message.Content = append(message.Content, contentOf(contract.SessionMessageAssistantText{Type: "text", Text: text}))
		}
		return
	}

	for _, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch stringOf(part["type"]) {
		case "text":
			message.Content = append(message.Content, contentOf(contract.SessionMessageAssistantText{
				Type: "text",
				Text: stringOf(part["text"]),
			}))
		case "thinking", "reasoning":
			text := stringOf(part["thinking"])
			if text == "" {
				text = stringOf(part["text"])
			}
			reasoning := contract.SessionMessageAssistantReasoning{
				Type: "reasoning",
				Text: text,
			}
			if rawTime, ok := part["time"].(map[string]any); ok {
				if created, ok := rawTime["created"].(float64); ok && created > 0 {
					rt := &contract.SessionMessageAssistantReasoningTime{Created: created}
					if completed, ok := rawTime["completed"].(float64); ok && completed > 0 {
						rt.Completed = &completed
					}
					reasoning.Time = rt
				}
			}
			message.Content = append(message.Content, contentOf(reasoning))
		case "toolCall", "tool_call", "tool":
			id := stringOf(part["id"])
			if id == "" {
				id = stringOf(part["toolCallId"])
			}
			name := stringOf(part["name"])
			tool := contract.SessionMessageAssistantTool{
				Type: "tool",
				ID:   id,
				Name: name,
				// The client's running state carries a metadata record, and reads
				// `metadata.output` for progress. A state without one crashes its
				// renderer as soon as the transcript is read.
				State: contract.SessionMessageToolState{Value: contract.SessionMessageToolStateRunning{
					Status:   "running",
					Input:    jsonValues(mapOfAny(part["arguments"])),
					Metadata: map[string]contract.JSONValue{},
				}},
				Time: contract.SessionMessageAssistantToolTime{Created: float64(row.Created)},
			}
			message.Content = append(message.Content, contentOf(tool))
			tools[id] = toolRef{message: messageIndex, part: len(message.Content) - 1}
		}
	}
}

// maxProjectedToolOutputBytes bounds any single projected tool output sent over
// HTTP to the browser so legacy multi-megabyte SQLite entries cannot freeze the UI.
const maxProjectedToolOutputBytes = 128 * 1024

// projectAgentTools projects persisted ACP agent tool records into assistant
// tool content parts so reloaded transcripts match live SSE tool cards.
func projectAgentTools(message *contract.SessionMessageAssistant, raw any, cwd string, row model.SessionEntryModel) {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return
	}
	for _, entry := range items {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		id := stringOf(item["id"])
		if id == "" {
			continue
		}
		rawTitle := stringOf(item["title"])
		rawKind := stringOf(item["kind"])
		rawName := stringOf(item["name"])
		explicitRawName := stringOf(item["rawName"])
		output := stringOf(item["output"])
		precomputedFiles, hasPrecomputedFiles := item["files"].([]any)
		var diffs []piagent.AgentToolDiff
		if !hasPrecomputedFiles || len(precomputedFiles) == 0 {
			diffs = agentToolDiffsOf(item["diffs"])
		}
		projected := acpProjectToolEx(acpToolSource{
			RawName:   explicitRawName,
			Title:     rawTitle,
			Kind:      rawKind,
			Fallback:  rawName,
			CWD:       cwd,
			Input:     mapOfAny(item["input"]),
			Locations: stringSliceOf(item["locations"]),
			Diffs:     diffs,
			Output:    output,
		})
		name := projected.Name
		input := jsonValues(projected.Input)
		metadata := map[string]contract.JSONValue{
			"acp": {Value: true},
		}
		if title := acpSingleLine(rawTitle, 200); title != "" {
			metadata["title"] = contract.JSONValue{Value: title}
		}
		if kind := rawKind; kind != "" {
			metadata["kind"] = contract.JSONValue{Value: kind}
		}
		for k, v := range projected.Metadata {
			metadata[k] = contract.JSONValue{Value: v}
		}
		if convID := strings.TrimSpace(stringOf(item["acpConversationID"])); convID != "" {
			metadata["acpConversationID"] = contract.JSONValue{Value: convID}
		}
		if logPath := strings.TrimSpace(stringOf(item["acpLogPath"])); logPath != "" {
			metadata["acpLogPath"] = contract.JSONValue{Value: logPath}
		}
		if hasPrecomputedFiles && len(precomputedFiles) > 0 {
			metadata["files"] = contract.JSONValue{Value: precomputedFiles}
		}
		_, hasFiles := metadata["files"]
		created := float64(row.Created)
		if stamp, ok := item["created"].(float64); ok && stamp > 0 {
			created = stamp
		}
		toolTime := contract.SessionMessageAssistantToolTime{Created: created}
		if stamp, ok := item["completed"].(float64); ok && stamp > 0 {
			completed := stamp
			toolTime.Completed = &completed
		}

		status := strings.ToLower(strings.TrimSpace(stringOf(item["status"])))
		var state contract.SessionMessageToolState
		switch status {
		case "failed", "cancelled":
			errType := "tool.execution"
			errMsg := strings.TrimSpace(capToolOutputUTF8(output, maxProjectedToolOutputBytes))
			if status == "cancelled" {
				errType = "aborted"
				if errMsg == "" {
					errMsg = "Tool cancelled"
				}
			} else if errMsg == "" {
				errMsg = "Tool failed"
			}
			state = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateError{
				Status:   "error",
				Input:    input,
				Error:    contract.SessionStructuredError{Type: errType, Message: errMsg},
				Metadata: metadata,
			}}
		default:
			outText := output
			if hasFiles && len(outText) > maxRedundantDiffOutputBytes {
				outText = ""
			} else {
				outText = capToolOutputUTF8(outText, maxProjectedToolOutputBytes)
			}
			if strings.TrimSpace(outText) == "" {
				outText = "(no output)"
			}
			state = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateCompleted{
				Status:   "completed",
				Input:    input,
				Metadata: metadata,
				Content:  []contract.ToolContent{{Value: contract.ToolTextContent{Type: "text", Text: outText}}},
			}}
		}

		message.Content = append(message.Content, contentOf(contract.SessionMessageAssistantTool{
			Type:     "tool",
			ID:       id,
			Name:     name,
			State:    state,
			Time:     toolTime,
			Executed: boolPtr(true),
		}))
	}
}

// applyToolResult attaches a tool's output to the part that called it.
func applyToolResult(out []contract.SessionMessageInfo, ref toolRef, payload map[string]any, created float64) {
	if ref.message >= len(out) {
		return
	}
	message, ok := out[ref.message].Value.(*contract.SessionMessageAssistant)
	if !ok || ref.part >= len(message.Content) {
		return
	}
	tool, ok := message.Content[ref.part].Value.(contract.SessionMessageAssistantTool)
	if !ok {
		return
	}

	status := "completed"
	if isError, _ := payload["isError"].(bool); isError {
		status = "failed"
	}
	output := capToolOutputUTF8(flattenText(payload["content"]), maxProjectedToolOutputBytes)
	if strings.TrimSpace(output) == "" {
		output = "(no output)"
	}
	// The stored state has to be one the client can read: a completed result
	// carries its input, a metadata record and its content parts, and a failure
	// carries a structured error instead of content.
	// The state the caller wrote is a typed branch now, so its input is read
	// from the branch rather than out of a loose map.
	input := map[string]contract.JSONValue{}
	switch current := tool.State.Value.(type) {
	case contract.SessionMessageToolStateRunning:
		input = current.Input
	case map[string]any:
		if existing, exists := current["input"]; exists && existing != nil {
			input = jsonValues(mapOfAny(existing))
		}
	}
	metadata := map[string]contract.JSONValue{}
	if details, ok := payload["details"].(map[string]any); ok {
		for k, v := range details {
			if k != "" && v != nil {
				metadata[k] = contract.JSONValue{Value: v}
			}
		}
	}
	if status == "failed" {
		errType := "tool.execution"
		if isAbortedToolError(output, metadata) {
			errType = "aborted"
		}
		tool.State = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateError{
			Status: "error",
			Input:  input,
			Error: contract.SessionStructuredError{
				Type:    errType,
				Message: output,
			},
			Metadata: metadata,
		}}
	} else {
		tool.State = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateCompleted{
			Status:   "completed",
			Input:    input,
			Metadata: metadata,
			Content:  projectedToolContent(payload["content"], output),
		}}
	}
	tool.Executed = boolPtr(true)
	tool.Time.Completed = &created
	if message.Time.Completed == nil || *message.Time.Completed < created {
		message.Time.Completed = &created
	}
	message.Content[ref.part] = contentOf(tool)
}

// projectBashExecution renders a shell run as the contract's shell message.
func projectBashExecution(payload map[string]any, row model.SessionEntryModel, out *[]contract.SessionMessageInfo) {
	output := stringOf(payload["output"])
	shellID := stringOf(payload["shellID"])
	if shellID == "" {
		shellID = row.ID
	}
	status := stringOf(payload["status"])
	if status == "" {
		status = "exited"
		if cancelled, _ := payload["cancelled"].(bool); cancelled {
			status = "killed"
		}
	}

	shellTime := contract.SessionMessageShellTime{Created: float64(row.Created)}
	if completed, ok := payload["completed"].(float64); ok && completed > 0 {
		shellTime.Completed = &completed
	}
	message := contract.SessionMessageShell{
		ID:      messageID(row.ID),
		Type:    "shell",
		Command: stringOf(payload["command"]),
		ShellID: contract.ShellID(shellID),
		Status:  status,
		Time:    shellTime,
	}
	if output != "" {
		truncated, _ := payload["truncated"].(bool)
		origSize := int64(len(output))
		if len(output) > maxProjectedToolOutputBytes {
			output = capToolOutputUTF8(output, maxProjectedToolOutputBytes)
			truncated = true
		}
		message.Output = &contract.SessionMessageShellOutput{
			Output:    output,
			Size:      origSize,
			Truncated: truncated,
		}
	}
	if payload["exitCode"] != nil {
		message.Exit = payload["exitCode"]
	}
	*out = append(*out, info(message))
}

func projectedToolContent(raw any, fallbackText string) []contract.ToolContent {
	parts, ok := raw.([]any)
	if !ok || len(parts) == 0 {
		return []contract.ToolContent{{Value: contract.ToolTextContent{Type: "text", Text: fallbackText}}}
	}
	out := make([]contract.ToolContent, 0, len(parts))
	for _, item := range parts {
		block, ok := item.(map[string]any)
		if !ok {
			continue
		}
		switch stringOf(block["type"]) {
		case "text":
			if text := stringOf(block["text"]); text != "" {
				out = append(out, contract.ToolContent{Value: contract.ToolTextContent{
					Type: "text",
					Text: capToolOutputUTF8(text, maxProjectedToolOutputBytes),
				}})
			}
		case "image":
			data := stringOf(block["data"])
			mimeType := stringOf(block["mimeType"])
			if mimeType == "" {
				mimeType = stringOf(block["mime"])
			}
			if data != "" && mimeType != "" {
				fileContent := contract.ToolFileContent{
					Type: "file",
					Mime: mimeType,
					URI:  "data:" + mimeType + ";base64," + data,
				}
				if name := stringOf(block["name"]); name != "" {
					fileContent.Name = &name
				}
				out = append(out, contract.ToolContent{Value: fileContent})
			}
		}
	}
	if len(out) == 0 {
		return []contract.ToolContent{{Value: contract.ToolTextContent{Type: "text", Text: fallbackText}}}
	}
	return out
}

// projectCompaction renders a compaction marker so the UI can show where the
// transcript was summarised.
func projectCompaction(payload map[string]any, row model.SessionEntryModel, out *[]contract.SessionMessageInfo) {
	// SessionMessageCompaction is a union in the contract, so the value is built
	// as plain JSON rather than a generated struct.
	item := map[string]any{
		"id":      string(messageID(row.ID)),
		"status":  "completed",
		"reason":  cmpReason(payload),
		"type":    "compaction",
		"summary": stringOf(payload["summary"]),
		"time":    map[string]any{"created": float64(row.Created)},
	}
	if model := payload["model"]; model != nil {
		item["model"] = model
	}
	if tokens := payload["tokens"]; tokens != nil {
		item["tokens"] = tokens
	}
	if cost, ok := payload["cost"].(float64); ok && cost > 0 {
		item["cost"] = cost
	}
	*out = append(*out, info(item))
}

func cmpReason(payload map[string]any) string {
	if r := stringOf(payload["reason"]); r != "" {
		return r
	}
	return "auto"
}

// flattenText joins the text of a message content, which pi stores either as a
// string or as an array of typed parts.
func flattenText(content any) string {
	switch value := content.(type) {
	case string:
		return value
	case []any:
		text := ""
		for _, raw := range value {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if text != "" {
				text += "\n"
			}
			text += stringOf(part["text"])
		}
		return text
	}
	return ""
}

// modelFromPayload reads the model a turn ran on, normalizing bare model IDs
// to "<providerID>/<modelID>" so the UI catalog lookup resolves cleanly.
func modelFromPayload(payload map[string]any) contract.ModelRef {
	// pi stores the model as a plain id with the provider beside it; an older
	// entry may still carry the nested {id, providerID} shape.
	if id, ok := payload["model"].(string); ok {
		providerID := stringOf(payload["provider"])
		if providerID != "" && id != "" && !strings.HasPrefix(id, providerID+"/") {
			id = providerID + "/" + id
		}
		ref := contract.ModelRef{
			ID:         id,
			ProviderID: contract.ProviderID(providerID),
		}
		if variant := stringOf(payload["variant"]); variant != "" {
			ref.Variant = &variant
		}
		return ref
	}

	model, _ := payload["model"].(map[string]any)
	if model == nil {
		return contract.ModelRef{}
	}
	providerID := stringOf(model["providerID"])
	id := stringOf(model["id"])
	if providerID != "" && id != "" && !strings.HasPrefix(id, providerID+"/") {
		id = providerID + "/" + id
	}
	ref := contract.ModelRef{
		ID:         id,
		ProviderID: contract.ProviderID(providerID),
	}
	if variant := stringOf(model["variant"]); variant != "" {
		ref.Variant = &variant
	}
	return ref
}

// createdAt prefers the payload's own timestamp and falls back to the row.
func createdAt(payload map[string]any, row model.SessionEntryModel) float64 {
	if stamp, ok := payload["timestamp"].(float64); ok && stamp > 0 {
		return stamp
	}
	return float64(row.Created)
}

// tokensFromPayload reads the usage a stored assistant message recorded.
//
// The number is what the client divides by the streamed duration, so a turn
// keeps the rate it showed after a reload.
func tokensFromPayload(value any) *contract.TokenUsageInfo {
	usage, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	number := func(key string) float64 {
		if count, ok := usage[key].(float64); ok && count > 0 {
			return count
		}
		return 0
	}

	rawInput := number("input")
	rawOutput := number("output")
	reasoning := number("reasoning")
	cacheRead := number("cacheRead")
	cacheWrite := number("cacheWrite")
	return &contract.TokenUsageInfo{
		Input:     max(0.0, rawInput-cacheRead-cacheWrite),
		Output:    max(0.0, rawOutput-reasoning),
		Reasoning: reasoning,
		Cache: contract.TokenUsageInfoCache{
			Read:  cacheRead,
			Write: cacheWrite,
		},
	}
}

func stringOf(value any) string {
	text, _ := value.(string)
	return text
}

func boolPtr(value bool) *bool { return &value }

// messageID renders a row id as a message id.
//
// The transcript's schema keys on the msg_ prefix. Rows written before the
// prompt assigned one still carry the entry store's ent_ id, and rewriting it
// here keeps an existing conversation readable instead of failing its decode.
func messageID(rowID string) contract.SessionMessageID {
	if strings.HasPrefix(rowID, "msg_") {
		return contract.SessionMessageID(rowID)
	}
	return contract.SessionMessageID("msg_" + strings.TrimPrefix(rowID, "ent_"))
}
