package contractimpl

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"auth/api/contract"
	"auth/internal/core/piagent"
	"auth/internal/workspace/tooling"
)

// streamTurn publishes one assistant message while it is being produced.
//
// The client builds its row from `session.step.started` and then appends to that
// row by id, so every event of a turn has to name the same assistantMessageID.
// Without these events the reply exists only in the log: the client never learns
// the message id, and the answer reaches the reader only on the next transcript
// read.
// storedAgentTool is one tool call executed internally by an external agent
// provider (such as an ACP agent) during a step. Persisted under the assistant
// entry's "agentTools" key so reload renders the same tool cards without
// feeding fake ToolCalls back into piagent's replay.
const (
	// maxStoredAgentToolOutputBytes bounds ACP tool text persisted in SQLite so
	// noisy agent commands cannot bloat session_entry rows to multiple megabytes.
	maxStoredAgentToolOutputBytes = 64 * 1024
	// maxRedundantDiffOutputBytes is the threshold above which an ACP edit's
	// redundant plain-text output dump is dropped once structured Files diffs
	// have been captured.
	maxRedundantDiffOutputBytes = 4 * 1024
)

type storedAgentTool struct {
	ID        string                  `json:"id"`
	Name      string                  `json:"name"`
	RawName   string                  `json:"rawName,omitempty"`
	Title     string                  `json:"title,omitempty"`
	Kind      string                  `json:"kind,omitempty"`
	Status    string                  `json:"status"`
	Input     map[string]any          `json:"input,omitempty"`
	Locations []string                `json:"locations,omitempty"`
	Diffs     []piagent.AgentToolDiff `json:"diffs,omitempty"`
	Files     []map[string]any        `json:"files,omitempty"`
	Output    string                  `json:"output,omitempty"`
	Created   int64                   `json:"created,omitempty"`
	Completed int64                   `json:"completed,omitempty"`
	ended     bool
}

func capToolOutputUTF8(text string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	cut := tooling.SafeUTF8Prefix(text, limit)
	return strings.TrimRight(text[:cut], "\r\n") +
		fmt.Sprintf("\n\n[output truncated: showing first %d of %d bytes]", cut, len(text))
}

type streamTurn struct {
	sessionID string
	cwd       string
	agent     contract.AgentID
	model     contract.ModelRef
	id        string
	// appended records that this turn stored a message row. A turn the reader
	// stopped before the provider finished one has none, and the row the client
	// already shows has to be backed by an entry or it vanishes on reload.
	appended bool
	// started is when the request was dispatched, before any waiting for output.
	started int64
	// firstToken is when the provider produced its first output token, which is
	// what the client counts a step's token rate from. streamed is the response
	// body boundary, independent of how long the tools it asked for then run.
	firstToken     int64
	firstTokenSet  bool
	toolInputs     map[string]bool
	streamed       int64
	reasoningTimes map[int][2]int64
	agentTools     []*storedAgentTool
	agentToolByID  map[string]*storedAgentTool
}

// start mints the message id and tells the client to create the row.
func (t *streamTurn) start() {
	t.firstTokenSet, t.firstToken, t.streamed = false, 0, 0
	t.toolInputs = make(map[string]bool)
	t.reasoningTimes = make(map[int][2]int64)
	t.agentTools = nil
	t.agentToolByID = make(map[string]*storedAgentTool)
	t.id = newMessageID()
	t.appended = false
	t.started = time.Now().UnixMilli()
	contract.PublishTypedEvent("session.step.started", map[string]any{
		"sessionID":          t.sessionID,
		"assistantMessageID": t.id,
		"agent":              t.agent,
		"model":              t.model,
		"started":            t.started,
	})
}

// publish sends one event about this turn's message.
func (t *streamTurn) publish(eventType string, data map[string]any) {
	data["sessionID"] = t.sessionID
	data["assistantMessageID"] = t.id
	contract.PublishTypedEvent(eventType, data)
}

// stream maps one delta of the model response onto the events the client reads.
//
// The agent reports a response in the model's own vocabulary (text_start,
// thinking_delta, toolcall_end); the client knows the session vocabulary
// (session.text.*, session.reasoning.*, session.tool.*). This is the one place
// that translates between them.
func (t *streamTurn) stream(event piagent.AssistantStreamEvent) {
	if t.id == "" {
		return
	}

	switch event.Type {
	// Every kind of output starts the clock: the wait for it is time to first
	// token and must not be divided into the rate.
	case "text_start", "text_delta", "thinking_start", "thinking_delta",
		"toolcall_start", "toolcall_delta", "toolcall_end", "agent_tool":
		t.markOutput()
	}

	switch event.Type {
	case "text_start":
		t.publish("session.text.started", map[string]any{"ordinal": event.ContentIndex})
	case "text_delta":
		t.publish("session.text.delta", map[string]any{"ordinal": event.ContentIndex, "delta": event.Delta})
	case "text_end":
		t.publish("session.text.ended", map[string]any{"ordinal": event.ContentIndex, "text": event.Content})

	case "thinking_start":
		if t.reasoningTimes == nil {
			t.reasoningTimes = make(map[int][2]int64)
		}
		t.reasoningTimes[event.ContentIndex] = [2]int64{time.Now().UnixMilli(), 0}
		t.publish("session.reasoning.started", map[string]any{"ordinal": event.ContentIndex})
	case "thinking_delta":
		t.publish("session.reasoning.delta", map[string]any{"ordinal": event.ContentIndex, "delta": event.Delta})
	case "thinking_end":
		if t.reasoningTimes != nil {
			if span, ok := t.reasoningTimes[event.ContentIndex]; ok {
				span[1] = time.Now().UnixMilli()
				t.reasoningTimes[event.ContentIndex] = span
			}
		}
		t.publish("session.reasoning.ended", map[string]any{"ordinal": event.ContentIndex, "text": event.Content})

	case "toolcall_start", "toolcall_delta", "toolcall_end":
		call := toolCallOf(event)
		if call == nil || call.ID == "" {
			return
		}
		if !t.toolInputs[call.ID] {
			if call.Name == "" {
				return
			}
			t.toolInputs[call.ID] = true
			t.publish("session.tool.input.started", map[string]any{"id": call.ID, "name": call.Name})
		}
		switch event.Type {
		case "toolcall_start":
			return
		case "toolcall_delta":
			t.publish("session.tool.input.delta", map[string]any{"id": call.ID, "delta": event.Delta})
			return
		}
		// The arguments are partial JSON until the call ends, so the client
		// renders the streamed text and only parses the whole input here.
		t.publish("session.tool.input.ended", map[string]any{"id": call.ID, "text": string(call.Arguments)})
		t.publish("session.tool.called", map[string]any{
			"id":       call.ID,
			"input":    objectOf(call.Arguments),
			"executed": true,
		})

	case "agent_tool":
		if event.AgentTool != nil {
			t.streamAgentTool(*event.AgentTool)
		}
	}
}

func (t *streamTurn) streamAgentTool(ev piagent.AgentToolEvent) {
	id := acpToolID(ev.ID)
	if id == "" {
		return
	}
	if t.agentToolByID == nil {
		t.agentToolByID = make(map[string]*storedAgentTool)
	}
	now := time.Now().UnixMilli()
	rawInputMap := map[string]any{}
	if strings.TrimSpace(ev.Input) != "" {
		if parsed, ok := objectOf(json.RawMessage(ev.Input)).(map[string]any); ok {
			rawInputMap = parsed
		}
	}
	cleanTitle := acpSingleLine(ev.Title, 200)

	row, exists := t.agentToolByID[id]
	var projected acpProjectedTool
	if !exists {
		projected = acpProjectToolEx(acpToolSource{
			RawName:   ev.Name,
			Title:     ev.Title,
			Kind:      ev.Kind,
			CWD:       t.cwd,
			Input:     rawInputMap,
			Locations: ev.Locations,
			Diffs:     ev.Diffs,
			Output:    ev.Output,
		})
		row = &storedAgentTool{
			ID:        id,
			Name:      projected.Name,
			RawName:   strings.TrimSpace(ev.Name),
			Title:     cleanTitle,
			Kind:      strings.TrimSpace(ev.Kind),
			Status:    "running",
			Input:     projected.Input,
			Locations: append([]string(nil), ev.Locations...),
			Diffs:     append([]piagent.AgentToolDiff(nil), ev.Diffs...),
			Created:   now,
		}
		t.agentToolByID[id] = row
		t.agentTools = append(t.agentTools, row)

		rawInput, _ := json.Marshal(projected.Input)
		t.publish("session.tool.input.started", map[string]any{"id": id, "name": projected.Name})
		t.publish("session.tool.input.ended", map[string]any{"id": id, "text": string(rawInput)})
		t.publish("session.tool.called", map[string]any{
			"id":       id,
			"input":    projected.Input,
			"executed": true,
		})
	} else {
		if row.ended {
			return
		}
		if strings.TrimSpace(ev.Name) != "" {
			row.RawName = strings.TrimSpace(ev.Name)
		}
		if cleanTitle != "" {
			row.Title = cleanTitle
		}
		if strings.TrimSpace(ev.Kind) != "" {
			row.Kind = strings.TrimSpace(ev.Kind)
		}
		if len(ev.Locations) > 0 {
			row.Locations = append([]string(nil), ev.Locations...)
		}
		if len(ev.Diffs) > 0 {
			row.Diffs = append([]piagent.AgentToolDiff(nil), ev.Diffs...)
		}
		inputForProjection := rawInputMap
		if len(inputForProjection) == 0 {
			inputForProjection = row.Input
		}
		projected = acpProjectToolEx(acpToolSource{
			RawName:   row.RawName,
			Title:     row.Title,
			Kind:      row.Kind,
			Fallback:  row.Name,
			CWD:       t.cwd,
			Input:     inputForProjection,
			Locations: row.Locations,
			Diffs:     row.Diffs,
			Output:    ev.Output,
		})
		prevName := row.Name
		prevInputJSON, _ := json.Marshal(row.Input)
		nextInputJSON, _ := json.Marshal(projected.Input)
		row.Name = projected.Name
		row.Input = projected.Input
		if prevName != projected.Name {
			t.publish("session.tool.input.started", map[string]any{"id": id, "name": projected.Name})
			t.publish("session.tool.input.ended", map[string]any{"id": id, "text": string(nextInputJSON)})
			t.publish("session.tool.called", map[string]any{
				"id":       id,
				"input":    projected.Input,
				"executed": true,
			})
		} else if string(prevInputJSON) != string(nextInputJSON) {
			t.publish("session.tool.called", map[string]any{
				"id":       id,
				"input":    projected.Input,
				"executed": true,
			})
		}
	}
	if ev.Output != "" {
		row.Output = capToolOutputUTF8(ev.Output, maxStoredAgentToolOutputBytes)
	}
	if files, ok := projected.Metadata["files"].([]map[string]any); ok && len(files) > 0 {
		row.Files = files
	}

	meta := map[string]any{
		"acp":   true,
		"title": row.Title,
		"kind":  row.Kind,
	}
	for k, v := range projected.Metadata {
		meta[k] = v
	}

	switch strings.ToLower(strings.TrimSpace(ev.Status)) {
	case "completed":
		row.Status = "completed"
		row.Completed = now
		row.ended = true
		if len(row.Files) > 0 {
			// Compact unified diffs are already stored in row.Files; drop the
			// raw full-file old_text/new_text blobs and any redundant diff dump.
			row.Diffs = nil
			if len(row.Output) > maxRedundantDiffOutputBytes {
				row.Output = ""
			}
		}
		outText := row.Output
		if strings.TrimSpace(outText) == "" {
			outText = "(no output)"
		}
		t.publish("session.tool.success", map[string]any{
			"id":       id,
			"metadata": meta,
			"content":  []map[string]any{{"type": "text", "text": outText}},
			"executed": true,
		})
	case "failed", "cancelled":
		status := strings.ToLower(strings.TrimSpace(ev.Status))
		row.Status = status
		row.Completed = now
		row.ended = true
		if len(row.Files) > 0 {
			row.Diffs = nil
		}
		errType := "tool.execution"
		errMsg := strings.TrimSpace(row.Output)
		if status == "cancelled" {
			errType = "aborted"
			if errMsg == "" {
				errMsg = "Tool cancelled"
			}
		} else if errMsg == "" {
			errMsg = "Tool failed"
		}
		t.publish("session.tool.failed", map[string]any{
			"id":       id,
			"error":    map[string]any{"type": errType, "message": errMsg},
			"metadata": meta,
			"executed": true,
		})
	default:
		if row.Output != "" {
			meta["output"] = row.Output
		}
		if exists {
			t.publish("session.tool.progress", map[string]any{
				"id":       id,
				"metadata": meta,
			})
		}
	}
}

// hasOpenAgentTools reports whether any ACP agent tool in this turn is still
// running (not yet settled as completed/failed/cancelled).
func (t *streamTurn) hasOpenAgentTools() bool {
	for _, row := range t.agentTools {
		if !row.ended {
			return true
		}
	}
	return false
}

// closeOpenAgentTools settles any ACP agent tools that were still running when
// the step finished or was aborted so their cards never spin indefinitely.
func (t *streamTurn) closeOpenAgentTools(aborted bool) {
	if len(t.agentTools) == 0 {
		return
	}
	now := time.Now().UnixMilli()
	for _, row := range t.agentTools {
		if row.ended {
			continue
		}
		row.ended = true
		row.Completed = now
		if len(row.Files) > 0 {
			row.Diffs = nil
		}
		meta := map[string]any{
			"acp":   true,
			"title": row.Title,
			"kind":  row.Kind,
		}
		if len(row.Files) > 0 {
			meta["files"] = row.Files
		}
		if aborted {
			row.Status = "cancelled"
			errMsg := strings.TrimSpace(row.Output)
			if errMsg == "" {
				errMsg = "Step interrupted"
			}
			t.publish("session.tool.failed", map[string]any{
				"id":       row.ID,
				"error":    map[string]any{"type": "aborted", "message": errMsg},
				"metadata": meta,
				"executed": true,
			})
			continue
		}
		row.Status = "completed"
		outText := row.Output
		if strings.TrimSpace(outText) == "" {
			outText = "(no output)"
		}
		t.publish("session.tool.success", map[string]any{
			"id":       row.ID,
			"metadata": meta,
			"content":  []map[string]any{{"type": "text", "text": outText}},
			"executed": true,
		})
	}
}

// markOutput records the first token once per message.
func (t *streamTurn) markOutput() {
	if t.firstTokenSet {
		return
	}
	t.firstTokenSet = true
	t.firstToken = time.Now().UnixMilli()
	t.publish("session.step.first-token", map[string]any{})
}

func (t *streamTurn) finishStream() {
	if !t.firstTokenSet {
		return
	}
	t.streamed = time.Now().UnixMilli()
	t.publish("session.step.streamed", map[string]any{})
}

// end settles the step after tools have finished.
func (t *streamTurn) end(message piagent.AgentMessage) {
	assistant, ok := assistantOf(message)
	if !ok || t.id == "" {
		return
	}

	if assistant.StopReason == piagent.StopError || assistant.StopReason == piagent.StopAborted {
		failure := structuredFailure(assistant.ErrorMessage)
		if assistant.StopReason == piagent.StopAborted {
			failure = contract.SessionStructuredError{Type: "aborted", Message: "Step interrupted"}
		}
		t.publish("session.step.failed", map[string]any{"error": failure})
		return
	}
	t.publish("session.step.ended", map[string]any{
		"finish":    contractFinish(assistant.StopReason),
		"rawFinish": assistant.RawStopReason,
		"tokens":    tokensOf(assistant.Usage),
		"cost":      stepCostUSD(assistant.Model, assistant.Usage),
	})
}

// contractFinish maps pi's stop reason onto the finish the client accepts.
//
// The two vocabularies are not the same: pi says "toolUse", the client says
// "tool-calls", and pi has two reasons the client has none for — "pending" (a
// response still streaming) and "aborted" (a Stop). Sending them through
// unchanged leaves a row the client cannot settle, so an aborted turn reads as
// one that never finished.
func contractFinish(reason piagent.StopReason) string {
	switch reason {
	case piagent.StopStop:
		return "stop"
	case piagent.StopLength:
		return "length"
	case piagent.StopToolUse:
		return "tool-calls"
	case piagent.StopError, piagent.StopAborted:
		return "error"
	default:
		return "unknown"
	}
}

// finishedPayload rewrites the stop reason of a stored message into the
// client's vocabulary, and records why a stopped turn ended.
//
// The entry is what a reload reads, so the mapping has to happen here rather
// than only on the event that streamed it: a row stored as "aborted" would come
// back as a turn that never completed.
func finishedPayload(encoded []byte, aborted bool) json.RawMessage {
	var payload map[string]any
	if err := json.Unmarshal(encoded, &payload); err != nil {
		return json.RawMessage(encoded)
	}

	reason := piagent.StopReason(stringOf(payload["stopReason"]))
	payload["stopReason"] = contractFinish(reason)

	if aborted {
		// The client renders the transcript from this, and a stop is not a
		// failure the reader caused by anything but stopping.
		payload["error"] = map[string]any{"type": "aborted", "message": "Step interrupted"}
	}

	out, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage(encoded)
	}

	return json.RawMessage(out)
}

// emptyPending reports a placeholder the cancelled stream left behind: a
// message pi opened and never filled. Storing it would give the turn a row with
// no content beside the abort record the agent already wrote.
func emptyPending(message piagent.AgentMessage) bool {
	assistant, ok := assistantOf(message)
	if !ok || assistant.StopReason != piagent.StopPending {
		return false
	}

	for _, part := range assistant.Content {
		switch typed := part.(type) {
		case piagent.TextContent:
			if strings.TrimSpace(typed.Text) != "" {
				return false
			}
		case piagent.ToolCall:
			return false
		}
	}

	return true
}

// stamped adds stream timing, normalized model metadata, agent, and step cost
// to the stored assistant message so reload renders identically to live SSE.
func (t *streamTurn) stamped(encoded []byte, cost float64) json.RawMessage {
	var payload map[string]any
	if err := json.Unmarshal(encoded, &payload); err != nil {
		return json.RawMessage(encoded)
	}
	// The agent stamps a message when it finishes it. The dispatch time is the
	// one a turn is measured from, and it is also what the first-token wait is
	// counted against, so it replaces the agent's stamp.
	if t.started > 0 {
		payload["started"] = t.started
	}
	if t.firstToken > 0 {
		payload["firstToken"] = t.firstToken
	}
	if t.streamed > 0 {
		payload["streamed"] = t.streamed
	}
	if t.agent != "" {
		payload["agent"] = string(t.agent)
	}
	if t.model.ID != "" || t.model.ProviderID != "" {
		payload["model"] = t.model.ID
		payload["provider"] = string(t.model.ProviderID)
		if t.model.Variant != nil && *t.model.Variant != "" {
			payload["variant"] = *t.model.Variant
		}
	}
	if cost > 0 {
		payload["cost"] = cost
	}
	if len(t.reasoningTimes) > 0 {
		if parts, ok := payload["content"].([]any); ok {
			for idx, raw := range parts {
				part, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				kind := stringOf(part["type"])
				if kind != "thinking" && kind != "reasoning" {
					continue
				}
				if span, ok := t.reasoningTimes[idx]; ok && span[0] > 0 {
					stamp := map[string]any{"created": span[0]}
					if span[1] > 0 {
						stamp["completed"] = span[1]
					}
					part["time"] = stamp
				}
			}
		}
	}
	if len(t.agentTools) > 0 {
		payload["agentTools"] = t.agentTools
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage(encoded)
	}

	return json.RawMessage(out)
}

// toolCallOf finds the call a stream event belongs to.
//
// Only the end event carries the call itself; the start and delta events name
// their block by index, so the call is read from the partial message there.
func toolCallOf(event piagent.AssistantStreamEvent) *piagent.ToolCall {
	if event.ToolCall != nil {
		return event.ToolCall
	}
	if event.Partial == nil || event.ContentIndex < 0 || event.ContentIndex >= len(event.Partial.Content) {
		return nil
	}
	switch block := event.Partial.Content[event.ContentIndex].(type) {
	case piagent.ToolCall:
		return &block
	case *piagent.ToolCall:
		return block
	}

	return nil
}

// assistantOf reads the assistant part of a finished message.
func assistantOf(message piagent.AgentMessage) (piagent.AssistantMessage, bool) {
	switch value := message.(type) {
	case piagent.AssistantMessage:
		return value, true
	case *piagent.AssistantMessage:
		return *value, true
	}

	return piagent.AssistantMessage{}, false
}

// objectOf reads tool arguments as the record the client renders. Arguments the
// model sent as something other than an object stay readable text.
func objectOf(raw json.RawMessage) any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err == nil && record != nil {
		return record
	}

	return map[string]any{"value": string(raw)}
}

// objectOfAny is objectOf for arguments that may already be decoded, which is
// how they arrive from a stored entry.
func objectOfAny(value any) any {
	switch typed := value.(type) {
	case nil:
		return map[string]any{}
	case map[string]any:
		return typed
	case string:
		return objectOf(json.RawMessage(typed))
	case json.RawMessage:
		return objectOf(typed)
	}

	return map[string]any{}
}

// tokensOf converts the agent's usage into the client's token shape.
// toolContentOf reads a finished tool's output as the content blocks the client
// renders. A result that is already a content list keeps its blocks; anything
// else is shown as text so the reader still sees what the tool produced.
func toolContentOf(raw json.RawMessage) []map[string]any {
	if len(raw) == 0 {
		return []map[string]any{}
	}

	var wrapper struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil && len(wrapper.Content) > 0 {
		normalized := make([]map[string]any, 0, len(wrapper.Content))
		for _, block := range wrapper.Content {
			if stringOf(block["type"]) == "image" {
				data := stringOf(block["data"])
				mimeType := stringOf(block["mimeType"])
				if mimeType == "" {
					mimeType = stringOf(block["mime"])
				}
				if data != "" && mimeType != "" {
					fileBlock := map[string]any{
						"type": "file",
						"mime": mimeType,
						"uri":  "data:" + mimeType + ";base64," + data,
					}
					if name := stringOf(block["name"]); name != "" {
						fileBlock["name"] = name
					}
					normalized = append(normalized, fileBlock)
					continue
				}
			}
			normalized = append(normalized, block)
		}
		return normalized
	}

	return []map[string]any{{"type": "text", "text": string(raw)}}
}

// disjointUsage splits provider-reported total input/output counters into
// disjoint OpenCode TokenUsage.Info buckets:
//   - input = non-cached input (excludes cacheRead + cacheWrite)
//   - output = visible output (excludes reasoning)
//   - reasoning = reasoning/thought tokens
//   - cacheRead / cacheWrite = prompt cache tokens
func disjointUsage(usage piagent.Usage) (input, output, reasoning, cacheRead, cacheWrite int) {
	if usage.Reasoning != nil && *usage.Reasoning > 0 {
		reasoning = *usage.Reasoning
	}
	cacheRead = max(0, usage.CacheRead)
	cacheWrite = max(0, usage.CacheWrite)
	input = max(0, usage.Input-cacheRead-cacheWrite)
	output = max(0, usage.Output-reasoning)
	return input, output, reasoning, cacheRead, cacheWrite
}

func tokensOf(usage piagent.Usage) map[string]any {
	input, output, reasoning, cacheRead, cacheWrite := disjointUsage(usage)
	return map[string]any{
		"input":     input,
		"output":    output,
		"reasoning": reasoning,
		"cache":     map[string]any{"read": cacheRead, "write": cacheWrite},
	}
}

// mapOfAny reads a value the session log stored loosely as a JSON object. A part
// whose arguments were never an object reads as none rather than a panic.
func mapOfAny(value any) map[string]any {
	if m, ok := objectOfAny(value).(map[string]any); ok {
		return m
	}

	return map[string]any{}
}

// jsonValues wraps a loose map for the contract's open records, whose values are
// the named JSONValue the generator needs to publish an index signature.
func jsonValues(in map[string]any) map[string]contract.JSONValue {
	if in == nil {
		return nil
	}
	out := make(map[string]contract.JSONValue, len(in))
	for key, value := range in {
		out[key] = contract.JSONValue{Value: value}
	}

	return out
}

// toolResultDetails extracts the `details` map from a serialized
// piagent.AgentToolResult (or returns the top-level map if already flat).
func toolResultDetails(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var wrapper struct {
		Details map[string]any `json:"details"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil && wrapper.Details != nil {
		return wrapper.Details
	}
	if flat, ok := objectOf(raw).(map[string]any); ok {
		if _, hasContent := flat["content"]; !hasContent {
			return flat
		}
	}
	return map[string]any{}
}

// isAbortedToolError classifies cancellation, user stop, permission denial, and
// dismissed question prompts as "aborted" instead of generic execution errors.
func isAbortedToolError(message string, metadata map[string]contract.JSONValue) bool {
	if metadata != nil {
		if v, ok := metadata["interrupted"]; ok {
			if b, ok := v.Value.(bool); ok && b {
				return true
			}
		}
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	return strings.Contains(lower, "operation aborted") ||
		strings.Contains(lower, "command cancelled") ||
		strings.Contains(lower, "context canceled") ||
		strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "rejected permission") ||
		strings.Contains(lower, "question cancelled") ||
		strings.Contains(lower, "user dismissed")
}
