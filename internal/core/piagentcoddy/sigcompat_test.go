package piagentcoddy

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/llm"
)

type sigTestProvider struct {
	calls        atomic.Int32
	lastMessages []llm.Message
}

func (p *sigTestProvider) Name() string { return "sig-test" }
func (p *sigTestProvider) Complete(context.Context, []llm.Message, []llm.ToolDefinition) (*llm.Response, error) {
	return nil, errors.New("unused")
}
func (p *sigTestProvider) Stream(_ context.Context, msgs []llm.Message, _ []llm.ToolDefinition, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
	p.calls.Add(1)
	p.lastMessages = msgs
	for _, m := range msgs {
		if m.ReasoningSignature != "" {
			return nil, errors.New("400 Bad Request: invalid thinking_signature for this route")
		}
	}
	onChunk(llm.StreamChunk{TextDelta: "ok"})
	return &llm.Response{Content: "ok"}, nil
}

func TestRouteThinkingSignatureCompatibilityLearning(t *testing.T) {
	prov := &sigTestProvider{}
	ref := piagent.ModelRef{
		ID:       "claude-test-sig-compat",
		Provider: "proxy-sig-test",
		BaseURL:  "http://127.0.0.1:9999/v1",
	}
	msgs := []llm.Message{
		{Role: llm.RoleAssistant, Content: "prev", Reasoning: "think", ReasoningSignature: "sig_abc"},
		{Role: llm.RoleUser, Content: "next"},
	}

	s := newStream(context.Background(), prov, ref, msgs, nil, piagent.StreamOptions{})
	var gotDone bool
	for {
		ev, err := s.Next()
		if err != nil {
			t.Fatalf("unexpected stream error: %v", err)
		}
		if ev.Type == "done" {
			gotDone = true
			break
		}
	}
	if !gotDone {
		t.Fatalf("expected done event after automatic signature strip retry")
	}
	if prov.calls.Load() != 2 {
		t.Fatalf("expected 2 provider calls on first hit (fail + stripped retry), got %d", prov.calls.Load())
	}
	if !isSignatureIncompatible(ref) {
		t.Fatalf("expected route to be learned as signature-incompatible")
	}

	// Second turn skips the failing signed call immediately (only 1 call).
	s2 := newStream(context.Background(), prov, ref, msgs, nil, piagent.StreamOptions{})
	for {
		ev, err := s2.Next()
		if err != nil {
			t.Fatalf("second stream error: %v", err)
		}
		if ev.Type == "done" {
			break
		}
	}
	if prov.calls.Load() != 3 {
		t.Fatalf("expected learned route to succeed in 1 call (total 3), got %d", prov.calls.Load())
	}
}
