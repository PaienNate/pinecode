package codemode

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/workspace/tooling"
)

const (
	// ExecuteToolName is the wire name recognized by session-ui timeline renderers.
	ExecuteToolName = "execute"
	// SearchToolName is the wire name recognized by session-ui facts/timeline renderers.
	SearchToolName = "codemode_search"

	// ModeOff disables Codemode (default).
	ModeOff = "off"
	// ModeMCP keeps built-in coding tools direct and routes MCP tools into Codemode.
	ModeMCP = "mcp"
	// ModeFull routes both built-in tools (except interactive/plan gates) and MCP tools into Codemode.
	ModeFull = "full"

	maxDetailsBytes = 64 * 1024
)

// NormalizeMode validates and normalizes a configured Codemode mode string.
func NormalizeMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ModeMCP:
		return ModeMCP
	case ModeFull:
		return ModeFull
	default:
		return ModeOff
	}
}

// WrapLoadout transforms a session's built-in and MCP tool lists according to
// the active Codemode mode:
//   - "off":  returns nil, nil, false (caller keeps normal flat loadout).
//   - "mcp":  keeps built-ins direct; routes all MCP tools into `execute` + `codemode_search`
//     (no-op when mcpTools is empty).
//   - "full": keeps interactive/turn-gate tools (`question`, `propose`, `todowrite`, `skill`)
//     direct and routes all other built-ins + MCP tools into `execute` + `codemode_search`.
//     While plan mode is active (`env.PlanMode`), built-ins stay direct so the plan surface
//     remains intact.
func WrapLoadout(
	mode string,
	builtinTools []piagent.AgentTool,
	mcpTools []piagent.AgentTool,
	env *tooling.Env,
	opts Options,
) ([]piagent.AgentTool, bool) {
	mode = NormalizeMode(mode)
	if mode == ModeOff {
		return nil, false
	}

	if env != nil && env.PlanMode && mode == ModeFull {
		// Plan mode relies on a restricted direct read-only surface (`enterPlanToolSurface`).
		// Fall back to MCP-only Codemode while planning; full mode resumes once approved.
		mode = ModeMCP
	}

	switch mode {
	case ModeMCP:
		if len(mcpTools) == 0 {
			return nil, false
		}
		catalog := NewCatalog(mcpTools)
		if catalog.Len() == 0 {
			return nil, false
		}
		out := make([]piagent.AgentTool, 0, len(builtinTools)+2)
		out = append(out, builtinTools...)
		out = append(out, NewTools(catalog, env, opts)...)
		return out, true

	case ModeFull:
		direct := make([]piagent.AgentTool, 0, 6)
		sandboxed := make([]piagent.AgentTool, 0, len(builtinTools)+len(mcpTools))
		for _, tool := range builtinTools {
			if keepDirectInFullMode(tool.Name()) {
				direct = append(direct, tool)
			} else {
				sandboxed = append(sandboxed, tool)
			}
		}
		sandboxed = append(sandboxed, mcpTools...)
		catalog := NewCatalog(sandboxed)
		if catalog.Len() == 0 {
			return nil, false
		}
		out := make([]piagent.AgentTool, 0, len(direct)+2)
		out = append(out, direct...)
		out = append(out, NewTools(catalog, env, opts)...)
		return out, true

	default:
		return nil, false
	}
}

func keepDirectInFullMode(name string) bool {
	switch name {
	case "question", "propose", "todowrite", "todo_write", "skill", "subagent":
		return true
	default:
		return false
	}
}

// NewTools builds the `codemode_search` and `execute` meta-tools backed by catalog.
func NewTools(catalog *Catalog, env *tooling.Env, opts Options) []piagent.AgentTool {
	return []piagent.AgentTool{
		&searchTool{catalog: catalog, env: env},
		&executeTool{catalog: catalog, env: env, opts: opts},
	}
}

// searchTool implements `codemode_search` for discovering sandboxed tools and
// their TypeScript parameter signatures on demand.
type searchTool struct {
	catalog *Catalog
	env     *tooling.Env
}

func (t *searchTool) Name() string { return SearchToolName }

func (t *searchTool) Description() string {
	return fmt.Sprintf(
		"Search tools available inside the JavaScript `execute` sandbox and inspect their TypeScript parameter signatures. Available namespaces: %s. Pass an empty query to list tools.",
		t.catalog.NamespaceSummary(),
	)
}

var searchSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"query": {
			"type": "string",
			"description": "Keywords, namespace, or tool name to search for. Empty string lists available tools."
		},
		"namespace": {
			"type": "string",
			"description": "Optional namespace filter (e.g. an MCP server name or 'tools')."
		},
		"limit": {
			"type": "integer",
			"description": "Maximum number of tools to return (default 20, max 50)."
		}
	}
}`)

func (t *searchTool) Parameters() json.RawMessage                          { return searchSchema }
func (t *searchTool) ExecutionMode() piagent.ToolExecutionMode             { return piagent.ToolExecutionParallel }
func (t *searchTool) PrepareArguments(raw json.RawMessage) json.RawMessage { return raw }

func (t *searchTool) DeclareEffect(_ json.RawMessage) piagent.ToolEffect {
	return piagent.ToolEffect{Kind: piagent.ToolEffectRead}
}

func (t *searchTool) Execute(
	_ context.Context,
	_ piagent.ToolCall,
	args json.RawMessage,
	_ piagent.ToolUpdateFunc,
) (piagent.AgentToolResult, error) {
	var in struct {
		Query     string `json:"query"`
		Namespace string `json:"namespace"`
		Limit     int    `json:"limit"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &in)
	}

	matches := t.catalog.Search(in.Query, in.Namespace, in.Limit)
	details, _ := json.Marshal(map[string]any{
		"matches": len(matches),
		"total":   t.catalog.Len(),
	})

	if len(matches) == 0 {
		return piagent.AgentToolResult{
			Content: []piagent.Content{piagent.TextContent{
				Text: fmt.Sprintf("No sandbox tools matched query %q. Available namespaces: %s.", in.Query, t.catalog.NamespaceSummary()),
			}},
			Details: details,
		}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Found %d of %d sandbox tools (namespaces: %s):\n", len(matches), t.catalog.Len(), t.catalog.NamespaceSummary())
	for _, entry := range matches {
		b.WriteByte('\n')
		fmt.Fprintf(&b, "### %s\n", entry.DisplayTool)
		if entry.Description != "" {
			b.WriteString(entry.Description)
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "```ts\nawait %s(args: %s): Promise<unknown>\n```\n", entry.CallExpr, entry.TypeScript)
	}

	out := tooling.ApplyOutputLimit(strings.TrimSpace(b.String()), SearchToolName, t.env)
	return piagent.AgentToolResult{
		Content: []piagent.Content{piagent.TextContent{Text: out}},
		Details: details,
	}, nil
}

// executeTool implements `execute`, running async ES2023 JavaScript in QuickJS
// with access to all catalogued tools.
type executeTool struct {
	catalog *Catalog
	env     *tooling.Env
	opts    Options
}

func (t *executeTool) Name() string { return ExecuteToolName }

func (t *executeTool) Description() string {
	return fmt.Sprintf(
		"Run an async ES2023 JavaScript script in an isolated QuickJS sandbox to orchestrate tools in one turn (supports async/await, Promise.all, filtering/transforming large payloads, and console.log). Available namespaces: %s. Call `codemode_search` first if you need exact tool signatures. Tools that return JSON objects/arrays resolve directly to JS values; plain-text tools resolve to strings. Return the concise final value with `return ...`.",
		t.catalog.NamespaceSummary(),
	)
}

var executeSchema = json.RawMessage(`{
	"type": "object",
	"required": ["code"],
	"properties": {
		"code": {
			"type": "string",
			"description": "Async ES2023 JavaScript body to run inside the sandbox. Use await and Promise.all(...) to call tools, console.log(...) for logs, and return <value> to return the final result."
		},
		"timeout": {
			"type": "integer",
			"description": "Optional timeout in seconds (default 60, max 300)."
		}
	}
}`)

func (t *executeTool) Parameters() json.RawMessage { return executeSchema }
func (t *executeTool) ExecutionMode() piagent.ToolExecutionMode {
	return piagent.ToolExecutionSequential
}
func (t *executeTool) PrepareArguments(raw json.RawMessage) json.RawMessage { return raw }

func (t *executeTool) DeclareEffect(_ json.RawMessage) piagent.ToolEffect {
	return piagent.ToolEffect{Kind: piagent.ToolEffectExec}
}

func (t *executeTool) Execute(
	ctx context.Context,
	call piagent.ToolCall,
	args json.RawMessage,
	onUpdate piagent.ToolUpdateFunc,
) (piagent.AgentToolResult, error) {
	var in struct {
		Code    string `json:"code"`
		Timeout int    `json:"timeout"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return piagent.AgentToolResult{
			Content: []piagent.Content{piagent.TextContent{Text: fmt.Sprintf("invalid execute arguments: %v", err)}},
			IsError: true,
		}, nil
	}

	callOpts := t.opts
	callOpts.ParentCallID = call.ID
	if in.Timeout > 0 {
		callOpts.Timeout = time.Duration(in.Timeout) * time.Second
	}
	if t.env != nil && callOpts.BeforeCall == nil && t.env.BeforeInnerToolCall != nil {
		gate := t.env.BeforeInnerToolCall
		callOpts.BeforeCall = func(callCtx context.Context, subCall piagent.ToolCall, subArgs json.RawMessage) error {
			return gate(callCtx, subCall.ID, subCall.Name, subArgs)
		}
	}
	if onUpdate != nil {
		callOpts.OnProgress = func(progress map[string]any) {
			if encoded, err := json.Marshal(progress); err == nil {
				onUpdate(piagent.AgentToolResult{Details: capDetails(encoded)})
			}
		}
	}

	res := Run(ctx, t.catalog, in.Code, callOpts)

	detailsMap := map[string]any{
		"toolCalls": res.ToolCalls,
	}
	if len(res.Files) > 0 {
		detailsMap["files"] = res.Files
	}
	if res.Error != "" {
		detailsMap["error"] = true
	}
	var details json.RawMessage
	if encoded, err := json.Marshal(detailsMap); err == nil {
		details = capDetails(encoded)
	}

	if res.Error != "" {
		msg := res.Error
		if res.Output != "" {
			msg = res.Output + "\nError: " + res.Error
		}
		msg = tooling.ApplyOutputLimit(msg, ExecuteToolName, t.env)
		return piagent.AgentToolResult{
			Content: []piagent.Content{piagent.TextContent{Text: msg}},
			Details: details,
			IsError: true,
		}, nil
	}

	text := res.Output
	if text == "" {
		text = "(script completed with no output)"
	}
	text = tooling.ApplyOutputLimit(text, ExecuteToolName, t.env)

	content := make([]piagent.Content, 0, 1+len(res.Images))
	content = append(content, piagent.TextContent{Text: text})
	for _, img := range res.Images {
		content = append(content, img)
	}

	return piagent.AgentToolResult{
		Content: content,
		Details: details,
	}, nil
}

func capDetails(raw json.RawMessage) json.RawMessage {
	if len(raw) <= maxDetailsBytes {
		return raw
	}
	// Preserve `toolCalls` count and error flag even when huge payloads overflow.
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil {
		slim := map[string]any{"truncated": true, "bytes": len(raw)}
		if calls, ok := obj["toolCalls"].([]any); ok {
			slimCalls := make([]map[string]any, 0, len(calls))
			for _, c := range calls {
				if m, ok := c.(map[string]any); ok {
					slimCalls = append(slimCalls, map[string]any{
						"tool":   m["tool"],
						"status": m["status"],
					})
				}
			}
			slim["toolCalls"] = slimCalls
		}
		if errFlag, ok := obj["error"]; ok {
			slim["error"] = errFlag
		}
		if encoded, err := json.Marshal(slim); err == nil && len(encoded) <= maxDetailsBytes {
			return encoded
		}
	}
	return json.RawMessage(fmt.Sprintf(`{"truncated":true,"bytes":%d}`, len(raw)))
}
