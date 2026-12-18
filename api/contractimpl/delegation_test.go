package contractimpl

import (
	"context"
	"encoding/json"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/workspace/tools/subagent"
)

func TestDelegationCarriesCancelAndTranscript(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runner := func(c context.Context, _ subagent.Request) (subagent.Result, error) {
		if c.Err() != context.Canceled {
			t.Error("delegation lost parent cancellation")
		}
		return subagent.Result{Status: "failed", TranscriptID: "ses_child"}, nil
	}
	tool := delegationTool(runner, nil)
	result, err := tool.Execute(ctx, piagent.ToolCall{}, json.RawMessage(`{"description":"test","prompt":"hello"}`), nil)
	var meta struct {
		SessionID string `json:"sessionID"`
	}
	if err != nil || json.Unmarshal(result.Details, &meta) != nil || meta.SessionID != "ses_child" {
		t.Fatalf("result details=%s, error=%v", result.Details, err)
	}
}

func TestStoredDelegationKeepsChildLink(t *testing.T) {
	message := &contract.SessionMessageAssistant{Content: []contract.SessionMessageAssistantContent{contentOf(contract.SessionMessageAssistantTool{Name: "subagent"})}}
	applyToolResult([]contract.SessionMessageInfo{info(message)}, toolRef{}, map[string]any{"details": map[string]any{"sessionID": "ses_child"}}, 0)
	tool := message.Content[0].Value.(contract.SessionMessageAssistantTool)
	state := tool.State.Value.(contract.SessionMessageToolStateCompleted)
	if state.Metadata["sessionID"].Value != "ses_child" {
		t.Fatalf("metadata: %v", state.Metadata)
	}
}
