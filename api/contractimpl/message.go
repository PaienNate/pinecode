package contractimpl

import (
	"strings"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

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
			return nil, humaNotFound(fmt.Sprintf("session not found: %s", sessionID))
		}
		return nil, err
	}

	limit := defaultMessagePage
	if parsed, convErr := strconv.Atoi(req.Limit); convErr == nil && parsed > 0 {
		limit = parsed
	}

	rows, err := session.ListEntries(rdb, sessionID, req.Order, limit)
	if err != nil {
		return nil, err
	}

	out := &contract.SessionMessageListResponse{}
	out.Body = contract.SessionMessagesResponse{
		Data:   projectEntries(rows),
		Cursor: contract.SessionMessagesResponseCursor{},
	}
	return out, nil
}

// projectEntries turns stored entries into contract messages.
func projectEntries(rows []model.SessionEntryModel) []contract.SessionMessageInfo {
	out := make([]contract.SessionMessageInfo, 0, len(rows))
	tools := map[string]toolRef{}

	for _, row := range rows {
		var payload map[string]any
		if row.Data != "" {
			_ = json.Unmarshal([]byte(row.Data), &payload)
		}

		switch row.Type {
		case "message":
			projectMessage(payload, row, &out, tools)
		case "bash_execution", "bashExecution":
			projectBashExecution(payload, row, &out)
		case "compaction", "compaction_summary":
			projectCompaction(payload, row, &out)
		}
	}
	return out
}

// projectMessage handles the role-tagged entries: user, assistant and tool result.
func projectMessage(payload map[string]any, row model.SessionEntryModel, out *[]contract.SessionMessageInfo, tools map[string]toolRef) {
	role, _ := payload["role"].(string)
	created := createdAt(payload, row)

	switch role {
	case "user":
		*out = append(*out, contract.SessionMessageUser{
			ID:   messageID(row.ID),
			Type: "user",
			Text: flattenText(payload["content"]),
			Time: contract.SessionMessageUserTime{Created: created},
		})

	case "assistant":
		// Every turn runs on the one agent this server offers, so an entry that
		// does not name one still resolves in the UI.
		agent := stringOf(payload["agent"])
		if agent == "" {
			agent = string(defaultAgent().ID)
		}

		message := &contract.SessionMessageAssistant{
			ID:      messageID(row.ID),
			Type:    "assistant",
			Model:   modelFromPayload(payload),
			Agent:   contract.AgentID(agent),
			Content: []any{},
			Time:    contract.SessionMessageAssistantTime{Created: created},
		}
		messageIndex := len(*out)
		*out = append(*out, message)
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
			message.Content = append(message.Content, contract.SessionMessageAssistantText{Type: "text", Text: text})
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
			message.Content = append(message.Content, contract.SessionMessageAssistantText{
				Type: "text",
				Text: stringOf(part["text"]),
			})
		case "thinking", "reasoning":
			text := stringOf(part["thinking"])
			if text == "" {
				text = stringOf(part["text"])
			}
			message.Content = append(message.Content, contract.SessionMessageAssistantReasoning{
				Type: "reasoning",
				Text: text,
			})
		case "toolCall", "tool_call", "tool":
			id := stringOf(part["id"])
			if id == "" {
				id = stringOf(part["toolCallId"])
			}
			name := stringOf(part["name"])
			tool := contract.SessionMessageAssistantTool{
				Type:  "tool",
				ID:    id,
				Name:  name,
				State: map[string]any{"status": "running", "input": part["arguments"]},
				Time:  contract.SessionMessageAssistantToolTime{Created: float64(row.Created)},
			}
			message.Content = append(message.Content, tool)
			tools[id] = toolRef{message: messageIndex, part: len(message.Content) - 1}
		}
	}
}

// applyToolResult attaches a tool's output to the part that called it.
func applyToolResult(out []contract.SessionMessageInfo, ref toolRef, payload map[string]any, created float64) {
	if ref.message >= len(out) {
		return
	}
	message, ok := out[ref.message].(*contract.SessionMessageAssistant)
	if !ok || ref.part >= len(message.Content) {
		return
	}
	tool, ok := message.Content[ref.part].(contract.SessionMessageAssistantTool)
	if !ok {
		return
	}

	status := "completed"
	if isError, _ := payload["isError"].(bool); isError {
		status = "failed"
	}
	tool.State = map[string]any{
		"status": status,
		"output": flattenText(payload["content"]),
	}
	tool.Executed = boolPtr(true)
	tool.Time.Completed = &created
	message.Content[ref.part] = tool
}

// projectBashExecution renders a shell run as the contract's shell message.
func projectBashExecution(payload map[string]any, row model.SessionEntryModel, out *[]contract.SessionMessageInfo) {
	output := stringOf(payload["output"])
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
		ShellID: contract.ShellID(row.ID),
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
	*out = append(*out, message)
}

// projectCompaction renders a compaction marker so the UI can show where the
// transcript was summarised.
func projectCompaction(payload map[string]any, row model.SessionEntryModel, out *[]contract.SessionMessageInfo) {
	// SessionMessageCompaction is a union in the contract, so the value is built
	// as plain JSON rather than a generated struct.
	*out = append(*out, map[string]any{
		"id":      row.ID,
		"type":    "compaction",
		"summary": stringOf(payload["summary"]),
		"time":    map[string]any{"created": float64(row.Created)},
	})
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
