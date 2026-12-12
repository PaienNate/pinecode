package piagent

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type effectTestTool struct {
	name   string
	effect func(raw json.RawMessage) ToolEffect
	run    func(ctx context.Context, call ToolCall) (AgentToolResult, error)
}

func (t *effectTestTool) Name() string                                       { return t.name }
func (t *effectTestTool) Description() string                                { return t.name }
func (t *effectTestTool) Parameters() json.RawMessage                        { return json.RawMessage(`{"type":"object"}`) }
func (t *effectTestTool) ExecutionMode() ToolExecutionMode                   { return ToolExecutionSequential }
func (t *effectTestTool) PrepareArguments(r json.RawMessage) json.RawMessage { return r }
func (t *effectTestTool) DeclareEffect(r json.RawMessage) ToolEffect         { return t.effect(r) }
func (t *effectTestTool) Execute(ctx context.Context, call ToolCall, _ json.RawMessage, _ ToolUpdateFunc) (AgentToolResult, error) {
	return t.run(ctx, call)
}

func TestEffectSchedulerRunsDisjointWritesConcurrentlyAndSerializesConflicts(t *testing.T) {
	t.Parallel()

	var concurrent atomic.Int32
	var maxConcurrent atomic.Int32
	var mu sync.Mutex
	var events []string
	record := func(s string) {
		mu.Lock()
		events = append(events, s)
		mu.Unlock()
	}

	writeTool := &effectTestTool{
		name: "write",
		effect: func(raw json.RawMessage) ToolEffect {
			var args struct{ Path string }
			_ = json.Unmarshal(raw, &args)
			return ToolEffect{Kind: ToolEffectWrite, Paths: []string{args.Path}}
		},
		run: func(_ context.Context, call ToolCall) (AgentToolResult, error) {
			cur := concurrent.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			record("start:" + call.ID)
			time.Sleep(40 * time.Millisecond)
			record("end:" + call.ID)
			concurrent.Add(-1)
			return AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}, nil
		},
	}

	execTool := &effectTestTool{
		name: "shell",
		effect: func(_ json.RawMessage) ToolEffect {
			return ToolEffect{Kind: ToolEffectExec}
		},
		run: func(_ context.Context, call ToolCall) (AgentToolResult, error) {
			record("start:" + call.ID)
			time.Sleep(10 * time.Millisecond)
			record("end:" + call.ID)
			return AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}, nil
		},
	}

	assistant := AssistantMessage{
		Content: ContentList{
			ToolCall{ID: "w_a1", Name: "write", Arguments: json.RawMessage(`{"path":"/repo/a.go"}`)},
			ToolCall{ID: "w_b1", Name: "write", Arguments: json.RawMessage(`{"path":"/repo/b.go"}`)},
			ToolCall{ID: "w_a2", Name: "write", Arguments: json.RawMessage(`{"path":"/repo/a.go"}`)},
			ToolCall{ID: "exec1", Name: "shell", Arguments: json.RawMessage(`{}`)},
		},
	}

	ctx := AgentContext{Tools: []AgentTool{writeTool, execTool}}
	batch, err := executeToolCalls(context.Background(), ctx, assistant, AgentLoopConfig{ToolExecution: ToolExecutionParallel}, func(AgentEvent) error { return nil })
	if err != nil {
		t.Fatalf("executeToolCalls: %v", err)
	}
	if len(batch.messages) != 4 {
		t.Fatalf("got %d results, want 4", len(batch.messages))
	}
	if maxConcurrent.Load() < 2 {
		t.Fatalf("expected disjoint writes w_a1 and w_b1 to overlap, maxConcurrent=%d", maxConcurrent.Load())
	}

	indexOf := func(ev string) int {
		for i, got := range events {
			if got == ev {
				return i
			}
		}
		return -1
	}
	if indexOf("end:w_a1") > indexOf("start:w_a2") {
		t.Fatalf("same-file writes w_a1 and w_a2 overlapped: %v", events)
	}
	if indexOf("end:w_a2") > indexOf("start:exec1") || indexOf("end:w_b1") > indexOf("start:exec1") {
		t.Fatalf("exec1 started before prior writes completed: %v", events)
	}
}
