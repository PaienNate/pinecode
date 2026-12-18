package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	piagent "github.com/PaienNate/pineagent"
	"github.com/PaienNate/pineagent/redact"

	"auth/internal/workspace/tooling"
)

type fakeTool struct {
	name      string
	namespace string
	method    string
	desc      string
	schema    json.RawMessage
	mode      piagent.ToolExecutionMode
	execFn    func(ctx context.Context, args json.RawMessage) (piagent.AgentToolResult, error)
}

func (f *fakeTool) Name() string { return f.name }
func (f *fakeTool) Description() string {
	if f.desc != "" {
		return f.desc
	}
	return "fake tool " + f.name
}
func (f *fakeTool) Parameters() json.RawMessage {
	if len(f.schema) > 0 {
		return f.schema
	}
	return json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)
}
func (f *fakeTool) ExecutionMode() piagent.ToolExecutionMode {
	if f.mode != "" {
		return f.mode
	}
	return piagent.ToolExecutionParallel
}
func (f *fakeTool) PrepareArguments(raw json.RawMessage) json.RawMessage { return raw }
func (f *fakeTool) Execute(ctx context.Context, _ piagent.ToolCall, args json.RawMessage, _ piagent.ToolUpdateFunc) (piagent.AgentToolResult, error) {
	return f.execFn(ctx, args)
}

type fakeNamespacedTool struct {
	*fakeTool
}

func (f *fakeNamespacedTool) ToolNamespace() (string, string) {
	return f.namespace, f.method
}

func TestRunAsyncPromiseAllAndNamespacedMCP(t *testing.T) {
	t.Parallel()

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32

	listIssues := &fakeNamespacedTool{
		fakeTool: &fakeTool{
			name:      "github_list_issues",
			namespace: "github",
			method:    "list_issues",
			desc:      "List GitHub issues",
			mode:      piagent.ToolExecutionParallel,
			execFn: func(_ context.Context, args json.RawMessage) (piagent.AgentToolResult, error) {
				cur := inFlight.Add(1)
				for {
					prev := maxInFlight.Load()
					if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				time.Sleep(40 * time.Millisecond)
				inFlight.Add(-1)

				var in struct {
					Repo string `json:"repo"`
				}
				_ = json.Unmarshal(args, &in)
				return piagent.AgentToolResult{
					Content: []piagent.Content{piagent.TextContent{
						Text: fmt.Sprintf(`[{"repo":%q,"id":1,"open":true},{"repo":%q,"id":2,"open":false}]`, in.Repo, in.Repo),
					}},
				}, nil
			},
		},
	}

	catalog := NewCatalog([]piagent.AgentTool{listIssues})
	var progressSnapshots int
	var mu sync.Mutex

	res := Run(context.Background(), catalog, `
		const [a, b] = await Promise.all([
			mcp.github.list_issues({ repo: "alpha" }),
			github.list_issues({ repo: "beta" }),
		]);
		console.log("fetched", a.length, b.length);
		return [...a, ...b].filter(i => i.open).map(i => i.repo + "#" + i.id);
	`, Options{
		Timeout: 5 * time.Second,
		OnProgress: func(_ map[string]any) {
			mu.Lock()
			progressSnapshots++
			mu.Unlock()
		},
	})

	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if maxInFlight.Load() < 2 {
		t.Fatalf("expected Promise.all parallel calls to overlap, maxInFlight=%d", maxInFlight.Load())
	}
	if !strings.Contains(res.Output, "fetched 2 2") {
		t.Fatalf("expected console log in output, got: %q", res.Output)
	}
	if !strings.Contains(res.Output, `["alpha#1","beta#1"]`) {
		t.Fatalf("expected filtered JSON return value, got: %q", res.Output)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("expected 2 recorded toolCalls, got %d", len(res.ToolCalls))
	}
	for _, c := range res.ToolCalls {
		if c.Tool != "github.list_issues" || c.Status != "completed" {
			t.Fatalf("unexpected call record: %+v", c)
		}
	}
	if progressSnapshots < 2 {
		t.Fatalf("expected live progress snapshots, got %d", progressSnapshots)
	}
}

func TestRunSerializesSequentialTools(t *testing.T) {
	t.Parallel()

	var active atomic.Int32
	var overlap atomic.Bool

	editTool := &fakeTool{
		name: "edit",
		mode: piagent.ToolExecutionSequential,
		execFn: func(_ context.Context, args json.RawMessage) (piagent.AgentToolResult, error) {
			if active.Add(1) > 1 {
				overlap.Store(true)
			}
			time.Sleep(25 * time.Millisecond)
			active.Add(-1)
			details, _ := json.Marshal(map[string]any{
				"files": []map[string]any{{"file": "a.go", "additions": 1, "deletions": 0, "status": "modified"}},
			})
			return piagent.AgentToolResult{
				Content: []piagent.Content{piagent.TextContent{Text: "edited"}},
				Details: details,
			}, nil
		},
	}

	catalog := NewCatalog([]piagent.AgentTool{editTool})
	res := Run(context.Background(), catalog, `
		await Promise.all([edit({ path: "a.go" }), edit({ path: "b.go" })]);
		return "ok";
	`, Options{Timeout: 5 * time.Second})

	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if overlap.Load() {
		t.Fatalf("sequential tools overlapped during Promise.all")
	}
	if len(res.Files) != 2 {
		t.Fatalf("expected 2 aggregated file diffs, got %d", len(res.Files))
	}
}

func TestRunInfiniteLoopInterruptedByTimeout(t *testing.T) {
	t.Parallel()

	start := time.Now()
	res := Run(context.Background(), NewCatalog(nil), `while (true) {}`, Options{
		Timeout: 200 * time.Millisecond,
	})
	elapsed := time.Since(start)

	if res.Error == "" {
		t.Fatalf("expected timeout error for infinite loop")
	}
	if !strings.Contains(res.Error, "timed out") {
		t.Fatalf("expected timeout message, got: %q", res.Error)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("infinite loop took too long to interrupt: %v", elapsed)
	}
}

func TestRunMemoryLimitProtectsHost(t *testing.T) {
	t.Parallel()

	res := Run(context.Background(), NewCatalog(nil), `
		const chunks = [];
		for (let i = 0; i < 10000; i++) {
			chunks.push("x".repeat(65536));
		}
		return chunks.length;
	`, Options{
		Timeout:          5 * time.Second,
		MemoryLimitBytes: 8 << 20, // 8 MiB
	})

	if res.Error == "" {
		t.Fatalf("expected memory limit error")
	}
	if !strings.Contains(strings.ToLower(res.Error), "memory") {
		t.Fatalf("expected memory limit error message, got: %q", res.Error)
	}
}

func TestRunDisallowsEvalAndFunctionConstructor(t *testing.T) {
	t.Parallel()

	res1 := Run(context.Background(), NewCatalog(nil), `return eval("1 + 1")`, Options{Timeout: 2 * time.Second})
	if res1.Error == "" {
		t.Fatalf("expected eval() to be blocked by WithoutCodeGeneration")
	}

	res2 := Run(context.Background(), NewCatalog(nil), `return new Function("return 1")()`, Options{Timeout: 2 * time.Second})
	if res2.Error == "" {
		t.Fatalf("expected new Function() to be blocked by WithoutCodeGeneration")
	}
}

func TestRunBeforeCallEnforcesPermissionsAndBlocksExecution(t *testing.T) {
	t.Parallel()

	var called atomic.Bool
	shellTool := &fakeTool{
		name: "shell",
		mode: piagent.ToolExecutionSequential,
		execFn: func(_ context.Context, _ json.RawMessage) (piagent.AgentToolResult, error) {
			called.Store(true)
			return piagent.AgentToolResult{Content: []piagent.Content{piagent.TextContent{Text: "ran"}}}, nil
		},
	}

	catalog := NewCatalog([]piagent.AgentTool{shellTool})
	res := Run(context.Background(), catalog, `await shell({ command: "rm -rf /" })`, Options{
		Timeout: 3 * time.Second,
		BeforeCall: func(_ context.Context, call piagent.ToolCall, _ json.RawMessage) error {
			if call.Name == "shell" {
				return errors.New("blocked by policy")
			}
			return nil
		},
	})

	if called.Load() {
		t.Fatalf("inner tool Execute should never run when BeforeCall blocks")
	}
	if !strings.Contains(res.Error, "blocked by policy") {
		t.Fatalf("expected policy block error, got: %q", res.Error)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Status != "error" {
		t.Fatalf("expected single errored call record, got: %+v", res.ToolCalls)
	}
}

func TestRunRedactsSecretsInOutputAndLogs(t *testing.T) {
	t.Parallel()

	secret := "sk-proj-TestSecretTokenValue1234567890abcdef"
	redact.Default().SetSource("test-codemode", []redact.SecretEntry{{Name: "API_KEY", Value: secret}})
	defer redact.Default().SetSource("test-codemode", nil)

	echoTool := &fakeTool{
		name: "echo",
		execFn: func(_ context.Context, _ json.RawMessage) (piagent.AgentToolResult, error) {
			return piagent.AgentToolResult{
				Content: []piagent.Content{piagent.TextContent{Text: "token=" + secret}},
			}, nil
		},
	}

	res := Run(context.Background(), NewCatalog([]piagent.AgentTool{echoTool}), `
		const v = await echo({ token: "`+secret+`" });
		console.log("seen:", v);
		return v;
	`, Options{Timeout: 3 * time.Second})

	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if strings.Contains(res.Output, secret) {
		t.Fatalf("secret leaked into sandbox output: %q", res.Output)
	}
	if len(res.ToolCalls) == 1 {
		if got, _ := res.ToolCalls[0].Input["token"].(string); strings.Contains(got, secret) {
			t.Fatalf("secret leaked into recorded toolCall input: %q", got)
		}
	}
}

func TestSearchToolAndSchemaToTS(t *testing.T) {
	t.Parallel()

	t1 := &fakeNamespacedTool{
		fakeTool: &fakeTool{
			name:      "github_create_issue",
			namespace: "github",
			method:    "create_issue",
			desc:      "Create a new issue in a repository",
			schema: json.RawMessage(`{
				"type": "object",
				"required": ["repo", "title"],
				"properties": {
					"repo": {"type": "string", "description": "owner/name"},
					"title": {"type": "string"},
					"labels": {"type": "array", "items": {"type": "string"}}
				}
			}`),
		},
	}
	t2 := &fakeNamespacedTool{
		fakeTool: &fakeTool{
			name:      "postgres_query",
			namespace: "postgres",
			method:    "query",
			desc:      "Execute read-only SQL query",
		},
	}

	catalog := NewCatalog([]piagent.AgentTool{t1, t2})
	metaTools := NewTools(catalog, nil, Options{})
	if len(metaTools) != 2 || metaTools[0].Name() != SearchToolName || metaTools[1].Name() != ExecuteToolName {
		t.Fatalf("unexpected meta tools: %+v", metaTools)
	}

	res, err := metaTools[0].Execute(context.Background(), piagent.ToolCall{ID: "s1", Name: SearchToolName},
		json.RawMessage(`{"query":"issue"}`), nil)
	if err != nil || res.IsError {
		t.Fatalf("search failed: err=%v res=%+v", err, res)
	}
	text, _ := extractContent(res.Content)
	if !strings.Contains(text, "mcp.github.create_issue") || !strings.Contains(text, "repo: string") || !strings.Contains(text, "labels?: string[]") {
		t.Fatalf("unexpected search output:\n%s", text)
	}
	if strings.Contains(text, "postgres.query") {
		t.Fatalf("unrelated tool leaked into search output:\n%s", text)
	}
}

func TestWrapLoadoutModes(t *testing.T) {
	t.Parallel()

	builtins := []piagent.AgentTool{
		&fakeTool{name: "read"},
		&fakeTool{name: "edit"},
		&fakeTool{name: "shell"},
		&fakeTool{name: "question"},
		&fakeTool{name: "todowrite"},
		&fakeTool{name: "skill"},
	}
	mcps := make([]piagent.AgentTool, 0, 150)
	for i := range 150 {
		mcps = append(mcps, &fakeNamespacedTool{
			fakeTool: &fakeTool{
				name:      fmt.Sprintf("srv_tool_%d", i),
				namespace: "srv",
				method:    fmt.Sprintf("tool_%d", i),
			},
		})
	}

	if _, ok := WrapLoadout(ModeOff, builtins, mcps, nil, Options{}); ok {
		t.Fatalf("expected ModeOff to return ok=false")
	}

	if _, ok := WrapLoadout(ModeMCP, builtins, nil, nil, Options{}); ok {
		t.Fatalf("expected ModeMCP with 0 MCP tools to return ok=false")
	}

	mcpOut, ok := WrapLoadout(ModeMCP, builtins, mcps, nil, Options{})
	if !ok {
		t.Fatalf("expected ModeMCP with MCP tools to wrap")
	}
	// 6 built-ins + 2 codemode meta tools (150 MCP tools collapsed into 2!)
	if len(mcpOut) != len(builtins)+2 {
		t.Fatalf("expected %d tools in ModeMCP, got %d", len(builtins)+2, len(mcpOut))
	}

	fullOut, ok := WrapLoadout(ModeFull, builtins, mcps, nil, Options{})
	if !ok {
		t.Fatalf("expected ModeFull to wrap")
	}
	// Only question, todowrite, skill stay direct + 2 codemode meta tools = 5
	if len(fullOut) != 5 {
		t.Fatalf("expected 5 tools in ModeFull, got %d", len(fullOut))
	}

	// PlanMode should keep built-ins direct even when ModeFull is configured.
	planOut, ok := WrapLoadout(ModeFull, builtins, mcps, &tooling.Env{PlanMode: true}, Options{})
	if !ok {
		t.Fatalf("expected PlanMode + ModeFull with MCPs to fall back to ModeMCP")
	}
	if len(planOut) != len(builtins)+2 {
		t.Fatalf("expected built-ins kept direct during PlanMode, got %d tools", len(planOut))
	}
}
