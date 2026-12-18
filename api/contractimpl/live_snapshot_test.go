package contractimpl

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/service/session"
)

func TestSessionMessageListIncludesLiveStreamTurnSnapshot(t *testing.T) {
	db := newCompactionDB(t)
	appendMessage(t, db, "msg_user_1", piagent.UserMessage{Content: piagent.UserText("fix the bug")})

	runs := newRunRegistry()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := runs.begin("ses_test", nil, cancel, nil, 0)
	defer runs.end("ses_test")

	turn := &streamTurn{
		sessionID: "ses_test",
		cwd:       "/repo",
		agent:     "build",
		model:     contract.ModelRef{ID: "prv/agy", ProviderID: "prv"},
	}
	run.setActiveTurn(turn)
	turn.start()
	liveID := turn.messageID()

	turn.stream(piagent.AssistantStreamEvent{Type: "thinking_start", ContentIndex: 0})
	turn.stream(piagent.AssistantStreamEvent{Type: "thinking_delta", ContentIndex: 0, Delta: "Checking logs"})
	turn.stream(piagent.AssistantStreamEvent{Type: "thinking_end", ContentIndex: 0, Content: "Checking logs"})
	turn.stream(piagent.AssistantStreamEvent{
		Type: "agent_tool",
		AgentTool: &piagent.AgentToolEvent{
			ID:     "t1",
			Name:   "bash",
			Title:  "Run tests",
			Kind:   "execute",
			Status: "running",
			Input:  `{"command":"go test ./..."}`,
		},
	})
	turn.stream(piagent.AssistantStreamEvent{
		Type: "agent_tool",
		AgentTool: &piagent.AgentToolEvent{
			ID:     "t1",
			Name:   "bash",
			Title:  "Run tests",
			Kind:   "execute",
			Status: "completed",
			Output: "PASS",
		},
	})
	turn.stream(piagent.AssistantStreamEvent{
		Type: "agent_tool",
		AgentTool: &piagent.AgentToolEvent{
			ID:     "t2",
			Name:   "read",
			Title:  "Read main.go",
			Kind:   "read",
			Status: "running",
			Input:  `{"path":"main.go"}`,
			Output: "reading...",
		},
	})
	turn.stream(piagent.AssistantStreamEvent{Type: "text_start", ContentIndex: 1})
	turn.stream(piagent.AssistantStreamEvent{Type: "text_delta", ContentIndex: 1, Delta: "Working on "})

	d := Deps{DB: db, Runs: runs}
	listAny, err := d.sessionMessageList(&contract.SessionMessageListRequest{
		SessionID: "ses_test",
		Limit:     "20",
		Order:     "desc",
	})
	if err != nil {
		t.Fatalf("sessionMessageList: %v", err)
	}
	page := listAny.(*contract.SessionMessageListResponse).Body
	if len(page.Data) != 2 {
		t.Fatalf("expected 2 messages (live assistant + user), got %d", len(page.Data))
	}
	asst, ok := page.Data[0].Value.(*contract.SessionMessageAssistant)
	if !ok {
		t.Fatalf("expected newest item to be *SessionMessageAssistant, got %T", page.Data[0].Value)
	}
	if string(asst.ID) != liveID {
		t.Fatalf("assistant ID = %q, want %q", asst.ID, liveID)
	}
	if asst.Time.Completed != nil {
		t.Fatalf("in-flight snapshot must have Time.Completed == nil, got %v", *asst.Time.Completed)
	}
	if asst.Time.FirstToken == nil {
		t.Fatalf("expected Time.FirstToken to be set on in-flight snapshot")
	}
	if len(asst.Content) != 4 {
		t.Fatalf("expected 4 ordered content blocks, got %d", len(asst.Content))
	}
	if r, ok := asst.Content[0].Value.(contract.SessionMessageAssistantReasoning); !ok || r.Text != "Checking logs" || r.Time == nil || r.Time.Completed == nil {
		t.Fatalf("unexpected reasoning block: %#v", asst.Content[0].Value)
	}
	if tool1, ok := asst.Content[1].Value.(contract.SessionMessageAssistantTool); !ok || tool1.ID != "acp_t1" {
		t.Fatalf("unexpected first tool block: %#v", asst.Content[1].Value)
	} else if _, ok := tool1.State.Value.(contract.SessionMessageToolStateCompleted); !ok {
		t.Fatalf("expected first tool to be completed, got %T", tool1.State.Value)
	}
	if tool2, ok := asst.Content[2].Value.(contract.SessionMessageAssistantTool); !ok || tool2.ID != "acp_t2" {
		t.Fatalf("unexpected second tool block: %#v", asst.Content[2].Value)
	} else if _, ok := tool2.State.Value.(contract.SessionMessageToolStateRunning); !ok {
		t.Fatalf("expected second tool to be running, got %T", tool2.State.Value)
	}
	if txt, ok := asst.Content[3].Value.(contract.SessionMessageAssistantText); !ok || txt.Text != "Working on " {
		t.Fatalf("unexpected text block: %#v", asst.Content[3].Value)
	}

	// sessionMessageGet should also serve the live snapshot before persistence.
	getAny, err := d.sessionMessageGet(&contract.SessionMessageGetRequest{
		SessionID: "ses_test",
		MessageID: contract.SessionMessageID(liveID),
	})
	if err != nil {
		t.Fatalf("sessionMessageGet live: %v", err)
	}
	gotAsst, ok := getAny.(*contract.SessionMessageGetResponse).Body.Data.Value.(*contract.SessionMessageAssistant)
	if !ok || string(gotAsst.ID) != liveID {
		t.Fatalf("unexpected sessionMessageGet live response: %#v", getAny)
	}

	// Once persisted and marked appended, the DB row wins with no duplicate.
	encoded, err := piagent.EncodeAgentMessage(piagent.AssistantMessage{
		Content:    piagent.ContentList{piagent.TextContent{Text: "Working on it - done"}},
		Model:      "prv/agy",
		Provider:   "prv",
		StopReason: piagent.StopStop,
		Timestamp:  time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("encode assistant: %v", err)
	}
	if err := session.Append(db, "ses_test", session.Entry{
		ID:      liveID,
		Type:    "message",
		Data:    turn.stamped(finishedPayload(encoded, false), 0),
		Created: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	turn.markAppended()

	afterAny, err := d.sessionMessageList(&contract.SessionMessageListRequest{
		SessionID: "ses_test",
		Limit:     "20",
		Order:     "desc",
	})
	if err != nil {
		t.Fatalf("sessionMessageList after persist: %v", err)
	}
	afterPage := afterAny.(*contract.SessionMessageListResponse).Body
	if len(afterPage.Data) != 2 {
		t.Fatalf("expected 2 messages after persist (no duplicate), got %d", len(afterPage.Data))
	}
	finalAsst, ok := afterPage.Data[0].Value.(*contract.SessionMessageAssistant)
	if !ok || finalAsst.Time.Completed == nil {
		t.Fatalf("expected persisted completed assistant, got %#v", afterPage.Data[0].Value)
	}
}

func TestStreamTurnSnapshotConcurrentRace(t *testing.T) {
	turn := &streamTurn{
		sessionID: "ses_race",
		cwd:       "/repo",
		agent:     "build",
		model:     contract.ModelRef{ID: "prv/model", ProviderID: "prv"},
	}
	turn.start()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		turn.stream(piagent.AssistantStreamEvent{Type: "text_start", ContentIndex: 0})
		for i := range 50 {
			turn.stream(piagent.AssistantStreamEvent{Type: "text_delta", ContentIndex: 0, Delta: "x"})
			turn.stream(piagent.AssistantStreamEvent{
				Type:         "toolcall_end",
				ContentIndex: 1,
				ToolCall:     &piagent.ToolCall{ID: "call_1", Name: "read", Arguments: json.RawMessage(`{"path":"a.go"}`)},
			})
			turn.recordToolProgress("call_1", map[string]any{"step": i})
		}
		turn.recordToolResult("call_1", false, "", "", map[string]any{"ok": true}, []map[string]any{{"type": "text", "text": "ok"}})
		turn.stream(piagent.AssistantStreamEvent{Type: "text_end", ContentIndex: 0, Content: "done"})
	}()
	go func() {
		defer wg.Done()
		for range 80 {
			snap := turn.snapshot()
			if snap == nil {
				t.Errorf("expected non-nil snapshot while active")
				return
			}
			_ = snap.Content
		}
	}()
	wg.Wait()
}
