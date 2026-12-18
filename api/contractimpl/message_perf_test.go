package contractimpl

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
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

func TestListEntryMetasExtractsRoleWithoutLoadingPayloads(t *testing.T) {
	db := newCompactionDB(t)
	appendMessage(t, db, "msg_u_1", piagent.UserMessage{Content: piagent.UserText("hello")})
	appendMessage(t, db, "msg_a_1", piagent.AssistantMessage{Content: piagent.ContentList{piagent.TextContent{Text: "hi"}}})
	if err := session.Append(db, "ses_test", session.Entry{
		ID:   "msg_idle_1",
		Type: "idle",
		Data: map[string]any{"outcome": "succeeded"},
	}); err != nil {
		t.Fatal(err)
	}

	metas, err := session.ListEntryMetas(db, "ses_test", "asc", 0)
	if err != nil {
		t.Fatalf("ListEntryMetas: %v", err)
	}
	if len(metas) != 3 {
		t.Fatalf("len(metas) = %d, want 3", len(metas))
	}
	if metas[0].ID != "msg_u_1" || metas[0].Role != "user" {
		t.Fatalf("meta[0] = %+v, want msg_u_1 user", metas[0])
	}
	if metas[1].ID != "msg_a_1" || metas[1].Role != "assistant" {
		t.Fatalf("meta[1] = %+v, want msg_a_1 assistant", metas[1])
	}
	if metas[2].ID != "msg_idle_1" || metas[2].Type != "idle" || metas[2].Role != "" {
		t.Fatalf("meta[2] = %+v, want msg_idle_1 idle empty role", metas[2])
	}
}

func TestMessagePageCacheHitsAndInvalidatesOnLeafChange(t *testing.T) {
	db := newCompactionDB(t)
	appendMessage(t, db, "msg_u_1", piagent.UserMessage{Content: piagent.UserText("first")})
	appendMessage(t, db, "msg_a_1", piagent.AssistantMessage{Content: piagent.ContentList{piagent.TextContent{Text: "reply 1"}}})

	cache := NewMessagePageCache(4)
	d := Deps{DB: db, MsgCache: cache}
	req := &contract.SessionMessageListRequest{SessionID: "ses_test", Limit: "20", Order: "desc"}

	res1, err := d.sessionMessageList(req)
	if err != nil {
		t.Fatalf("first sessionMessageList: %v", err)
	}
	page1 := res1.(*contract.SessionMessageListResponse).Body
	if len(page1.Data) != 2 {
		t.Fatalf("page1 len = %d, want 2", len(page1.Data))
	}

	// Second call hits the cache and matches identically.
	res2, err := d.sessionMessageList(req)
	if err != nil {
		t.Fatalf("cached sessionMessageList: %v", err)
	}
	if len(res2.(*contract.SessionMessageListResponse).Body.Data) != 2 {
		t.Fatalf("cached page len != 2")
	}

	// Appending a new entry advances leaf_id, so the next call misses and sees the new message
	// (plus the synthetic idle boundary between turns: u1, a1, idle, u2).
	appendMessage(t, db, "msg_u_2", piagent.UserMessage{Content: piagent.UserText("second")})
	res3, err := d.sessionMessageList(req)
	if err != nil {
		t.Fatalf("post-append sessionMessageList: %v", err)
	}
	page3 := res3.(*contract.SessionMessageListResponse).Body
	if len(page3.Data) != 4 {
		t.Fatalf("post-append page len = %d, want 4", len(page3.Data))
	}
	if projectedMessageID(page3.Data[0]) != "msg_u_2" {
		t.Fatalf("newest message = %q, want msg_u_2", projectedMessageID(page3.Data[0]))
	}
}

func TestCompactLegacyACPDiffsPreservesProjectionAndShrinksRow(t *testing.T) {
	db := newCompactionDB(t)
	oldFile := strings.Repeat("unchanged line\n", 4000) + "val = 1\n"
	newFile := strings.Repeat("unchanged line\n", 4000) + "val = 2\n"
	redundantOut := strings.Repeat("- old\n+ new\n", 4000)

	legacyPayload := map[string]any{
		"role":    "assistant",
		"content": []any{map[string]any{"type": "text", "text": "done"}},
		"agentTools": []any{
			map[string]any{
				"id":      "acp_call_legacy_1",
				"name":    "edit",
				"rawName": "edit_file",
				"title":   "Edit main.go",
				"kind":    "edit",
				"status":  "completed",
				"input":   map[string]any{"path": "main.go"},
				"diffs": []any{
					map[string]any{"path": "main.go", "oldText": oldFile, "newText": newFile},
				},
				"output": redundantOut,
			},
		},
	}
	if err := session.Append(db, "ses_test", session.Entry{
		ID:   "msg_acp_legacy",
		Type: "message",
		Data: legacyPayload,
	}); err != nil {
		t.Fatal(err)
	}

	var beforeRow model.SessionEntryModel
	if err := db.Where("id = ?", "msg_acp_legacy").First(&beforeRow).Error; err != nil {
		t.Fatal(err)
	}

	d := Deps{DB: db, MsgCache: NewMessagePageCache(8)}
	req := &contract.SessionMessageListRequest{SessionID: "ses_test", Limit: "20", Order: "desc"}
	beforeRes, err := d.sessionMessageList(req)
	if err != nil {
		t.Fatalf("before sessionMessageList: %v", err)
	}

	if err := d.CompactLegacyACPDiffs(context.Background()); err != nil {
		t.Fatalf("CompactLegacyACPDiffs: %v", err)
	}

	var afterRow model.SessionEntryModel
	if err := db.Where("id = ?", "msg_acp_legacy").First(&afterRow).Error; err != nil {
		t.Fatal(err)
	}
	if len(afterRow.Data) >= len(beforeRow.Data)/5 {
		t.Fatalf("expected >= 5x size reduction: before=%d after=%d", len(beforeRow.Data), len(afterRow.Data))
	}
	if strings.Contains(afterRow.Data, `"diffs"`) {
		t.Fatalf("legacy diffs field should be stripped after compaction")
	}

	afterRes, err := d.sessionMessageList(req)
	if err != nil {
		t.Fatalf("after sessionMessageList: %v", err)
	}
	beforeJSON, _ := json.Marshal(beforeRes.(*contract.SessionMessageListResponse).Body)
	afterJSON, _ := json.Marshal(afterRes.(*contract.SessionMessageListResponse).Body)
	if string(beforeJSON) != string(afterJSON) {
		t.Fatalf("projected message changed after legacy ACP diff compaction")
	}
}

func TestMessagePageCacheEvictsByByteBudget(t *testing.T) {
	cache := newMessagePageCacheWithBytes(16, 4096)
	makePage := func(payload string) contract.SessionMessagesResponse {
		return contract.SessionMessagesResponse{
			Data: []contract.SessionMessageInfo{
				{Value: map[string]any{"id": "m1", "text": payload}},
			},
		}
	}

	k1 := messagePageCacheKey{sessionID: "s1", leafID: "l1", limit: 20}
	k2 := messagePageCacheKey{sessionID: "s2", leafID: "l2", limit: 20}
	k3 := messagePageCacheKey{sessionID: "s3", leafID: "l3", limit: 20}

	cache.put(k1, makePage(strings.Repeat("a", 1500)))
	cache.put(k2, makePage(strings.Repeat("b", 1500)))
	if _, ok := cache.get(k1); !ok {
		t.Fatalf("expected k1 present while within byte budget")
	}

	// Adding k3 exceeds 4096 bytes and must evict the LRU entry (k2, since k1 was just touched).
	cache.put(k3, makePage(strings.Repeat("c", 1500)))
	if _, ok := cache.get(k2); ok {
		t.Fatalf("expected LRU entry k2 to be evicted under byte budget")
	}
	if _, ok := cache.get(k1); !ok {
		t.Fatalf("expected recently accessed k1 to remain cached")
	}
	if _, ok := cache.get(k3); !ok {
		t.Fatalf("expected newly inserted k3 to be cached")
	}

	// Single oversized page larger than the budget must be skipped without clearing existing entries.
	kHuge := messagePageCacheKey{sessionID: "huge", leafID: "lh", limit: 20}
	cache.put(kHuge, makePage(strings.Repeat("x", 5000)))
	if _, ok := cache.get(kHuge); ok {
		t.Fatalf("expected oversized page to be skipped")
	}
	if _, ok := cache.get(k3); !ok {
		t.Fatalf("expected existing entries preserved when skipping oversized page")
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
