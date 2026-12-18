package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/workspace/tooling"
)

// emptyObjectSchema is what a tool without a usable schema is offered as.
//
// It is not a lie that hides a problem: a call with no arguments still reaches
// the server, which then answers with its own message naming what it wanted. An
// empty schema is better than dropping the tool, which would leave the model
// unable to do what the reader asked and no one able to see why.
var emptyObjectSchema = json.RawMessage(`{"type":"object","properties":{}}`)

// Tool adapts one MCP tool to the agent's tool interface.
//
// This type is the whole integration. The loop asks it the same six questions it
// asks a built-in tool — name, description, schema, execution mode, argument
// preparation, execute — and cannot tell the difference. Nothing about MCP
// reaches internal/piagent, and nothing there has to change for a new server to
// appear.
type Tool struct {
	pool *Pool
	// dir is the workspace the session runs in, which decides declaration,
	// trust and the working directory of the server.
	dir string
	// info is the tool as the server listed it.
	info ToolInfo
	// env is the turn's environment: output limits, the session directory to
	// save a binary into, and whether the model can take a picture.
	env *tooling.Env
}

// Tools builds the adapters for every tool one directory offers.
//
// The caller adds them to the turn's loadout beside the built-in ones; there is
// no second registry and no second execution path.
func Tools(pool *Pool, dir string, env *tooling.Env) []piagent.AgentTool {
	return adapt(pool, dir, env, nil, true)
}

// ToolsWithin adapts only the declarations picks name; no picks means no tools.
//
// This is the seam a role's clearance passes through. It is a separate function
// from Tools rather than a nil-means-everything argument, because "a role that
// named nothing gets nothing" and "an unrestricted session gets everything" are
// the two cases this design turns on, and one function cannot say both without
// the caller guessing.
func ToolsWithin(pool *Pool, dir string, env *tooling.Env, picks []Pick) []piagent.AgentTool {
	return adapt(pool, dir, env, picks, false)
}

// adapt builds the agent tools for the declarations the pool reports.
//
// everything selects the whole catalog; otherwise the picks filter it, matched
// on the (server, tool) pair before any name is composed.
func adapt(pool *Pool, dir string, env *tooling.Env, picks []Pick, everything bool) []piagent.AgentTool {
	if pool == nil || dir == "" {
		return nil
	}

	infos := pool.Tools(dir)
	if !everything {
		infos = pickTools(infos, picks)
		if len(infos) == 0 {
			return nil
		}
	}

	out := make([]piagent.AgentTool, 0, len(infos))
	for _, info := range infos {
		out = append(out, &Tool{pool: pool, dir: dir, info: info, env: env})
	}
	return out
}

// Name implements piagent.AgentTool.
//
// The name is composed here once. No later code parses it back into a server and
// a tool, which is what keeps a native tool whose name happens to look like an
// MCP one from being routed to a server that never declared it.
func (t *Tool) Name() string { return ToolName(t.info.Server, t.info.Name) }

// ToolNamespace exposes the server and original tool name so Codemode can bind
// this tool under a structured JS namespace (e.g. `mcp.<server>.<tool>`) without
// reverse-parsing the flattened wire name.
func (t *Tool) ToolNamespace() (string, string) { return t.info.Server, t.info.Name }

// Description implements piagent.AgentTool.
func (t *Tool) Description() string { return t.info.Description }

// Parameters implements piagent.AgentTool.
func (t *Tool) Parameters() json.RawMessage {
	if len(t.info.Schema) == 0 {
		return emptyObjectSchema
	}
	return t.info.Schema
}

// ExecutionMode implements piagent.AgentTool.
//
// A tool the server marked read-only or idempotent may run beside another one.
// Everything else runs alone: two writes to the same project racing each other is
// a state nobody can reason about afterwards.
func (t *Tool) ExecutionMode() piagent.ToolExecutionMode {
	if t.info.ReadOnly || t.info.Idempotent {
		return piagent.ToolExecutionParallel
	}
	return piagent.ToolExecutionSequential
}

// PrepareArguments implements piagent.AgentTool: the arguments go to the server
// as the model wrote them.
func (t *Tool) PrepareArguments(raw json.RawMessage) json.RawMessage { return raw }

// Execute implements piagent.AgentTool.
//
// A failure — a server that is gone, a tool that refused, a reply that could not
// be read — comes back as an error result and never as a Go error: the model is
// told what went wrong and may try something else, and the turn survives. That is
// the same contract the built-in tools keep.
func (t *Tool) Execute(
	ctx context.Context,
	_ piagent.ToolCall,
	args json.RawMessage,
	_ piagent.ToolUpdateFunc,
) (piagent.AgentToolResult, error) {
	name := t.Name()

	result, err := t.pool.Call(ctx, t.dir, t.info.Server, t.info.Name, args)
	if err != nil {
		return piagent.AgentToolResult{
			Content: piagent.ContentList{piagent.TextContent{
				Text: tooling.ApplyOutputLimit(err.Error(), name, t.env),
			}},
			IsError: true,
		}, nil
	}

	return t.result(name, result), nil
}

// maxStructuredDetailBytes bounds MCP structuredContent stored in tool result
// details so a huge JSON payload cannot bloat SQLite entries or SSE events.
const maxStructuredDetailBytes = 64 * 1024

func capStructuredDetail(raw json.RawMessage) json.RawMessage {
	if len(raw) <= maxStructuredDetailBytes {
		return raw
	}
	return json.RawMessage(fmt.Sprintf(`{"truncated":true,"bytes":%d}`, len(raw)))
}

// result converts what the server answered into the loop's result type.
func (t *Tool) result(name string, out reply) piagent.AgentToolResult {
	if out.isError {
		// The server said the call failed. Folding that into ordinary text would
		// present a broken call as a successful one, which is the bug that makes
		// an agent retry nothing and report success.
		text := joinText(out.parts)
		if text == "" {
			text = "MCP tool returned an error"
		}
		return piagent.AgentToolResult{
			Content: piagent.ContentList{piagent.TextContent{
				Text: tooling.ApplyOutputLimit(text, name, t.env),
			}},
			Details: capStructuredDetail(out.structured),
			IsError: true,
		}
	}

	const (
		maxMCPImagesPerCall    = 4
		maxMCPImageBase64Bytes = 10 * 1024 * 1024
	)
	texts := make([]string, 0, len(out.parts))
	blocks := make(piagent.ContentList, 0, len(out.parts))
	imageBase64Bytes := 0
	omittedImages := 0

	for _, part := range out.parts {
		switch part.kind {
		case partText:
			texts = append(texts, part.text)
		case partImage:
			if block, note, ok := t.image(part); ok {
				imgBytes := 0
				if img, isImg := block.(piagent.ImageContent); isImg {
					imgBytes = len(img.Data)
				}
				if len(blocks) >= maxMCPImagesPerCall || imageBase64Bytes+imgBytes > maxMCPImageBase64Bytes {
					omittedImages++
					texts = append(texts, t.describeBinary(name, part))
				} else {
					imageBase64Bytes += imgBytes
					blocks = append(blocks, block)
				}
			} else {
				texts = append(texts, note)
			}
		default:
			texts = append(texts, t.describeBinary(name, part))
		}
	}
	if omittedImages > 0 {
		texts = append(texts, fmt.Sprintf("[%d additional image(s) omitted to stay within request payload limits]", omittedImages))
	}

	content := make(piagent.ContentList, 0, len(blocks)+1)
	if len(texts) > 0 {
		joined := joinLines(texts)
		content = append(content, piagent.TextContent{
			Text: tooling.ApplyOutputLimit(joined, name, t.env),
		})
	}
	content = append(content, blocks...)

	if len(content) == 0 {
		content = append(content, piagent.TextContent{Text: "(the MCP tool returned nothing)"})
	}

	return piagent.AgentToolResult{Content: content, Details: capStructuredDetail(out.structured)}
}
