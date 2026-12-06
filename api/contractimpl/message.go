package contractimpl

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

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

	if _, err := session.Get(rdb, sessionID); err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, sessionNotFound(sessionID)
		}
		return nil, err
	}

	limit := defaultMessagePage
	if parsed, convErr := strconv.Atoi(req.Limit); convErr == nil && parsed > 0 {
		limit = parsed
	}

	rows, err := session.ListEntries(rdb, sessionID, "asc", 0)
	if err != nil {
		return nil, err
	}
	page, err := messagePage(projectEntries(rows), req, limit)
	if err != nil {
		return nil, err
	}
	return &contract.SessionMessageListResponse{Body: page}, nil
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
	page := contract.SessionMessagesResponse{}
	c := messageCursor{Direction: req.Order, Kind: req.Type}
	if c.Direction == "" {
		c.Direction = "asc"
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
			return page, humaBadRequest("message cursor no longer exists")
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
	out := make([]contract.SessionMessageInfo, 0, len(rows))
	tools := map[string]toolRef{}

	// A boundary is implied wherever a prompt follows an answer. Sessions written
	// before idle markers were stored have no marker of their own, and a missing
	// boundary makes a turn measure from the first prompt of the conversation
	// instead of from its own.
	lastWasAssistant := false

	for _, row := range rows {
		var payload map[string]any
		if row.Data != "" {
			_ = json.Unmarshal([]byte(row.Data), &payload)
		}

		switch row.Type {
		case "message":
			role := stringOf(payload["role"])
			if role == "user" && lastWasAssistant {
				out = append(out, info(contract.SessionMessageIdle{
					ID:      contract.SessionMessageID("msg_" + strings.TrimPrefix(string(row.ID), "msg_") + "_idle"),
					Type:    "idle",
					Outcome: "succeeded",
					Time:    contract.SessionMessageIdleTime{Created: float64(row.Created)},
				}))
			}
			projectMessage(payload, row, &out, tools)
			lastWasAssistant = role == "assistant"
		case "idle":
			projectIdle(payload, row, &out)
			lastWasAssistant = false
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

	if _, err := session.Get(rdb, sessionID); err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, sessionNotFound(sessionID)
		}
		return nil, err
	}

	rows, err := session.ListEntries(rdb, sessionID, "asc", 0)
	if err != nil {
		return nil, err
	}

	for _, message := range projectEntries(rows) {
		if projectedMessageID(message) != messageID {
			continue
		}

		out := &contract.SessionMessageGetResponse{}
		out.Body = contract.SessionMessageGetResponseBody{Data: message}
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

// projectMessage handles the role-tagged entries: user, assistant and tool result.
func projectMessage(payload map[string]any, row model.SessionEntryModel, out *[]contract.SessionMessageInfo, tools map[string]toolRef) {
	role, _ := payload["role"].(string)
	created := createdAt(payload, row)

	switch role {
	case "user":
		if marker, ok := payload["goal_turn"].(map[string]any); ok {
			desc := stringOf(payload["description"])
			*out = append(*out, info(contract.SessionMessageSynthetic{ID: messageID(row.ID), Type: "synthetic", Text: flattenText(payload["content"]), Description: &desc, Metadata: map[string]contract.JSONValue{"source": {Value: "goal"}, "kind": {Value: marker["kind"]}}, Time: contract.SessionMessageSyntheticTime{Created: created}}))
			return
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
		if finish := stringOf(payload["stopReason"]); finish != "" {
			message.Finish = &finish
		}
		projectAssistantContent(message, payload["content"], row, messageIndex, tools)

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
			message.Content = append(message.Content, contentOf(contract.SessionMessageAssistantReasoning{
				Type: "reasoning",
				Text: text,
			}))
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
	output := flattenText(payload["content"])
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
	if tool.Name == "subagent" {
		if details, ok := payload["details"].(map[string]any); ok {
			if id, ok := details["sessionID"].(string); ok && id != "" {
				metadata["sessionID"] = contract.JSONValue{Value: id}
			}
		}
	}
	if status == "failed" {
		tool.State = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateError{
			Status: "error",
			Input:  input,
			Error: contract.SessionStructuredError{
				Type:    "tool.execution",
				Message: output,
			},
			Metadata: metadata,
		}}
	} else {
		tool.State = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateCompleted{
			Status:   "completed",
			Input:    input,
			Metadata: metadata,
			Content:  []contract.ToolContent{{Value: contract.ToolTextContent{Type: "text", Text: output}}},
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
	status := "completed"
	if cancelled, _ := payload["cancelled"].(bool); cancelled {
		status = "failed"
	} else if code, ok := payload["exitCode"].(float64); ok && code != 0 {
		status = "failed"
	}

	message := contract.SessionMessageShell{
		ID:      messageID(row.ID),
		Type:    "shell",
		Command: stringOf(payload["command"]),
		ShellID: contract.ShellID(shellID),
		Status:  status,
		Time:    contract.SessionMessageShellTime{Created: float64(row.Created)},
	}
	if output != "" {
		message.Output = &contract.SessionMessageShellOutput{
			Output: output,
			Size:   int64(len(output)),
		}
	}
	if payload["exitCode"] != nil {
		message.Exit = payload["exitCode"]
	}
	*out = append(*out, info(message))
}

// projectCompaction renders a compaction marker so the UI can show where the
// transcript was summarised.
func projectCompaction(payload map[string]any, row model.SessionEntryModel, out *[]contract.SessionMessageInfo) {
	// SessionMessageCompaction is a union in the contract, so the value is built
	// as plain JSON rather than a generated struct.
	*out = append(*out, info(map[string]any{
		"id":      row.ID,
		"status":  "completed",
		"reason":  cmpReason(payload),
		"type":    "compaction",
		"summary": stringOf(payload["summary"]),
		"time":    map[string]any{"created": float64(row.Created)},
	}))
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

// modelFromPayload reads the model a turn ran on.
func modelFromPayload(payload map[string]any) contract.ModelRef {
	// pi stores the model as a plain id with the provider beside it; an older
	// entry may still carry the nested {id, providerID} shape.
	if id, ok := payload["model"].(string); ok {
		return contract.ModelRef{
			ID:         id,
			ProviderID: contract.ProviderID(stringOf(payload["provider"])),
		}
	}

	model, _ := payload["model"].(map[string]any)
	if model == nil {
		return contract.ModelRef{}
	}
	ref := contract.ModelRef{
		ID:         stringOf(model["id"]),
		ProviderID: contract.ProviderID(stringOf(model["providerID"])),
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
		if count, ok := usage[key].(float64); ok {
			return count
		}
		return 0
	}

	return &contract.TokenUsageInfo{
		Input:     number("input"),
		Output:    number("output"),
		Reasoning: number("reasoning"),
		Cache: contract.TokenUsageInfoCache{
			Read:  number("cacheRead"),
			Write: number("cacheWrite"),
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
