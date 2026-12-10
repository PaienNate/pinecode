package llm

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"
)

func TestACPV2InitializeAndCapsParsing(t *testing.T) {
	raw := json.RawMessage(`{
		"protocolVersion": 2,
		"info": {"name": "claude-agent-acp", "version": "1.2.3"},
		"capabilities": {
			"session": {
				"prompt": {"image": {}, "audio": {}, "embeddedContext": {}},
				"mcp": {"stdio": {}, "http": {}, "acp": {}},
				"delete": {},
				"fork": {},
				"additionalDirectories": {}
			}
		},
		"authMethods": [{"methodId": "oauth", "name": "OAuth"}]
	}`)

	initResp, err := decodeACPInitialize(raw)
	if err != nil {
		t.Fatalf("decodeACPInitialize failed: %v", err)
	}
	if initResp.ProtocolVersion != 2 {
		t.Fatalf("protocolVersion = %d, want 2", initResp.ProtocolVersion)
	}
	if initResp.AgentInfo == nil || initResp.AgentInfo.Name != "claude-agent-acp" {
		t.Fatalf("agentInfo = %+v, want claude-agent-acp", initResp.AgentInfo)
	}

	caps := parseACPCaps(raw, initResp)
	if !caps.list || !caps.delete || !caps.fork || !caps.resume || !caps.close || !caps.additionalDirs {
		t.Fatalf("unexpected session caps: %+v", caps)
	}
	if !caps.stdioMCP || !caps.httpMCP || !caps.acpMCP {
		t.Fatalf("unexpected mcp caps: %+v", caps)
	}
	if !caps.image || !caps.audio || !caps.embeddedContext {
		t.Fatalf("unexpected prompt caps: %+v", caps)
	}

	exts := matchACPExtensions(initResp, nil)
	foundClaude := false
	for _, ext := range exts {
		if ext.Name() == "claude" {
			foundClaude = true
		}
	}
	if !foundClaude {
		t.Fatalf("expected claude flavor to match claude-agent-acp")
	}
}

func TestMainstreamACPFlavors(t *testing.T) {
	t.Run("claude async subagent", func(t *testing.T) {
		ext := claudeACPExtension{}
		if !ext.Match(acpsdk.InitializeResponse{AgentInfo: &acpsdk.Implementation{Name: "claude-code-acp"}}, nil) {
			t.Fatal("expected claude match")
		}
		tool := &acpToolState{
			id:       "tc_1",
			name:     "Agent",
			status:   "completed",
			rawInput: json.RawMessage(`{"prompt":"audit auth","description":"Audit auth","model":"sonnet","run_in_background":true}`),
		}
		if !ext.ToolOutlivesPrompt(tool) {
			t.Fatal("expected background Agent tool to outlive prompt")
		}
		sub, ok := ext.ExtractToolSubagent(tool)
		if !ok {
			t.Fatal("expected subagent extraction")
		}
		if sub.Status != "running" || sub.Title != "Audit auth" || sub.Model != "sonnet" {
			t.Fatalf("unexpected subagent: %+v", sub)
		}
	})

	t.Run("copilot background subagent", func(t *testing.T) {
		ext := copilotACPExtension{}
		tool := &acpToolState{
			id:       "tc_2",
			status:   "completed",
			rawInput: json.RawMessage(`{"agent_type":"explore","prompt":"find callers","description":"Explore","mode":"background"}`),
		}
		if !ext.ToolOutlivesPrompt(tool) {
			t.Fatal("expected background copilot agent to outlive prompt")
		}
		sub, ok := ext.ExtractToolSubagent(tool)
		if !ok || sub.Status != "running" || sub.ChildSessionID != "copilot-task:tc_2" {
			t.Fatalf("unexpected copilot subagent: ok=%v %+v", ok, sub)
		}
	})

	t.Run("devin normalization and plan_bypass filter", func(t *testing.T) {
		ext := devinACPExtension{}
		tool := &acpToolState{
			id:    "tc_3",
			title: "Tool",
			meta: map[string]any{
				"cognition.ai/inferenceToolName": "grep_search",
				"cognition.ai/subagent_started": map[string]any{
					"agentId": "devin_sub_1",
					"title":   "Investigate",
					"task":    "check logs",
				},
			},
		}
		ext.NormalizeToolCall(tool)
		if tool.title != "grep_search" {
			t.Fatalf("normalized title = %q, want grep_search", tool.title)
		}
		sub, ok := ext.ExtractToolSubagent(tool)
		if !ok || sub.ChildSessionID != "devin_sub_1" || sub.Status != "running" {
			t.Fatalf("unexpected devin subagent: ok=%v %+v", ok, sub)
		}
		filtered := ext.FilterPermissionOptions(acpPermissionRequest{
			Options: []acpPermissionOption{
				{OptionID: "plan_bypass", Kind: "allow_once"},
				{OptionID: "allow_1", Kind: "allow_once"},
			},
		})
		if len(filtered) != 1 || filtered[0].OptionID != "allow_1" {
			t.Fatalf("expected plan_bypass stripped, got %+v", filtered)
		}
	})
}

func TestACPV2StreamingEventsAndSubagents(t *testing.T) {
	var chunks []StreamChunk
	var notices []ACPNotice
	var subagents []ACPSubagentUpdate
	var states []ACPStateUpdate
	var usageUsed int

	st := newACPStreamState(func(c StreamChunk) { chunks = append(chunks, c) })
	st.sessionID = "sess_parent"
	st.onNotice = func(n ACPNotice) { notices = append(notices, n) }
	st.onSubagent = func(ev ACPSubagentUpdate) { subagents = append(subagents, ev) }
	st.onStateChange = func(sc ACPStateUpdate) { states = append(states, sc) }
	st.onContextUsage = func(used, _ int) { usageUsed = used }

	// 1. ACP v2 plan_update nested under plan.entries
	st.update(acpSessionUpdate{
		SessionUpdate: "plan_update",
		Plan: &acpPlanUpdate{
			Entries: []acpPlanEntry{{Content: "Step 1", Status: "in_progress"}},
		},
	})
	if len(chunks) == 0 || chunks[0].AgentTool == nil || chunks[0].AgentTool.Kind != "plan" {
		t.Fatalf("expected plan tool chunk from v2 plan_update, got %+v", chunks)
	}

	// 2. compaction_summary_chunk + compaction_update
	st.update(acpSessionUpdate{
		SessionUpdate: "compaction_summary_chunk",
		CompactionID:  "cmp_1",
		Content:       json.RawMessage(`{"type":"text","text":"Kept core context."}`),
	})
	st.update(acpSessionUpdate{
		SessionUpdate: "compaction_update",
		CompactionID:  "cmp_1",
		Status:        "completed",
	})
	if len(notices) != 1 || !strings.Contains(notices[0].Description, "Kept core context.") {
		t.Fatalf("expected compaction summary notice, got %+v", notices)
	}

	// 3. terminal_update + terminal_output_chunk
	exitZero := 0
	st.update(acpSessionUpdate{
		SessionUpdate: "terminal_update",
		TerminalID:    "t1",
		Command:       "go test ./...",
	})
	st.update(acpSessionUpdate{
		SessionUpdate: "terminal_output_chunk",
		TerminalID:    "t1",
		Data:          "PASS\n",
	})
	st.update(acpSessionUpdate{
		SessionUpdate: "terminal_update",
		TerminalID:    "t1",
		ExitStatus:    &acpTerminalExitStatus{ExitCode: &exitZero},
	})
	last := chunks[len(chunks)-1]
	if last.AgentTool == nil || last.AgentTool.ID != "term_t1" || last.AgentTool.Status != "completed" || !strings.Contains(last.AgentTool.Output, "PASS") {
		t.Fatalf("unexpected terminal tool chunk: %+v", last.AgentTool)
	}

	// 4. state_update with usage
	st.update(acpSessionUpdate{
		SessionUpdate: "state_update",
		State:         json.RawMessage(`"idle"`),
		StopReason:    "end_turn",
		Usage:         &acpUpdateUsage{TotalTokens: 12345},
	})
	if len(states) != 1 || states[0].State != "idle" || states[0].StopReason != "end_turn" || usageUsed != 12345 {
		t.Fatalf("unexpected state_update result: states=%+v usage=%d", states, usageUsed)
	}

	// 5. subagent_update + session_message
	st.update(acpSessionUpdate{
		SessionUpdate: "subagent_update",
		SessionID:     "sess_child_1",
		Title:         "Research DB",
		State:         json.RawMessage(`{"state":"running"}`),
	})
	st.update(acpSessionUpdate{
		SessionUpdate:      "session_message",
		SenderSessionID:    "sess_parent",
		RecipientSessionID: "sess_child_1",
		Content:            json.RawMessage(`[{"type":"text","text":"Check schema"}]`),
	})
	st.update(acpSessionUpdate{
		SessionUpdate: "subagent_update",
		SessionID:     "sess_child_1",
		State:         json.RawMessage(`{"state":"idle","stopReason":"end_turn"}`),
	})
	if len(subagents) != 3 {
		t.Fatalf("expected 3 subagent events, got %d: %+v", len(subagents), subagents)
	}
	if subagents[1].Prompt != "Check schema" || subagents[2].Status != "completed" {
		t.Fatalf("unexpected subagent progression: %+v", subagents)
	}
	last = chunks[len(chunks)-1]
	if last.AgentTool == nil || last.AgentTool.Kind != "agent" || last.AgentTool.ID != "subagent_sess_child_1" || last.AgentTool.Status != "completed" {
		t.Fatalf("expected synthetic subagent tool chunk, got %+v", last.AgentTool)
	}
}

type fakeACPBridge struct {
	id           string
	disconnected []string
	closed       bool
}

func (f *fakeACPBridge) ServerID() string   { return f.id }
func (f *fakeACPBridge) ServerName() string { return "pinecode" }
func (f *fakeACPBridge) Connect(_ context.Context, serverID string) (string, error) {
	return "conn_" + serverID, nil
}
func (f *fakeACPBridge) Message(_ context.Context, _, method string, _ []byte) (any, error) {
	return map[string]any{"echo": method}, nil
}
func (f *fakeACPBridge) Notify(_ context.Context, _, _ string, _ []byte) error { return nil }
func (f *fakeACPBridge) Disconnect(_ context.Context, connID string) error {
	f.disconnected = append(f.disconnected, connID)
	return nil
}
func (f *fakeACPBridge) Close() { f.closed = true }

func TestACPMCPPayloadAndBridgeRouter(t *testing.T) {
	bridge := &fakeACPBridge{id: "pinecode"}
	proc := &acpProcess{
		init: acpsdk.InitializeResponse{ProtocolVersion: 2},
		caps: acpParsedCaps{
			stdioMCP: true,
			httpMCP:  true,
			sseMCP:   true,
			acpMCP:   true,
		},
		mcpBridge: newACPMCPBridgeRouter(),
	}
	proc.mcpBridge.register(bridge)

	payload := proc.acpMCPServersPayload(&Conversation{
		MCPBridge: bridge,
		MCPServers: []ACPMCPServer{
			{Name: "local-fs", Transport: "stdio", Command: "/usr/bin/mcp-fs", Args: []string{"--ro"}, Env: map[string]string{"A": "1"}},
			{Name: "remote-http", Transport: "http", URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer x"}},
			{Name: "remote-sse", Transport: "sse", URL: "https://example.com/sse"},
		},
	})
	if len(payload) != 4 {
		t.Fatalf("expected 4 MCP servers (acp + stdio + http + sse), got %d: %+v", len(payload), payload)
	}
	first := payload[0].(map[string]any)
	if first["type"] != "acp" || first["serverId"] != "pinecode" {
		t.Fatalf("unexpected first MCP entry: %+v", first)
	}
	stdio := payload[1].(map[string]any)
	if stdio["type"] != "stdio" || stdio["command"] != "/usr/bin/mcp-fs" {
		t.Fatalf("unexpected stdio MCP entry: %+v", stdio)
	}

	// Test router lifecycle
	connResp, reqErr := proc.mcpBridge.connect(t.Context(), acpMCPConnectRequest{ServerID: "pinecode"})
	if reqErr != nil || connResp.ConnectionID != "conn_pinecode" {
		t.Fatalf("connect failed: resp=%+v err=%+v", connResp, reqErr)
	}
	msgResp, reqErr := proc.mcpBridge.message(t.Context(), acpMCPMessageRequest{ConnectionID: connResp.ConnectionID, Method: "tools/list"})
	if reqErr != nil {
		t.Fatalf("message failed: %+v", reqErr)
	}
	if m, ok := msgResp.(map[string]any); !ok || m["echo"] != "tools/list" {
		t.Fatalf("unexpected message response: %+v", msgResp)
	}
	if _, reqErr := proc.mcpBridge.disconnect(t.Context(), acpMCPDisconnectRequest{ConnectionID: connResp.ConnectionID}); reqErr != nil {
		t.Fatalf("disconnect failed: %+v", reqErr)
	}
	if len(bridge.disconnected) != 1 || bridge.disconnected[0] != "conn_pinecode" {
		t.Fatalf("expected disconnect callback, got %+v", bridge.disconnected)
	}
	proc.mcpBridge.closeAll()
	if !bridge.closed {
		t.Fatal("expected closeAll to close registered bridge")
	}
}
