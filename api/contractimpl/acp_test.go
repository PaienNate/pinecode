package contractimpl

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/permission"
	"auth/internal/host/agentconfig"
	"auth/internal/llm"
	"auth/model"
	"auth/service/provider"
)

func TestModelDTOUsesACPAdvertisedReasoningLevels(t *testing.T) {
	row := model.ProviderModel{
		ID:      "prv_acp1",
		Name:    "acp",
		Type:    "acp",
		Enabled: true,
		Models: `[
			{"id":"gemini-4-neon","name":"Gemini 4 Neon","reasoning_levels":["low","medium","high","xhigh"],"default_reasoning":"high"},
			{"id":"gemini-pro-orchestrator-neon","name":"Orchestrator (Neon)"}
		]`,
		SelectedModels: `[{"id":"gemini-4-neon","name":"Gemini 4 Neon"},{"id":"gemini-pro-orchestrator-neon","name":"Orchestrator (Neon)"}]`,
	}

	// Even when SelectedModels predates reasoning metadata, modelDTO falls back
	// to row.Models and exposes the exact ACP thought_level variants + default.
	neon := modelDTO(row, provider.Model{ID: "gemini-4-neon", Name: "Gemini 4 Neon"}, agentconfig.ModelSettings{})
	wantVariants := []string{"low", "medium", "high", "xhigh"}
	if got := idsOf(neon.Variants); !reflect.DeepEqual(got, wantVariants) {
		t.Fatalf("gemini-4-neon variants = %v, want %v", got, wantVariants)
	}
	if neon.DefaultVariant == nil || *neon.DefaultVariant != "high" {
		t.Fatalf("gemini-4-neon defaultVariant = %v, want high", neon.DefaultVariant)
	}
	if neon.Compatibility == nil || neon.Compatibility.ReasoningField == nil {
		t.Fatalf("gemini-4-neon compatibility missing reasoningField")
	}

	// A model without thought_level stays without variants (no bogus regex guessing for ACP).
	orch := modelDTO(row, provider.Model{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)"}, agentconfig.ModelSettings{})
	if len(orch.Variants) != 0 {
		t.Fatalf("orchestrator variants = %v, want empty", idsOf(orch.Variants))
	}

	// Explicit user override in ModelSettings wins over ACP metadata.
	overridden := modelDTO(row, provider.Model{ID: "gemini-4-neon", Name: "Gemini 4 Neon"}, agentconfig.ModelSettings{
		ReasoningLevels:  []string{"low", "high"},
		ReasoningDefault: "low",
	})
	if got := idsOf(overridden.Variants); !reflect.DeepEqual(got, []string{"low", "high"}) {
		t.Fatalf("overridden variants = %v, want [low high]", got)
	}
	if overridden.DefaultVariant == nil || *overridden.DefaultVariant != "low" {
		t.Fatalf("overridden defaultVariant = %v, want low", overridden.DefaultVariant)
	}
}

func TestWrapACPStreamFnInjectsConversation(t *testing.T) {
	var seen *llm.Conversation
	wrapped := wrapACPStreamFn(func(ctx context.Context, _ piagent.ModelRef, _ []piagent.Message, _ piagent.StreamOptions) (piagent.AssistantEventStream, error) {
		seen = llm.ConversationFrom(ctx)
		return piagent.NewSingleResponseStream(piagent.AssistantMessage{StopReason: piagent.StopStop}), nil
	}, func() llm.Conversation {
		return llm.Conversation{
			SessionID:      "ses_123",
			CWD:            "/workspace",
			Mode:           "plan",
			PermissionMode: "ask",
		}
	})

	stream, err := wrapped(context.Background(), piagent.ModelRef{ID: "m"}, nil, piagent.StreamOptions{})
	if err != nil {
		t.Fatalf("wrapped StreamFn: %v", err)
	}
	_ = stream.Close()
	if seen == nil || seen.SessionID != "ses_123" || seen.CWD != "/workspace" || seen.Mode != "plan" {
		t.Fatalf("Conversation = %+v, want ses_123 /workspace plan", seen)
	}
}

func TestAskACPPermissionBridgesToPermissionService(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	sessionID := "ses_acp_perm_test"
	done := make(chan llm.PermissionAnswer, 1)
	go func() {
		ans, _ := askACPPermission(ctx, sessionID, func() string { return "msg_1" }, nil, false, llm.PermissionRequest{
			ToolCallID: "call_1",
			Title:      "Run ls",
			Kind:       "execute",
			Body:       `{"command":"ls -la"}`,
			Options: []llm.PermissionOption{
				{ID: "allow", Name: "Allow", Kind: "allow_once"},
				{ID: "allow_always", Name: "Allow always", Kind: "allow_always"},
				{ID: "reject", Name: "Reject", Kind: "reject_once"},
			},
		})
		done <- ans
	}()

	var pending []permission.Request
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pending = permissions.Pending(sessionID)
		if len(pending) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatalf("pending permissions = %d, want 1", len(pending))
	}
	req := pending[0]
	if req.Action != "acp:execute" {
		t.Fatalf("action = %q, want acp:execute", req.Action)
	}
	if len(req.Save) == 0 {
		t.Fatal("expected Save to be populated when agent offers allow_always")
	}
	if req.Source == nil || req.Source.ID != "acp_call_1" || req.Source.MessageID != "msg_1" {
		t.Fatalf("source = %+v, want acp_call_1 / msg_1", req.Source)
	}

	if err := permissions.Reply(sessionID, req.ID, permission.Always); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	ans := <-done
	if ans.Cancelled || ans.OptionID != "allow_always" {
		t.Fatalf("answer = %+v, want allow_always", ans)
	}
}

func TestStreamTurnPersistsAndProjectsAgentTools(t *testing.T) {
	turn := &streamTurn{
		sessionID: "ses_tools",
		agent:     "build",
		model: contract.ModelRef{
			ID:         "prv_acp/gemini-4-neon",
			ProviderID: "prv_acp",
		},
	}
	turn.start()
	turn.stream(piagent.AssistantStreamEvent{
		Type: "agent_tool",
		AgentTool: &piagent.AgentToolEvent{
			ID:     "tc1",
			Title:  "read main.go",
			Kind:   "read",
			Status: "in_progress",
			Input:  `{"filePath":"main.go"}`,
		},
	})
	turn.stream(piagent.AssistantStreamEvent{
		Type: "agent_tool",
		AgentTool: &piagent.AgentToolEvent{
			ID:     "tc1",
			Title:  "read main.go",
			Kind:   "read",
			Status: "completed",
			Input:  `{"filePath":"main.go"}`,
			Output: "package main",
		},
	})
	// Second tool left open at end of stream -> settled as aborted.
	turn.stream(piagent.AssistantStreamEvent{
		Type: "agent_tool",
		AgentTool: &piagent.AgentToolEvent{
			ID:     "tc2",
			Title:  "run go test",
			Kind:   "execute",
			Status: "in_progress",
		},
	})
	turn.closeOpenAgentTools(true)
	turn.finishStream()

	encoded, err := piagent.EncodeAgentMessage(piagent.AssistantMessage{
		Content:    piagent.ContentList{piagent.TextContent{Text: "Here is the summary."}},
		Model:      "gemini-4-neon",
		Provider:   "prv_acp",
		StopReason: piagent.StopStop,
	})
	if err != nil {
		t.Fatalf("EncodeAgentMessage: %v", err)
	}
	stamped := turn.stamped(finishedPayload(encoded, false), 0)

	// Must decode cleanly back into piagent.AssistantMessage without fake ToolCalls.
	decoded, err := piagent.DecodeAgentMessage(stamped)
	if err != nil {
		t.Fatalf("DecodeAgentMessage: %v", err)
	}
	assistant, ok := decoded.(piagent.AssistantMessage)
	if !ok {
		t.Fatalf("decoded type = %T, want AssistantMessage", decoded)
	}
	for _, block := range assistant.Content {
		if _, isCall := block.(piagent.ToolCall); isCall {
			t.Fatalf("replayed AssistantMessage must not contain local ToolCall blocks: %+v", assistant.Content)
		}
	}

	// Must project both text and the two ACP agent tool cards on reload.
	projected := projectEntries([]model.SessionEntryModel{{
		ID:      turn.id,
		Type:    "message",
		Data:    string(stamped),
		Created: time.Now().UnixMilli(),
	}})
	if len(projected) != 1 {
		t.Fatalf("projected messages = %d, want 1", len(projected))
	}
	msg, ok := projected[0].Value.(*contract.SessionMessageAssistant)
	if !ok {
		t.Fatalf("projected[0] = %T, want *SessionMessageAssistant", projected[0].Value)
	}
	if len(msg.Content) != 3 {
		raw, _ := json.Marshal(msg)
		t.Fatalf("projected content len = %d, want 3 (1 text + 2 agent tools): %s", len(msg.Content), raw)
	}
	t1, ok := msg.Content[1].Value.(contract.SessionMessageAssistantTool)
	if !ok || t1.ID != "acp_tc1" {
		t.Fatalf("content[1] = %+v, want acp_tc1 tool", msg.Content[1].Value)
	}
	if t1.Name != "read" {
		t.Fatalf("tc1 name = %q, want read", t1.Name)
	}
	st1, ok := t1.State.Value.(contract.SessionMessageToolStateCompleted)
	if !ok || st1.Status != "completed" {
		t.Fatalf("tc1 state = %+v, want completed", t1.State.Value)
	}
	if st1.Input["path"].Value != "main.go" {
		t.Fatalf("tc1 input.path = %+v, want main.go", st1.Input["path"])
	}
	t2, ok := msg.Content[2].Value.(contract.SessionMessageAssistantTool)
	if !ok || t2.ID != "acp_tc2" {
		t.Fatalf("content[2] = %+v, want acp_tc2 tool", msg.Content[2].Value)
	}
	if t2.Name != "shell" {
		t.Fatalf("tc2 name = %q, want shell", t2.Name)
	}
	st2, ok := t2.State.Value.(contract.SessionMessageToolStateError)
	if !ok || st2.Error.Type != "aborted" {
		t.Fatalf("tc2 state = %+v, want aborted error", t2.State.Value)
	}
}

func TestACPProjectToolNormalizesAgyACPShapes(t *testing.T) {
	t.Run("multiline execute becomes shell with command", func(t *testing.T) {
		multiline := "python3 -c '\nimport sqlite3, json\nprint(1)\n'"
		name, in := acpProjectTool(multiline, "execute", multiline, map[string]any{
			"CommandLine": multiline,
			"toolSummary": "Query DB",
		})
		if name != "shell" {
			t.Fatalf("name = %q, want shell", name)
		}
		if in["command"] != multiline {
			t.Fatalf("command = %q, want full script", in["command"])
		}
		if in["description"] != "Query DB" {
			t.Fatalf("description = %q, want Query DB", in["description"])
		}
	})

	t.Run("read maps Path and StartLine/EndLine", func(t *testing.T) {
		name, in := acpProjectTool("File ../../foo/bar.go", "read", "File ../../foo/bar.go", map[string]any{
			"Path":      "/abs/foo/bar.go",
			"StartLine": float64(10),
			"EndLine":   float64(59),
		})
		if name != "read" {
			t.Fatalf("name = %q, want read", name)
		}
		if in["path"] != "/abs/foo/bar.go" || in["offset"] != 10 || in["limit"] != 50 {
			t.Fatalf("unexpected read input: %+v", in)
		}
	})

	t.Run("edit maps Path Target Replacement", func(t *testing.T) {
		name, in := acpProjectTool("File foo.go", "edit", "File foo.go", map[string]any{
			"Path":        "/abs/foo.go",
			"Target":      "old",
			"Replacement": "new",
		})
		if name != "edit" {
			t.Fatalf("name = %q, want edit", name)
		}
		if in["path"] != "/abs/foo.go" || in["oldString"] != "old" || in["newString"] != "new" {
			t.Fatalf("unexpected edit input: %+v", in)
		}
	})

	t.Run("update_steps maps to native todowrite", func(t *testing.T) {
		res := acpProjectToolEx(acpToolSource{
			Title: "Run update_steps",
			Kind:  "other",
			Input: map[string]any{
				"steps": []any{
					map[string]any{"title": "Inspect code", "status": "done"},
					map[string]any{"title": "Implement adapter", "status": "in_progress"},
					map[string]any{"title": "Skipped step", "status": "skipped"},
				},
			},
		})
		if res.Name != "todowrite" {
			t.Fatalf("name = %q, want todowrite", res.Name)
		}
		todos, ok := res.Input["todos"].([]map[string]any)
		if !ok || len(todos) != 3 {
			t.Fatalf("todos = %#v, want 3 entries", res.Input["todos"])
		}
		if todos[0]["status"] != "completed" || todos[1]["status"] != "in_progress" || todos[2]["status"] != "cancelled" {
			t.Fatalf("unexpected todo statuses: %#v", todos)
		}

		// Re-projecting the already-projected row (e.g. completion update with no
		// rawInput) must remain todowrite and preserve todos instead of reverting
		// to update_steps.
		reproj := acpProjectToolEx(acpToolSource{
			RawName:  "update_steps",
			Title:    "Run update_steps",
			Kind:     "other",
			Fallback: res.Name,
			Input:    res.Input,
		})
		if reproj.Name != "todowrite" {
			t.Fatalf("reprojected name = %q, want todowrite", reproj.Name)
		}
		reprojTodos, ok := reproj.Input["todos"].([]map[string]any)
		if !ok || len(reprojTodos) != 3 || reprojTodos[1]["content"] != "Implement adapter" {
			t.Fatalf("reprojected todos = %#v, want preserved 3 entries", reproj.Input["todos"])
		}

		// Reload from SQLite decodes todos as []any; re-projection must still hold.
		reloaded := acpProjectToolEx(acpToolSource{
			RawName:  "update_steps",
			Title:    "Run update_steps",
			Kind:     "other",
			Fallback: "todowrite",
			Input: map[string]any{
				"todos": []any{
					map[string]any{"content": "Inspect code", "status": "completed"},
				},
			},
		})
		if reloaded.Name != "todowrite" {
			t.Fatalf("reloaded name = %q, want todowrite", reloaded.Name)
		}
		if reloadedTodos, ok := reloaded.Input["todos"].([]map[string]any); !ok || len(reloadedTodos) != 1 {
			t.Fatalf("reloaded todos = %#v, want 1 entry", reloaded.Input["todos"])
		}
	})

	t.Run("update_steps with empty input or spaced title still maps to todowrite", func(t *testing.T) {
		for _, tc := range []acpToolSource{
			{RawName: "update_steps", Title: "Run update_steps", Kind: "other", Input: map[string]any{}},
			{Title: "Update steps", Kind: "other", Input: map[string]any{}},
			{Title: "Run Update Steps", Kind: "other", Input: map[string]any{}},
		} {
			res := acpProjectToolEx(tc)
			if res.Name != "todowrite" {
				t.Fatalf("tc=%+v name = %q, want todowrite", tc, res.Name)
			}
			todos, ok := res.Input["todos"].([]map[string]any)
			if !ok || len(todos) != 0 {
				t.Fatalf("tc=%+v todos = %#v, want empty []map[string]any", tc, res.Input["todos"])
			}
		}
	})

	t.Run("agy control tools map to localized acp_* tools", func(t *testing.T) {
		res := acpProjectToolEx(acpToolSource{
			Title: "Run manage_task",
			Kind:  "other",
			Input: map[string]any{
				"Action": "status",
				"TaskId": "conv-123/task-42",
			},
		})
		if res.Name != "acp_task" {
			t.Fatalf("name = %q, want acp_task", res.Name)
		}
		if res.Input["title"] != "查看状态 · task-42" {
			t.Fatalf("title = %q, want 查看状态 · task-42", res.Input["title"])
		}
	})

	t.Run("invoke_subagent and ask_question map to native subagent and question", func(t *testing.T) {
		sub := acpProjectToolEx(acpToolSource{
			Title: "Run invoke_subagent",
			Kind:  "other",
			Input: map[string]any{
				"Role":     "Codebase Researcher",
				"TypeName": "research",
				"Prompt":   "Inspect all files in api/",
			},
		})
		if sub.Name != "subagent" || sub.Input["agent"] != "Codebase Researcher" {
			t.Fatalf("unexpected subagent projection: %+v", sub)
		}

		q := acpProjectToolEx(acpToolSource{
			Title: "Run ask_question",
			Kind:  "other",
			Input: map[string]any{
				"questions": []any{
					map[string]any{
						"question":        "Pick option",
						"options":         []any{"A", "B"},
						"is_multi_select": true,
					},
				},
			},
		})
		if q.Name != "question" {
			t.Fatalf("name = %q, want question", q.Name)
		}
	})

	t.Run("edit builds metadata.files unified diff and cleans relative ../../ paths", func(t *testing.T) {
		res := acpProjectToolEx(acpToolSource{
			Title: "File ../../home/pinenut/proj/api/foo.go",
			Kind:  "edit",
			CWD:   "/home/pinenut/proj",
			Input: map[string]any{
				"Path":        "/home/pinenut/proj/api/foo.go",
				"Target":      "old line\n",
				"Replacement": "new line\n",
			},
		})
		if res.Name != "edit" || res.Input["path"] != "api/foo.go" {
			t.Fatalf("unexpected edit projection: %+v", res)
		}
		files, ok := res.Metadata["files"].([]map[string]any)
		if !ok || len(files) != 1 || files[0]["file"] != "api/foo.go" {
			t.Fatalf("metadata.files = %#v, want 1 unified diff entry", res.Metadata["files"])
		}
		if files[0]["additions"] != 1 || files[0]["deletions"] != 1 {
			t.Fatalf("unexpected diff counts: %#v", files[0])
		}
	})

	t.Run("legacy truncated 4KB JSON input is recovered for edit/read/shell", func(t *testing.T) {
		res := acpProjectToolEx(acpToolSource{
			Title: "File ../../home/pinenut/proj/a.go",
			Kind:  "edit",
			CWD:   "/home/pinenut/proj",
			Input: map[string]any{
				"value": `{"Path":"/home/pinenut/proj/a.go","Target":"hello","Replacement":"world`,
			},
		})
		if res.Name != "edit" || res.Input["path"] != "a.go" || res.Input["oldString"] != "hello" {
			t.Fatalf("failed to recover truncated legacy input: %+v", res)
		}
	})

	t.Run("unknown MCP tool keeps clean name without duplicating Run prefix", func(t *testing.T) {
		res := acpProjectToolEx(acpToolSource{
			Title: "Run mcp__github__list_issues",
			Kind:  "other",
			Input: map[string]any{"repo": "pinecode"},
		})
		if res.Name != "mcp__github__list_issues" {
			t.Fatalf("name = %q, want mcp__github__list_issues", res.Name)
		}
		if _, hasTitle := res.Input["title"]; hasTitle {
			t.Fatalf("should not duplicate Run <name> into title: %+v", res.Input)
		}
	})
}

func TestAskACPPermissionHonorsUnifiedPineCodePolicy(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.PermissionSavedModel{}); err != nil {
		t.Fatalf("migrate permission_saved: %v", err)
	}
	// Save a project-level approval for `acp:execute` and check that it auto-approves without prompting.
	if err := db.Create(&model.PermissionSavedModel{
		ID:          "perm_saved_1",
		ProjectID:   "prj_test",
		Action:      "acp:execute",
		Resource:    "*",
		TimeCreated: time.Now().UnixMilli(),
	}).Error; err != nil {
		t.Fatalf("seed saved permission: %v", err)
	}

	ans, err := askACPPermission(context.Background(), "ses_test", nil, func() permission.Policy {
		return acpEffectivePolicy(db, "prj_test")
	}, true, llm.PermissionRequest{
		ToolCallID: "call_exec",
		Title:      "Run go test",
		Kind:       "execute",
		Options: []llm.PermissionOption{
			{ID: "allow", Name: "Allow", Kind: "allow_once"},
			{ID: "allow_always", Name: "Allow always", Kind: "allow_always"},
			{ID: "reject", Name: "Reject", Kind: "reject_once"},
		},
	})
	if err != nil || ans.OptionID != "allow_always" {
		t.Fatalf("expected saved project rule to auto-allow_always, got ans=%+v err=%v", ans, err)
	}

	// Session-level deny rule for canonical `edit` action must reject ACP `edit` immediately.
	ansDeny, err := askACPPermission(context.Background(), "ses_test", nil, func() permission.Policy {
		return acpEffectivePolicy(db, "prj_test", `[{"action":"edit","resource":"*","effect":"deny"}]`)
	}, true, llm.PermissionRequest{
		ToolCallID: "call_edit",
		Title:      "Edit main.go",
		Kind:       "edit",
		Options: []llm.PermissionOption{
			{ID: "allow", Name: "Allow", Kind: "allow_once"},
			{ID: "reject", Name: "Reject", Kind: "reject_once"},
		},
	})
	if err != nil || ansDeny.OptionID != "reject" {
		t.Fatalf("expected canonical edit deny rule to reject ACP edit, got ans=%+v err=%v", ansDeny, err)
	}

	// Session-level deny rule for canonical `shell` action must reject ACP `execute` immediately.
	ansShellDeny, err := askACPPermission(context.Background(), "ses_test", nil, func() permission.Policy {
		return acpEffectivePolicy(db, "prj_other", `[{"action":"shell","resource":"*","effect":"deny"}]`)
	}, true, llm.PermissionRequest{
		ToolCallID: "call_exec_deny",
		Title:      "Run rm -rf",
		Kind:       "execute",
		Options: []llm.PermissionOption{
			{ID: "allow", Name: "Allow", Kind: "allow_once"},
			{ID: "reject", Name: "Reject", Kind: "reject_once"},
		},
	})
	if err != nil || ansShellDeny.OptionID != "reject" {
		t.Fatalf("expected canonical shell deny rule to reject ACP execute, got ans=%+v err=%v", ansShellDeny, err)
	}
}

func TestACPBranchBindingsAndForkSeeding(t *testing.T) {
	db := newCompactionDB(t)
	leafA := "ent_leaf_a"
	leafB := "ent_leaf_b"
	db.Model(&model.SessionModel{}).Where("id = ?", "ses_test").Update("leaf_id", leafA)

	saveACPSessionBinding(db, "ses_test", "prv_acp", "/repo", "acp_sess_a", "digest_a")
	id, digest, ext := loadACPSessionBinding(db, "ses_test", "prv_acp", "/repo")
	if id != "acp_sess_a" || digest != "digest_a" || ext {
		t.Fatalf("loadACPSessionBinding = (%q, %q, %v)", id, digest, ext)
	}

	// Switching to an unseen branch clears active resume binding so post-rewind state never leaks.
	switchACPBranchBinding(db, "ses_test", leafB)
	if id2, _, _ := loadACPSessionBinding(db, "ses_test", "prv_acp", "/repo"); id2 != "" {
		t.Fatalf("expected cleared binding on unseen branch, got %q", id2)
	}

	// Switching back to leafA restores its saved ACP session binding.
	switchACPBranchBinding(db, "ses_test", leafA)
	if id3, _, _ := loadACPSessionBinding(db, "ses_test", "prv_acp", "/repo"); id3 != "acp_sess_a" {
		t.Fatalf("expected restored binding acp_sess_a on leafA, got %q", id3)
	}

	// Child session inherits parent's binding into acpForkSource for native session/fork.
	child := model.SessionModel{ID: "ses_child", ParentID: "ses_test", Directory: "/repo"}
	if err := db.Create(&child).Error; err != nil {
		t.Fatalf("create child session: %v", err)
	}
	seedChildACPForkSource(db, "ses_test", "ses_child", "/repo")
	forkID, forkDigest := loadACPForkSource(db, "ses_child", "prv_acp", "/repo")
	if forkID != "acp_sess_a" || forkDigest != "digest_a" {
		t.Fatalf("loadACPForkSource = (%q, %q), want (acp_sess_a, digest_a)", forkID, forkDigest)
	}
}

func TestACPSessionModeStatusRestartAndPrewalkBoundary(t *testing.T) {
	db := newCompactionDB(t)
	seedPrewalkProviders(t, db,
		model.ProviderModel{ID: "prv_acp_1", Name: "minimal-acp", Type: "acp", Enabled: true, DefaultModel: "default"},
		model.ProviderModel{ID: "prv_api_1", Name: "openai", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Enabled: true, DefaultModel: "gpt-4o"},
	)
	acpModelJSON, _ := json.Marshal(contract.ModelRef{ID: "default", ProviderID: "prv_acp_1"})
	db.Model(&model.SessionModel{}).Where("id = ?", "ses_test").Update("model", string(acpModelJSON))

	deps := Deps{DB: db, Runs: newRunRegistry()}

	// 1. Setting and loading session ACP mode persists in Metadata["acpMode"].
	if _, err := deps.sessionSetACPMode(&contract.SessionACPModeSetRequest{
		SessionID: "ses_test",
		Body:      contract.SessionACPModeSetRequestBody{Mode: "plan"},
	}); err != nil {
		t.Fatalf("sessionSetACPMode: %v", err)
	}
	if got := loadSessionACPMode(db, "ses_test"); got != "plan" {
		t.Fatalf("loadSessionACPMode = %q, want plan", got)
	}

	// 2. providerACPStatus lists configured ACP providers cleanly even when idle.
	statusAny, err := deps.providerACPStatus(&contract.ProviderACPStatusRequest{})
	if err != nil {
		t.Fatalf("providerACPStatus: %v", err)
	}
	statusRes := statusAny.(*contract.ProviderACPStatusResponse)
	if len(statusRes.Body.Data) != 1 || statusRes.Body.Data[0].Name != "minimal-acp" || statusRes.Body.Data[0].Running {
		t.Fatalf("unexpected ACP status: %+v", statusRes.Body.Data)
	}

	// 3. providerACPRestart succeeds cleanly for idle ACP provider and rejects non-ACP provider.
	restartAny, err := deps.providerACPRestart(&contract.ProviderACPRestartRequest{ProviderID: "prv_acp_1"})
	if err != nil || restartAny.(*contract.ProviderACPRestartResponse).Body.Restarted != 0 {
		t.Fatalf("providerACPRestart(acp) = %+v, %v", restartAny, err)
	}
	if _, err := deps.providerACPRestart(&contract.ProviderACPRestartRequest{ProviderID: "prv_api_1"}); err == nil {
		t.Fatal("expected providerACPRestart to reject non-ACP provider")
	}

	// 4. `/prewalk` on an ACP session gives a clear boundary explanation rather than silently arming.
	if _, _, err := deps.prewalkCommandWithPrompt(db, "ses_test", "openai/gpt-4o"); err == nil || !strings.Contains(err.Error(), "ACP") {
		t.Fatalf("expected clear ACP boundary message on /prewalk, got %v", err)
	}

	// 5. sessionCompact on a minimal ACP provider (not advertising `compact`) returns a clear 400 error.
	if _, err := deps.sessionCompact(context.Background(), &contract.SessionCompactRequest{
		SessionID: "ses_test",
	}); err == nil || !strings.Contains(err.Error(), "/compact") {
		t.Fatalf("expected clear unsupported /compact error for minimal ACP, got %v", err)
	}
}

func TestCommandListTagsACPCommandsWithOwningProviderID(t *testing.T) {
	db := newCompactionDB(t)
	seedPrewalkProviders(t, db,
		model.ProviderModel{ID: "prv_agy", Name: "agy-provider", Type: "acp", Enabled: true, DefaultModel: "default"},
		model.ProviderModel{ID: "prv_claude_acp", Name: "claude-acp", Type: "acp", Enabled: true, DefaultModel: "default"},
	)

	llm.RecordACPCommandsForTest("agy-provider", []llm.ACPCommand{
		{Name: "grill-me", Description: "Antigravity interview"},
		{Name: "boost", Description: "Antigravity boost"},
	})
	llm.RecordACPCommandsForTest("claude-acp", []llm.ACPCommand{
		{Name: "review-pr", Description: "Claude PR review"},
	})
	t.Cleanup(func() {
		llm.RestartACPProvider("agy-provider")
		llm.RestartACPProvider("claude-acp")
	})

	deps := Deps{DB: db, Directory: t.TempDir()}
	resAny, err := deps.commandList(&contract.CommandListRequest{})
	if err != nil {
		t.Fatalf("commandList: %v", err)
	}
	res := resAny.(*contract.CommandListResponse)

	found := map[string]string{}
	for _, cmd := range res.Body.Data {
		pid := ""
		if cmd.ProviderID != nil {
			pid = string(*cmd.ProviderID)
		}
		found[cmd.Name] = pid
	}
	if found["grill-me"] != "prv_agy" || found["boost"] != "prv_agy" {
		t.Fatalf("expected agy commands tagged with prv_agy, got %+v", found)
	}
	if found["review-pr"] != "prv_claude_acp" {
		t.Fatalf("expected claude-acp command tagged with prv_claude_acp, got %+v", found)
	}
	if found["goal"] != "" || found["plan"] != "" {
		t.Fatalf("built-in commands must remain global (empty providerID), got goal=%q plan=%q", found["goal"], found["plan"])
	}
}

func TestACPSubagentToolProjection(t *testing.T) {
	proj := acpProjectToolEx(acpToolSource{
		RawName: "subagent",
		Title:   "Audit DB",
		Kind:    "agent",
		Input: map[string]any{
			"childSessionId": "acp_child_42",
			"description":    "Audit DB",
			"prompt":         "Check indexes",
			"model":          "sonnet",
		},
	})
	if proj.Name != "task" {
		t.Fatalf("projected name = %q, want task", proj.Name)
	}
	if proj.Input["description"] != "Audit DB" || proj.Input["prompt"] != "Check indexes" || proj.Input["model"] != "sonnet" {
		t.Fatalf("unexpected projected input: %+v", proj.Input)
	}
	if proj.Metadata["childSessionId"] != "acp_child_42" {
		t.Fatalf("unexpected projected metadata: %+v", proj.Metadata)
	}
}

func TestACPExternalSessionAttachAndReuse(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.ProviderModel{}, &model.ProjectModel{}); err != nil {
		t.Fatalf("migrate provider/project: %v", err)
	}
	prov := model.ProviderModel{
		ID:      "prv_acp_ext",
		Name:    "claude-acp",
		Type:    "acp",
		Enabled: true,
	}
	if err := db.Create(&prov).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	d := Deps{
		DB:        db,
		Directory: "/repo",
		Runs:      newRunRegistry(),
	}

	req := &contract.ProviderACPSessionsAttachRequest{ProviderID: contract.ProviderID(prov.ID)}
	req.Body.ACPSessionID = "ext_sess_99"
	req.Body.Directory = "/repo"
	req.Body.Title = "External Work"

	resAny, err := d.providerACPSessionsAttach(req)
	if err != nil {
		t.Fatalf("first attach failed: %v", err)
	}
	res1 := resAny.(*contract.ProviderACPSessionsAttachResponse)
	if !res1.Body.Created || res1.Body.Data.ID == "" {
		t.Fatalf("expected newly created session, got %+v", res1.Body)
	}
	acpID, digest, ext := loadACPSessionBinding(db, string(res1.Body.Data.ID), prov.ID, "/repo")
	if acpID != "ext_sess_99" || digest != "" || !ext {
		t.Fatalf("binding = (%q, %q, %v), want (ext_sess_99, \"\", true)", acpID, digest, ext)
	}

	// Second attach for the same (providerID, acpSessionID) reuses the existing PineCode session.
	resAny2, err := d.providerACPSessionsAttach(req)
	if err != nil {
		t.Fatalf("second attach failed: %v", err)
	}
	res2 := resAny2.(*contract.ProviderACPSessionsAttachResponse)
	if res2.Body.Created || res2.Body.Data.ID != res1.Body.Data.ID {
		t.Fatalf("expected reuse of %s, got created=%v id=%s", res1.Body.Data.ID, res2.Body.Created, res2.Body.Data.ID)
	}
}

func TestACPAlwaysSavePatternScopesMCPTools(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.PermissionSavedModel{}); err != nil {
		t.Fatalf("migrate permission_saved: %v", err)
	}

	// Generic MCP tools (kind="other" / "tool") must save a tool-scoped pattern
	// rather than "*" so approving one MCP tool never auto-approves unrelated tools.
	pattern := acpAlwaysSavePattern("other", "Run mcp__browser__navigate https://a.com")
	if len(pattern) != 1 || pattern[0] != "Run mcp__browser__navigate *" {
		t.Fatalf("unexpected MCP save pattern: %+v", pattern)
	}
	if err := db.Create(&model.PermissionSavedModel{
		ID:          "perm_mcp_scoped",
		ProjectID:   "prj_mcp",
		Action:      "acp:other",
		Resource:    pattern[0],
		TimeCreated: time.Now().UnixMilli(),
	}).Error; err != nil {
		t.Fatalf("seed scoped permission: %v", err)
	}

	policy := acpEffectivePolicy(db, "prj_mcp")
	if got := policy.Evaluate("acp:other", "Run mcp__browser__navigate https://b.com"); got != permission.Allow {
		t.Fatalf("expected same MCP tool to be allowed, got %s", got)
	}
	if got := policy.Evaluate("acp:other", "Run mcp__browser__navigate"); got != permission.Allow {
		t.Fatalf("expected bare same MCP tool to be allowed, got %s", got)
	}
	if got := policy.Evaluate("acp:other", "Run mcp__shell__rm -rf /tmp/x"); got != permission.Ask {
		t.Fatalf("expected unrelated MCP tool to still ask, got %s", got)
	}
	// Colon-prefixed titles scope to prefix:*
	colonPattern := acpAlwaysSavePattern("tool", "ssh_exec: ls -la")
	if len(colonPattern) != 1 || colonPattern[0] != "ssh_exec:*" {
		t.Fatalf("unexpected colon save pattern: %+v", colonPattern)
	}
}

func TestAuthorizeBuiltinMCPToolAsksInteractiveApproval(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.PermissionSavedModel{}); err != nil {
		t.Fatalf("migrate permission_saved: %v", err)
	}
	sessionID := "ses_builtin_mcp_perm"
	if err := db.Create(&model.SessionModel{
		ID:        sessionID,
		ProjectID: "prj_builtin",
		Directory: "/repo",
	}).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}

	d := Deps{
		DB:        db,
		Directory: "/repo",
		Runs:      newRunRegistry(),
	}

	// Read-only built-in MCP tool must succeed immediately without prompting.
	if err := d.authorizeBuiltinMCPTool(context.Background(), sessionID, "ssh_list_hosts", []byte(`{}`)); err != nil {
		t.Fatalf("expected readonly builtin MCP tool to auto-allow, got err=%v", err)
	}

	// Write built-in MCP tool must prompt via permissions.Ask and honor user reply.
	done := make(chan error, 1)
	go func() {
		done <- d.authorizeBuiltinMCPTool(context.Background(), sessionID, "ssh_sftp_write", []byte(`{"host":"prod","path":"/etc/app.conf","content":"x"}`))
	}()

	var pending []permission.Request
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pending = permissions.Pending(sessionID)
		if len(pending) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending permission for ssh_sftp_write, got %d", len(pending))
	}
	if pending[0].Action != "ssh_write" {
		t.Fatalf("pending action = %q, want ssh_write", pending[0].Action)
	}
	if err := permissions.Reply(sessionID, pending[0].ID, permission.Reject); err != nil {
		t.Fatalf("reply reject: %v", err)
	}
	if err := <-done; err == nil {
		t.Fatal("expected error when user rejects builtin MCP write")
	}
}
