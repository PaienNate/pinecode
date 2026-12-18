package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/workspace/hashline"
	"auth/internal/workspace/tooling"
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

// ExecutionMode implements piagent.AgentTool. Read-only tools may run in
// parallel; mutating, shell, and interactive tools run sequentially unless
// scheduled via DeclareEffect.
func (t *Tool) ExecutionMode() piagent.ToolExecutionMode {
	switch t.Tool.Definition.Name {
	case "read", "grep", "glob", "ls", "list", "websearch", "webfetch", "canvas_inspect", "todoread", "skill", "session_search", "session_read", "memory_search", "memory_read", "lsp_goto_definition", "lsp_find_references", "lsp_diagnostics":
		return piagent.ToolExecutionParallel
	default:
		return piagent.ToolExecutionSequential
	}
}

// DeclareEffect implements piagent.EffectDeclarer so disjoint file writes and
// reads can run in parallel while same-file accesses and shell/exec calls
// automatically serialize.
func (t *Tool) DeclareEffect(raw json.RawMessage) piagent.ToolEffect {
	cwd := ""
	if t.Env != nil {
		cwd = t.Env.CWD
	}
	resolvePath := func(p string) string {
		p = strings.TrimSpace(p)
		if p == "" {
			return ""
		}
		if strings.HasPrefix(p, "local://") && t.Env != nil && t.Env.LocalDir != "" {
			return filepath.Clean(filepath.Join(t.Env.LocalDir, strings.TrimPrefix(p, "local://")))
		}
		if !filepath.IsAbs(p) && cwd != "" {
			return filepath.Clean(filepath.Join(cwd, p))
		}
		return filepath.Clean(p)
	}

	var fields struct {
		Path   string `json:"path"`
		File   string `json:"file"`
		Input  string `json:"input"`
		Source string `json:"source"`
		From   string `json:"from"`
		Dest   string `json:"dest"`
		To     string `json:"to"`
	}
	_ = json.Unmarshal(raw, &fields)

	singlePath := func() []string {
		p := fields.Path
		if p == "" {
			p = fields.File
		}
		if r := resolvePath(p); r != "" {
			return []string{r}
		}
		return nil
	}

	switch t.Tool.Definition.Name {
	case "read", "lsp_goto_definition", "lsp_find_references", "lsp_diagnostics":
		paths := singlePath()
		return piagent.ToolEffect{Kind: piagent.ToolEffectRead, Paths: paths, Global: len(paths) == 0}
	case "grep", "glob", "ls", "list":
		paths := singlePath()
		if len(paths) > 0 {
			return piagent.ToolEffect{Kind: piagent.ToolEffectRead, Paths: paths}
		}
		return piagent.ToolEffect{Kind: piagent.ToolEffectRead, Global: true}
	case "websearch", "webfetch", "canvas_inspect", "todoread", "skill", "session_search", "session_read", "memory_search", "memory_read":
		return piagent.ToolEffect{Kind: piagent.ToolEffectRead}
	case "write", "apply_patch", "touch", "mkdir", "rm", "rmdir":
		paths := singlePath()
		return piagent.ToolEffect{Kind: piagent.ToolEffectWrite, Paths: paths, Global: len(paths) == 0}
	case "edit":
		if strings.TrimSpace(fields.Input) != "" {
			patch, err := hashline.Parse(fields.Input)
			if err != nil || len(patch.Sections) == 0 {
				return piagent.ToolEffect{Kind: piagent.ToolEffectWrite, Global: true}
			}
			paths := make([]string, 0, len(patch.Sections))
			for _, sec := range patch.Sections {
				if r := resolvePath(sec.Path); r != "" {
					paths = append(paths, r)
				}
				for _, op := range sec.Ops {
					if op.Kind == hashline.OpMove {
						if r := resolvePath(op.Dest); r != "" {
							paths = append(paths, r)
						}
					}
				}
			}
			return piagent.ToolEffect{Kind: piagent.ToolEffectWrite, Paths: paths, Global: len(paths) == 0}
		}
		paths := singlePath()
		return piagent.ToolEffect{Kind: piagent.ToolEffectWrite, Paths: paths, Global: len(paths) == 0}
	case "mv":
		var paths []string
		for _, candidate := range []string{fields.Source, fields.From, fields.Dest, fields.To} {
			if r := resolvePath(candidate); r != "" {
				paths = append(paths, r)
			}
		}
		return piagent.ToolEffect{Kind: piagent.ToolEffectWrite, Paths: paths, Global: len(paths) == 0}
	default:
		return piagent.ToolEffect{Kind: piagent.ToolEffectExec}
	}
}

// PrepareArguments implements piagent.AgentTool: arguments are validated
// against the schema after this, and none of the ported tools rewrites them.
func (t *Tool) PrepareArguments(raw json.RawMessage) json.RawMessage { return raw }

const (
	maxToolDetailsBytes     = 64 * 1024
	maxToolImagesPerCall    = 4
	maxToolImageBase64Bytes = 10 * 1024 * 1024
)

func capToolDetails(raw json.RawMessage) json.RawMessage {
	if len(raw) <= maxToolDetailsBytes {
		return raw
	}
	return json.RawMessage(fmt.Sprintf(`{"truncated":true,"bytes":%d}`, len(raw)))
}

// Execute implements piagent.AgentTool.
//
// A tool failure is reported as an error result rather than a returned error:
// the model is told what went wrong and may retry, and the turn survives.
func (t *Tool) Execute(
	ctx context.Context,
	call piagent.ToolCall,
	args json.RawMessage,
	onUpdate piagent.ToolUpdateFunc,
) (piagent.AgentToolResult, error) {
	var callEnv *tooling.Env
	var attached []piagent.Content
	var attachedImageBytes int
	var omittedImages int
	if t.Env != nil {
		copied := *t.Env
		copied.ToolCallID = call.ID
		copied.Details = map[string]any{}
		if onUpdate != nil {
			copied.OnProgress = func(progress map[string]any) {
				if encoded, err := json.Marshal(progress); err == nil {
					onUpdate(piagent.AgentToolResult{Details: encoded})
				}
			}
		}
		parentAttach := t.Env.AttachImage
		copied.AttachImage = func(name, mimeType string, data []byte) error {
			if parentAttach != nil {
				if err := parentAttach(name, mimeType, data); err != nil {
					return err
				}
			}
			encoded := base64.StdEncoding.EncodeToString(data)
			if len(attached) >= maxToolImagesPerCall || attachedImageBytes+len(encoded) > maxToolImageBase64Bytes {
				omittedImages++
				return nil
			}
			attachedImageBytes += len(encoded)
			attached = append(attached, piagent.ImageContent{
				Data:     encoded,
				MIMEType: mimeType,
				Name:     name,
			})
			return nil
		}
		callEnv = &copied
	}

	out, err := t.Tool.Execute(ctx, string(args), callEnv)
	var details json.RawMessage
	if callEnv != nil && len(callEnv.Details) > 0 {
		if encoded, mErr := json.Marshal(callEnv.Details); mErr == nil {
			details = capToolDetails(encoded)
		}
	}
	if err != nil {
		errText := tooling.ApplyOutputLimitError(err, t.Tool.Definition.Name, callEnv).Error()
		if trimmed := strings.TrimRight(out, "\n"); strings.TrimSpace(trimmed) != "" {
			limited := strings.TrimRight(tooling.ApplyOutputLimit(trimmed, t.Tool.Definition.Name, callEnv), "\n")
			errText = limited + "\n\n" + errText
		}
		return piagent.AgentToolResult{
			Content: piagent.ContentList{piagent.TextContent{Text: errText}},
			Details: details,
			IsError: true,
		}, nil
	}

	text := tooling.ApplyOutputLimit(out, t.Tool.Definition.Name, callEnv)
	if omittedImages > 0 {
		text += fmt.Sprintf("\n[%d additional image(s) omitted to stay within request payload limits]", omittedImages)
	}
	content := piagent.ContentList{piagent.TextContent{
		Text: text,
	}}
	content = append(content, attached...)
	return piagent.AgentToolResult{
		Content: content,
		Details: details,
	}, nil
}

// RequiresPermission reports whether a call needs the user's approval before it
// runs. The permission layer reads this once tools carry a policy.
func (t *Tool) RequiresPermission() bool { return t.Tool.RequiresPermission }
