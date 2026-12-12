package contractimpl

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"auth/api/contract"
	"auth/internal/core/piagent"
	"auth/model"
	"auth/service/session"
)

func TestSessionMessageListTailFastPathMatchesFullProjection(t *testing.T) {
	db := newCompactionDB(t)

	// Build >600 entries so ListEntriesTail(window=500) exercises the partial
	// tail path with hasOlder == true and leading toolResult boundary alignment.
	for i := range 220 {
		uID := fmt.Sprintf("msg_u_%03d", i)
		aID := fmt.Sprintf("msg_a_%03d", i)
		callID := fmt.Sprintf("call_%03d", i)
		appendMessage(t, db, uID, piagent.UserMessage{Content: piagent.UserText(fmt.Sprintf("question %d", i))})
		appendMessage(t, db, aID, piagent.AssistantMessage{
			Content: piagent.ContentList{
				piagent.TextContent{Text: fmt.Sprintf("answer %d", i)},
				piagent.ToolCall{ID: callID, Name: "shell", Arguments: json.RawMessage(`{"command":"echo ok"}`)},
			},
		})
		appendMessage(t, db, fmt.Sprintf("ent_tr_%03d", i), piagent.ToolResultMessage{
			ToolCallID: callID,
			ToolName:   "shell",
			Content:    piagent.ContentList{piagent.TextContent{Text: fmt.Sprintf("out %d", i)}},
		})
		if err := session.Append(db, "ses_test", session.Entry{
			ID:   fmt.Sprintf("msg_idle_%03d", i),
			Type: "idle",
			Data: map[string]any{"outcome": "succeeded"},
		}); err != nil {
			t.Fatal(err)
		}
	}

	d := Deps{DB: db}
	req := &contract.SessionMessageListRequest{
		SessionID: "ses_test",
		Limit:     "50",
		Order:     "desc",
	}
	resAny, err := d.sessionMessageList(req)
	if err != nil {
		t.Fatalf("sessionMessageList: %v", err)
	}
	fastPage := resAny.(*contract.SessionMessageListResponse).Body

	allRows, err := session.ListEntries(db, "ses_test", "asc", 0)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	fullPage, err := messagePage(projectEntries(allRows), req, 50)
	if err != nil {
		t.Fatalf("messagePage: %v", err)
	}

	fastJSON, _ := json.Marshal(fastPage)
	fullJSON, _ := json.Marshal(fullPage)
	if string(fastJSON) != string(fullJSON) {
		t.Fatalf("fast path page differs from full projection\nfast len=%d cursor=%v\nfull len=%d cursor=%v",
			len(fastPage.Data), fastPage.Cursor.Next, len(fullPage.Data), fullPage.Cursor.Next)
	}

	// Single-message fast path must preserve merged tool output + trailing idle snapshot files.
	if err := session.Append(db, "ses_test", session.Entry{
		ID:   "msg_last_asst",
		Type: "message",
		Data: mustEncodeMsg(t, piagent.AssistantMessage{
			Content: piagent.ContentList{
				piagent.ToolCall{ID: "call_snap", Name: "edit", Arguments: json.RawMessage(`{"path":"a.go"}`)},
			},
		}),
	}); err != nil {
		t.Fatal(err)
	}
	appendMessage(t, db, "ent_tr_snap", piagent.ToolResultMessage{
		ToolCallID: "call_snap",
		ToolName:   "edit",
		Content:    piagent.ContentList{piagent.TextContent{Text: "edited"}},
	})
	if err := session.Append(db, "ses_test", session.Entry{
		ID:   "msg_last_idle",
		Type: "idle",
		Data: map[string]any{"outcome": "succeeded", "files": []string{"a.go"}},
	}); err != nil {
		t.Fatal(err)
	}

	gotAny, err := d.sessionMessageGet(&contract.SessionMessageGetRequest{
		SessionID: "ses_test",
		MessageID: "msg_last_asst",
	})
	if err != nil {
		t.Fatalf("sessionMessageGet: %v", err)
	}
	asst, ok := gotAny.(*contract.SessionMessageGetResponse).Body.Data.Value.(*contract.SessionMessageAssistant)
	if !ok {
		t.Fatalf("got %T, want *SessionMessageAssistant", gotAny)
	}
	if asst.Snapshot == nil || len(asst.Snapshot.Files) != 1 || asst.Snapshot.Files[0] != "a.go" {
		t.Fatalf("expected snapshot files [a.go], got %+v", asst.Snapshot)
	}
}

func TestACPAgentToolSlimPersistenceAndProjection(t *testing.T) {
	oldFile := strings.Repeat("line unchanged\n", 4000) + "target = 1\n"
	newFile := strings.Repeat("line unchanged\n", 4000) + "target = 2\n"
	hugeDuplicateDiffDump := strings.Repeat("- old\n+ new\n", 10_000)

	turn := &streamTurn{
		sessionID: "ses_acp_slim",
		cwd:       "/repo",
		agent:     "build",
		model:     contract.ModelRef{ID: "prv/gemini", ProviderID: "prv"},
	}
	turn.start()
	turn.stream(piagent.AssistantStreamEvent{
		Type: "agent_tool",
		AgentTool: &piagent.AgentToolEvent{
			ID:     "edit_1",
			Name:   "edit_file",
			Title:  "Edit app.go",
			Kind:   "edit",
			Status: "completed",
			Input:  `{"path":"/repo/app.go"}`,
			Diffs:  []piagent.AgentToolDiff{{Path: "/repo/app.go", OldText: oldFile, NewText: newFile}},
			Output: hugeDuplicateDiffDump,
		},
	})
	turn.finishStream()

	encoded, err := piagent.EncodeAgentMessage(piagent.AssistantMessage{
		Content: piagent.ContentList{piagent.TextContent{Text: "done"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	stamped := turn.stamped(finishedPayload(encoded, false), 0)

	// Persisted entry must be compact (< 8 KiB) instead of storing 120KB raw files + 120KB duplicate output.
	if len(stamped) > 8*1024 {
		t.Fatalf("persisted ACP entry too large: %d bytes", len(stamped))
	}
	if strings.Contains(string(stamped), "line unchanged\nline unchanged\nline unchanged\nline unchanged\nline unchanged") {
		t.Fatalf("persisted ACP entry should not store full raw old_text/new_text")
	}

	projected := projectEntriesInDir([]model.SessionEntryModel{{
		ID:      turn.id,
		Type:    "message",
		Data:    string(stamped),
		Created: time.Now().UnixMilli(),
	}}, "/repo")
	if len(projected) != 1 {
		t.Fatalf("projected len = %d, want 1", len(projected))
	}
	msg := projected[0].Value.(*contract.SessionMessageAssistant)
	if len(msg.Content) != 2 {
		t.Fatalf("content len = %d, want 2", len(msg.Content))
	}
	toolPart := msg.Content[1].Value.(contract.SessionMessageAssistantTool)
	completed := toolPart.State.Value.(contract.SessionMessageToolStateCompleted)
	if _, dup := completed.Metadata["output"]; dup {
		t.Fatalf("completed tool must not duplicate output into metadata[output]")
	}
	files, ok := completed.Metadata["files"].Value.([]any)
	if !ok || len(files) != 1 {
		t.Fatalf("expected precomputed metadata.files with 1 diff, got %#v", completed.Metadata["files"])
	}
	diffObj := files[0].(map[string]any)
	if diffObj["additions"] != float64(1) || diffObj["deletions"] != float64(1) {
		t.Fatalf("unexpected diff stats: %+v", diffObj)
	}
}

func TestLegacyHugeToolOutputCappedOnProjection(t *testing.T) {
	hugeChinese := strings.Repeat("日志内容", 50_000) // ~600 KB
	asstData := mustEncodeMsg(t, piagent.AssistantMessage{
		Content: piagent.ContentList{
			piagent.ToolCall{ID: "c_big", Name: "shell", Arguments: json.RawMessage(`{"command":"cat huge"}`)},
		},
	})
	trData := mustEncodeMsg(t, piagent.ToolResultMessage{
		ToolCallID: "c_big",
		ToolName:   "shell",
		Content:    piagent.ContentList{piagent.TextContent{Text: hugeChinese}},
	})
	projected := projectEntries([]model.SessionEntryModel{
		{ID: "msg_1", Type: "message", Data: string(asstData), Created: 1},
		{ID: "ent_2", Type: "message", Data: string(trData), Created: 2},
	})
	toolPart := projected[0].Value.(*contract.SessionMessageAssistant).Content[0].Value.(contract.SessionMessageAssistantTool)
	completed := toolPart.State.Value.(contract.SessionMessageToolStateCompleted)
	text := completed.Content[0].Value.(contract.ToolTextContent).Text
	if len(text) > maxProjectedToolOutputBytes+256 {
		t.Fatalf("projected text too large: %d bytes", len(text))
	}
	if !utf8.ValidString(text) {
		t.Fatalf("projected text broke UTF-8")
	}
}

func mustEncodeMsg(t *testing.T, msg piagent.AgentMessage) json.RawMessage {
	t.Helper()
	raw, err := piagent.EncodeAgentMessage(msg)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
