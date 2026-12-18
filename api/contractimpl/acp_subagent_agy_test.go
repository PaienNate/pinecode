package contractimpl

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"
)

func writeAgyTranscript(t *testing.T, root, convID string, lines []string) string {
	t.Helper()
	dir := filepath.Join(root, convID, ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir transcript dir: %v", err)
	}
	p := filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	return p
}

func TestResolveAndProjectAgySubagentTranscript(t *testing.T) {
	brainRoot := t.TempDir()
	prev := agyBrainRootOverride
	agyBrainRootOverride = brainRoot
	t.Cleanup(func() {
		agyBrainRootOverride = prev
		agyTranscriptCacheMu.Lock()
		clear(agyTranscriptCache)
		agyTranscriptCacheMu.Unlock()
	})

	parentConv := "parent-conv-1111"
	childConv1 := "child-conv-aaaa"
	childConv2 := "child-conv-bbbb"

	childLog1 := writeAgyTranscript(t, brainRoot, childConv1, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-17T12:47:33Z","content":"The following is a <SYSTEM_MESSAGE>.\n\n<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-17T12:47:33Z sender=parent-conv-1111 priority=MESSAGE_PRIORITY_HIGH content=Analyze batch 1 and report back.\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-17T12:47:34Z","model":"gemini-4-neon-high","input_tokens":1000,"cache_read_tokens":500,"output_tokens":120,"thinking":"Let me inspect the file first.","tool_calls":[{"name":"read_file","args":{"Path":"\"/tmp/demo.txt\"","StartLine":"1","EndLine":"20"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-17T12:47:35Z","content":"Created At: 2026-12-17 20:47:35+08:00\nCompleted At: 2026-12-17 20:47:36+08:00\nhello world"}`,
		`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-17T12:47:37Z","model":"gemini-4-neon-high","input_tokens":1200,"cache_read_tokens":900,"output_tokens":80,"content":"Batch 1 completed: 62 items processed."}`,
	})
	_ = writeAgyTranscript(t, brainRoot, childConv2, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-17T12:47:34Z","content":"<SYSTEM_MESSAGE>\n[Message] sender=parent-conv-1111 content=Analyze batch 2.\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"RUNNING","created_at":"2026-12-17T12:47:35Z","model":"gemini-4-neon-high","thinking":"Working on batch 2..."}`,
	})

	_ = writeAgyTranscript(t, brainRoot, parentConv, []string{
		`{"step_index":10,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-17T12:47:20Z","tool_calls":[{"name":"update_steps","args":{"steps":"[]"}},{"name":"invoke_subagent","args":{"Role":"\"Batch 1 Grader\"","TypeName":"\"grader\"","Prompt":"\"Analyze batch 1 and report back.\""}},{"name":"invoke_subagent","args":{"Role":"\"Batch 2 Grader\"","TypeName":"\"grader\"","Prompt":"\"Analyze batch 2.\""}}]}`,
		`{"step_index":11,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-17T12:47:21Z","content":"OK"}`,
		`{"step_index":12,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-17T12:47:22Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + childConv1 + `\",\n  \"logAbsoluteUri\": \"file://` + filepath.ToSlash(childLog1) + `\"\n}"}`,
		`{"step_index":13,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-17T12:47:23Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + childConv2 + `\"\n}"}`,
		`{"step_index":14,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-17T12:47:40Z","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + childConv1 + ` content=Batch 1 report ready\n</SYSTEM_MESSAGE>"}`,
	})

	invs := resolveAgySubagentsFromParent([]string{parentConv})
	if len(invs) != 2 {
		t.Fatalf("expected 2 invocations, got %d", len(invs))
	}
	if invs[0].ConversationID != childConv1 || invs[0].Role != "Batch 1 Grader" || invs[0].ReportText != "Batch 1 report ready" {
		t.Fatalf("unexpected inv[0]: %+v", invs[0])
	}
	if invs[1].ConversationID != childConv2 || invs[1].Role != "Batch 2 Grader" {
		t.Fatalf("unexpected inv[1]: %+v", invs[1])
	}

	msgs1, sum1, err := projectAgySubagentTranscript(childConv1, childLog1, "/tmp", "prv_agy", "Batch 1 Grader")
	if err != nil {
		t.Fatalf("project child 1: %v", err)
	}
	if sum1.Status != "succeeded" {
		t.Fatalf("child 1 status = %q, want succeeded", sum1.Status)
	}
	if sum1.Model != "gemini-4-neon-high" || sum1.InputTokens != 2200 || sum1.OutputTokens != 200 {
		t.Fatalf("unexpected child 1 summary: %+v", sum1)
	}
	// Expect: user + assistant(thinking+read) + assistant(final text) + idle
	if len(msgs1) != 4 {
		t.Fatalf("expected 4 projected messages, got %d", len(msgs1))
	}
	u, ok := msgs1[0].Value.(contract.SessionMessageUser)
	if !ok || u.Text != "Analyze batch 1 and report back." {
		t.Fatalf("unexpected opening user message: %#v", msgs1[0].Value)
	}
	a1, ok := msgs1[1].Value.(*contract.SessionMessageAssistant)
	if !ok || len(a1.Content) != 2 {
		t.Fatalf("expected assistant with reasoning + tool, got %#v", msgs1[1].Value)
	}
	toolPart, ok := a1.Content[1].Value.(contract.SessionMessageAssistantTool)
	if !ok || toolPart.Name != "read" {
		t.Fatalf("expected projected native read tool, got %#v", a1.Content[1].Value)
	}

	_, sum2, err := projectAgySubagentTranscript(childConv2, "", "/tmp", "prv_agy", "Batch 2 Grader")
	if err != nil {
		t.Fatalf("project child 2: %v", err)
	}
	if sum2.Status != "running" {
		t.Fatalf("child 2 status = %q, want running", sum2.Status)
	}
}

func TestSessionACPSubagentOpenAndMessageList(t *testing.T) {
	brainRoot := t.TempDir()
	prev := agyBrainRootOverride
	agyBrainRootOverride = brainRoot
	t.Cleanup(func() {
		agyBrainRootOverride = prev
		agyTranscriptCacheMu.Lock()
		clear(agyTranscriptCache)
		agyTranscriptCacheMu.Unlock()
	})

	parentConv := "parent-open-2222"
	childConv := "child-open-cccc"

	childLog := writeAgyTranscript(t, brainRoot, childConv, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-12-17T12:50:00Z","content":"<SYSTEM_MESSAGE>\n[Message] sender=parent-open-2222 content=Inspect auth.go\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-17T12:50:05Z","model":"gemini-4-neon-high","content":"Inspection done."}`,
	})
	_ = writeAgyTranscript(t, brainRoot, parentConv, []string{
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-17T12:49:55Z","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Codebase Researcher\"","TypeName":"\"research\"","Prompt":"\"Inspect auth.go\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-17T12:49:56Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + childConv + `\",\n  \"logAbsoluteUri\": \"file://` + filepath.ToSlash(childLog) + `\"\n}"}`,
	})

	db := newTestDB(t)
	if err := db.AutoMigrate(&model.ProjectModel{}, &model.SessionModel{}, &model.SessionEntryModel{}); err != nil {
		t.Fatalf("automigrate test db: %v", err)
	}
	metaRaw, _ := json.Marshal(map[string]any{
		"acp": map[string]any{
			"sessionId":  parentConv,
			"providerId": "prv_agy",
			"cwd":        "/tmp/work",
		},
	})
	parent, err := session.Create(db, session.CreateInput{
		Title:     "Parent ACP Session",
		Directory: "/tmp/work",
		Metadata:  metaRaw,
	})
	if err != nil {
		t.Fatalf("create parent session: %v", err)
	}

	// Store an assistant message containing an agy invoke_subagent tool without output or sessionID.
	entryData, _ := json.Marshal(map[string]any{
		"role": "assistant",
		"agentTools": []map[string]any{
			{
				"id":      "acp_call_sub_1",
				"name":    "subagent",
				"rawName": "invoke_subagent",
				"title":   "Run invoke_subagent",
				"kind":    "other",
				"status":  "completed",
				"input": map[string]any{
					"Role":        "Codebase Researcher",
					"TypeName":    "research",
					"Prompt":      "Inspect auth.go",
					"agent":       "Codebase Researcher",
					"description": "Inspect auth.go",
				},
			},
		},
	})
	if err := db.Create(&model.SessionEntryModel{
		ID:        "msg_parent_1",
		SessionID: parent.ID,
		Seq:       1,
		Type:      "message",
		Created:   1700000000000,
		Data:      string(entryData),
	}).Error; err != nil {
		t.Fatalf("insert parent entry: %v", err)
	}

	d := Deps{
		DB:       db,
		Runs:     &runRegistry{},
		MsgCache: NewMessagePageCache(8),
	}

	// 1. Parent message list should enrich the subagent tool with acpConversationID & final summary.
	listRespRaw, err := d.sessionMessageList(&contract.SessionMessageListRequest{
		SessionID: contract.SessionID(parent.ID),
		Order:     "asc",
	})
	if err != nil {
		t.Fatalf("parent sessionMessageList: %v", err)
	}
	listResp := listRespRaw.(*contract.SessionMessageListResponse)
	if len(listResp.Body.Data) != 1 {
		t.Fatalf("expected 1 parent message, got %d", len(listResp.Body.Data))
	}
	parentMsg := listResp.Body.Data[0].Value.(*contract.SessionMessageAssistant)
	tool := parentMsg.Content[0].Value.(contract.SessionMessageAssistantTool)
	completed := tool.State.Value.(contract.SessionMessageToolStateCompleted)
	if got := stringOf(completed.Metadata["acpConversationID"].Value); got != childConv {
		t.Fatalf("acpConversationID = %q, want %q", got, childConv)
	}
	if got := stringOf(completed.Metadata["acpSubagentStatus"].Value); got != "succeeded" {
		t.Fatalf("acpSubagentStatus = %q, want succeeded", got)
	}

	// 2. Opening the ACP subagent creates a linked PineCode child session idempotently.
	openResp1Raw, err := d.sessionACPSubagentOpen(&contract.SessionACPSubagentOpenRequest{
		SessionID: contract.SessionID(parent.ID),
		Body: contract.SessionACPSubagentOpenRequestBody{
			ACPConversationID: childConv,
			LogPath:           childLog,
			ToolCallID:        "acp_call_sub_1",
			Role:              "Codebase Researcher",
			Prompt:            "Inspect auth.go",
		},
	})
	if err != nil {
		t.Fatalf("sessionACPSubagentOpen: %v", err)
	}
	openResp1 := openResp1Raw.(*contract.SessionACPSubagentOpenResponse)
	if !openResp1.Body.Created {
		t.Fatalf("expected first open to create child session")
	}
	childID := string(openResp1.Body.Data.ID)
	if openResp1.Body.Data.ParentID == nil || string(*openResp1.Body.Data.ParentID) != parent.ID {
		t.Fatalf("unexpected child parentID: %v", openResp1.Body.Data.ParentID)
	}
	if openResp1.Body.Data.Outcome == nil || *openResp1.Body.Data.Outcome != "succeeded" {
		t.Fatalf("expected overlaid outcome=succeeded, got %v", openResp1.Body.Data.Outcome)
	}

	// Second call reuses the same child session.
	openResp2Raw, err := d.sessionACPSubagentOpen(&contract.SessionACPSubagentOpenRequest{
		SessionID: contract.SessionID(parent.ID),
		Body: contract.SessionACPSubagentOpenRequestBody{
			ACPConversationID: childConv,
		},
	})
	if err != nil {
		t.Fatalf("second sessionACPSubagentOpen: %v", err)
	}
	openResp2 := openResp2Raw.(*contract.SessionACPSubagentOpenResponse)
	if openResp2.Body.Created || string(openResp2.Body.Data.ID) != childID {
		t.Fatalf("expected idempotent reuse of %s, got created=%v id=%s", childID, openResp2.Body.Created, openResp2.Body.Data.ID)
	}

	// 3. Reading the child session's messages returns the live agy transcript projection.
	childMsgsRaw, err := d.sessionMessageList(&contract.SessionMessageListRequest{
		SessionID: contract.SessionID(childID),
		Order:     "asc",
	})
	if err != nil {
		t.Fatalf("child sessionMessageList: %v", err)
	}
	childMsgs := childMsgsRaw.(*contract.SessionMessageListResponse)
	if len(childMsgs.Body.Data) != 3 {
		t.Fatalf("expected 3 child messages (user + assistant + idle), got %d", len(childMsgs.Body.Data))
	}

	// 4. Subsequent parent sessionMessageList now resolves metadata.sessionID directly to childID.
	listRespAfterRaw, err := d.sessionMessageList(&contract.SessionMessageListRequest{
		SessionID: contract.SessionID(parent.ID),
		Order:     "asc",
	})
	if err != nil {
		t.Fatalf("parent sessionMessageList after open: %v", err)
	}
	parentMsgAfter := listRespAfterRaw.(*contract.SessionMessageListResponse).Body.Data[0].Value.(*contract.SessionMessageAssistant)
	toolAfter := parentMsgAfter.Content[0].Value.(contract.SessionMessageAssistantTool)
	completedAfter := toolAfter.State.Value.(contract.SessionMessageToolStateCompleted)
	if got := stringOf(completedAfter.Metadata["sessionID"].Value); got != childID {
		t.Fatalf("enriched sessionID = %q, want %q", got, childID)
	}
}
