package llm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestACPToolInputPreservesValidJSONWhenLarge(t *testing.T) {
	largeBody := strings.Repeat("x", 40*1024)
	raw, err := json.Marshal(map[string]any{
		"Path":        "/home/pinenut/proj/large.go",
		"Target":      "oldLine()",
		"Replacement": largeBody,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	got := acpToolInput(raw)
	if len(got) > acpToolInputMax {
		t.Fatalf("len(got) = %d, exceeds acpToolInputMax (%d)", len(got), acpToolInputMax)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("acpToolInput produced invalid JSON: %v", err)
	}
	if parsed["Path"] != "/home/pinenut/proj/large.go" {
		t.Fatalf("Path = %v, want /home/pinenut/proj/large.go", parsed["Path"])
	}
	if parsed["Target"] != "oldLine()" {
		t.Fatalf("Target = %v, want oldLine()", parsed["Target"])
	}
	rep, _ := parsed["Replacement"].(string)
	if !strings.Contains(rep, "more bytes") {
		t.Fatalf("expected Replacement to be individually trimmed, got len=%d", len(rep))
	}
}

func TestACPStreamStatePlanAndDiffs(t *testing.T) {
	var chunks []StreamChunk
	st := newACPStreamState(func(c StreamChunk) { chunks = append(chunks, c) })
	st.cwd = "/home/pinenut/proj"

	// Native ACP plan update -> synthetic plan tool call
	st.update(acpSessionUpdate{
		SessionUpdate: "plan",
		Entries: []acpPlanEntry{
			{Content: "Read files", Status: "completed"},
			{Content: "Edit code", Status: "in_progress"},
		},
	})
	if len(chunks) != 1 || chunks[0].AgentTool == nil {
		t.Fatalf("expected 1 plan chunk, got %+v", chunks)
	}
	if chunks[0].AgentTool.Kind != "plan" || chunks[0].AgentTool.ID != "plan_1" {
		t.Fatalf("unexpected plan tool: %+v", chunks[0].AgentTool)
	}

	// Tool call with structured diff + locations
	diffBlock, _ := json.Marshal(map[string]any{
		"type":    "diff",
		"path":    "/home/pinenut/proj/a.go",
		"oldText": "a\n",
		"newText": "b\n",
	})
	contentRaw, _ := json.Marshal([]json.RawMessage{diffBlock})
	st.update(acpSessionUpdate{
		SessionUpdate: "tool_call",
		ToolCallID:    "tc_edit",
		Title:         "Edit a.go",
		Kind:          "edit",
		Status:        "completed",
		Locations:     []acpToolLocation{{Path: "/home/pinenut/proj/a.go"}},
		Content:       contentRaw,
	})
	if len(chunks) != 2 || chunks[1].AgentTool == nil {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
	tc := chunks[1].AgentTool
	if len(tc.Locations) != 1 || tc.Locations[0] != "/home/pinenut/proj/a.go" {
		t.Fatalf("locations = %+v", tc.Locations)
	}
	if len(tc.Diffs) != 1 || tc.Diffs[0].OldText != "a\n" || tc.Diffs[0].NewText != "b\n" {
		t.Fatalf("diffs = %+v", tc.Diffs)
	}
}
