package tools

import (
	"context"
	"encoding/json"

	"auth/internal/piagent"
	"auth/internal/tooling"
)

// Tool adapts one ported tool to the agent's tool interface.
//
// The ported tools share a function-shaped contract (JSON arguments in, text
// out) because that is what the reference implementation uses. The agent wants a
// named interface with a schema and an update callback, so this type is the one
// place that bridges them.
type Tool struct {
	Tool *tooling.Tool
	Env  *tooling.Env
}

// Name implements piagent.AgentTool.
func (t *Tool) Name() string { return t.Tool.Definition.Name }

// Description implements piagent.AgentTool.
func (t *Tool) Description() string { return t.Tool.Definition.Description }

// Parameters implements piagent.AgentTool.
func (t *Tool) Parameters() json.RawMessage {
	encoded, err := json.Marshal(t.Tool.Definition.InputSchema)
	if err != nil {
		// A schema that cannot be encoded would hide the tool from the model; an
		// empty object schema still lets it be called and fail loudly.
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return encoded
}

// ExecutionMode implements piagent.AgentTool. Every ported read tool is
// read-only, so a batch of them may run together.
func (t *Tool) ExecutionMode() piagent.ToolExecutionMode { return piagent.ToolExecutionParallel }

// PrepareArguments implements piagent.AgentTool: arguments are validated
// against the schema after this, and none of the ported tools rewrites them.
func (t *Tool) PrepareArguments(raw json.RawMessage) json.RawMessage { return raw }

// Execute implements piagent.AgentTool.
//
// A tool failure is reported as an error result rather than a returned error:
// the model is told what went wrong and may retry, and the turn survives.
func (t *Tool) Execute(
	_ context.Context,
	_ piagent.ToolCall,
	args json.RawMessage,
	_ piagent.ToolUpdateFunc,
) (piagent.AgentToolResult, error) {
	out, err := t.Tool.Execute(context.Background(), string(args), t.Env)
	if err != nil {
		return piagent.AgentToolResult{
			Content: piagent.ContentList{piagent.TextContent{Text: tooling.ApplyOutputLimitError(err, t.Tool.Definition.Name, t.Env).Error()}},
			IsError: true,
		}, nil
	}

	return piagent.AgentToolResult{
		Content: piagent.ContentList{piagent.TextContent{
			Text: tooling.ApplyOutputLimit(out, t.Tool.Definition.Name, t.Env),
		}},
	}, nil
}

// RequiresPermission reports whether a call needs the user's approval before it
// runs. The permission layer reads this once tools carry a policy.
func (t *Tool) RequiresPermission() bool { return t.Tool.RequiresPermission }
