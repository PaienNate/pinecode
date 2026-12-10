package doctor

import (
	"context"
	"path/filepath"
	"testing"

	"auth/internal/llm"
)

type stubProvider struct {
	onCall func(messages []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error)
}

func (s stubProvider) Complete(_ context.Context, messages []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	return s.onCall(messages, tools)
}

func (s stubProvider) Stream(_ context.Context, messages []llm.Message, tools []llm.ToolDefinition, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
	resp, err := s.onCall(messages, tools)
	if err == nil && resp != nil && onChunk != nil && resp.Content != "" {
		onChunk(llm.StreamChunk{TextDelta: resp.Content})
	}
	return resp, err
}

func TestProberAllChecksPass(t *testing.T) {
	p := Prober{
		Model: "prv_1/test-model",
		Provider: stubProvider{onCall: func(messages []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
			switch len(tools) {
			case 0:
				if len(messages) > 0 && messages[0].Role == llm.RoleSystem {
					return &llm.Response{Content: "PINECODE_OK", InputTokens: 10, OutputTokens: 2}, nil
				}
				return &llm.Response{Content: "OK", InputTokens: 8, OutputTokens: 1}, nil
			case 1:
				return &llm.Response{
					ToolCalls:    []llm.ToolCall{{ID: "c1", Name: "echo_ping", InputJSON: `{"message":"hello"}`}},
					InputTokens:  20,
					OutputTokens: 10,
				}, nil
			default:
				return &llm.Response{
					ToolCalls: []llm.ToolCall{
						{ID: "c1", Name: "alpha_ping", InputJSON: `{"label":"a"}`},
						{ID: "c2", Name: "beta_ping", InputJSON: `{"label":"b"}`},
					},
					InputTokens:  30,
					OutputTokens: 15,
				}, nil
			}
		}},
	}

	rep := p.Run(context.Background())
	if !rep.AllOK {
		t.Fatalf("expected AllOK=true, checks=%+v", rep.Checks)
	}
	if len(rep.Checks) != 4 {
		t.Fatalf("checks = %d, want 4", len(rep.Checks))
	}
	if rep.Usage.InputTokens != 68 || rep.Usage.OutputTokens != 28 {
		t.Fatalf("usage = %+v, want 68/28", rep.Usage)
	}

	store := NewStore(filepath.Join(t.TempDir(), "doctor.json"))
	if err := store.Save(rep); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded := NewStore(store.path).List()
	if len(reloaded) != 1 || reloaded[0].Model != rep.Model || !reloaded[0].AllOK {
		t.Fatalf("reloaded = %+v", reloaded)
	}
}

func TestProberSkipsParallelWhenSingleToolFails(t *testing.T) {
	p := Prober{
		Model: "prv_1/no-tools",
		Provider: stubProvider{onCall: func(messages []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
			if len(messages) > 0 && messages[0].Role == llm.RoleSystem && len(tools) == 0 {
				return &llm.Response{Content: "PINECODE_OK"}, nil
			}
			return &llm.Response{Content: "OK"}, nil
		}},
	}
	rep := p.Run(context.Background())
	if rep.AllOK {
		t.Fatal("expected AllOK=false when tool call fails")
	}
	if !rep.Checks[3].Skipped || rep.Checks[3].OK {
		t.Fatalf("parallel check = %+v, want skipped+failed", rep.Checks[3])
	}
}
