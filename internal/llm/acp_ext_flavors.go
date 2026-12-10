package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	acpsdk "github.com/coder/acp-go-sdk"
)

func init() {
	RegisterACPExtension(claudeACPExtension{})
	RegisterACPExtension(opencodeACPExtension{})
	RegisterACPExtension(codexACPExtension{})
	RegisterACPExtension(kimiACPExtension{})
	RegisterACPExtension(copilotACPExtension{})
	RegisterACPExtension(devinACPExtension{})
}

func acpAgentNameLower(init acpsdk.InitializeResponse) string {
	if init.AgentInfo == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(init.AgentInfo.Name))
}

func acpDecodeMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

func acpMapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func acpMapBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

// ---------------------------------------------------------------------------
// Claude Code ACP (`claude-agent-acp` / `claude-code-acp`)
// ---------------------------------------------------------------------------

type claudeACPExtension struct {
	BaseACPExtension
}

func (claudeACPExtension) Name() string { return "claude" }

func (claudeACPExtension) Match(init acpsdk.InitializeResponse, _ map[string]any) bool {
	return strings.Contains(acpAgentNameLower(init), "claude")
}

func (claudeACPExtension) AcceptsUnadvertisedStdioMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return true
}

func isClaudeSubagentTool(t *acpToolState) bool {
	if t == nil {
		return false
	}
	name := strings.TrimSpace(t.name)
	if name == "" {
		name = strings.TrimSpace(t.title)
	}
	return name == "Agent" || name == "Task"
}

func isClaudeAsyncSubagent(t *acpToolState) bool {
	if !isClaudeSubagentTool(t) {
		return false
	}
	in := acpDecodeMap(t.rawInput)
	if acpMapBool(in, "run_in_background") {
		return true
	}
	if cc, ok := t.meta["claudeCode"].(map[string]any); ok {
		if tr, ok := cc["toolResponse"].(map[string]any); ok {
			if acpMapBool(tr, "isAsync") {
				return true
			}
		}
	}
	return false
}

func (claudeACPExtension) ToolOutlivesPrompt(t *acpToolState) bool {
	return isClaudeAsyncSubagent(t)
}

func (claudeACPExtension) ExtractToolSubagent(t *acpToolState) (ACPSubagentUpdate, bool) {
	if !isClaudeSubagentTool(t) {
		return ACPSubagentUpdate{}, false
	}
	in := acpDecodeMap(t.rawInput)
	prompt := acpMapString(in, "prompt")
	if prompt == "" {
		return ACPSubagentUpdate{}, false
	}
	bg := isClaudeAsyncSubagent(t)
	status := "running"
	switch strings.ToLower(strings.TrimSpace(t.status)) {
	case "failed", "error":
		status = "failed"
	case "completed", "done":
		if !bg {
			status = "completed"
		}
	case "cancelled", "canceled":
		status = "cancelled"
	}
	return ACPSubagentUpdate{
		ChildSessionID: t.id,
		ToolCallID:     t.id,
		Title:          acpMapString(in, "description"),
		Prompt:         prompt,
		Model:          acpMapString(in, "model"),
		Status:         status,
	}, true
}

// ---------------------------------------------------------------------------
// OpenCode ACP (`opencode acp`)
// ---------------------------------------------------------------------------

type opencodeACPExtension struct {
	BaseACPExtension
}

func (opencodeACPExtension) Name() string { return "opencode" }

func (opencodeACPExtension) Match(init acpsdk.InitializeResponse, _ map[string]any) bool {
	return strings.Contains(acpAgentNameLower(init), "opencode")
}

func (opencodeACPExtension) AcceptsUnadvertisedStdioMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return true
}

func (opencodeACPExtension) AcceptsUnadvertisedHTTPMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return true
}

// ---------------------------------------------------------------------------
// Codex ACP (`codex-acp`)
// ---------------------------------------------------------------------------

type codexACPExtension struct {
	BaseACPExtension
}

func (codexACPExtension) Name() string { return "codex" }

func (codexACPExtension) Match(init acpsdk.InitializeResponse, _ map[string]any) bool {
	return strings.Contains(acpAgentNameLower(init), "codex")
}

func (codexACPExtension) AcceptsUnadvertisedStdioMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return true
}

func (codexACPExtension) NormalizeToolCall(t *acpToolState) {
	if t == nil {
		return
	}
	name := strings.ToLower(strings.TrimSpace(t.name))
	if t.kind == "" || t.kind == "other" {
		switch name {
		case "shell", "exec_command", "bash", "local_shell":
			t.kind = "execute"
		case "apply_patch", "edit_file", "write_file":
			t.kind = "edit"
		}
	}
}

// ---------------------------------------------------------------------------
// Kimi CLI / Kimi Code ACP (`kimi acp`)
// ---------------------------------------------------------------------------

type kimiACPExtension struct {
	BaseACPExtension
}

func (kimiACPExtension) Name() string { return "kimi" }

func (kimiACPExtension) Match(init acpsdk.InitializeResponse, _ map[string]any) bool {
	return strings.Contains(acpAgentNameLower(init), "kimi")
}

func (kimiACPExtension) AcceptsUnadvertisedStdioMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return true
}

var kimiSafeSessionID = regexp.MustCompile(`^[\w-]+$`)

// CheckPromptOutcome checks Kimi Code's wire.jsonl for a failed turn.ended
// record when Kimi answers a failed prompt with stopReason "end_turn".
func (kimiACPExtension) CheckPromptOutcome(_ context.Context, sessionID, stopReason string) error {
	if stopReason != "end_turn" || !kimiSafeSessionID.MatchString(sessionID) {
		return nil
	}
	home := strings.TrimSpace(os.Getenv("KIMI_HOME"))
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil || userHome == "" {
			return nil
		}
		home = filepath.Join(userHome, ".kimi-code")
	}
	sessionsDir := filepath.Join(home, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		return nil
	}
	var wirePath string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(sessionsDir, entry.Name(), sessionID, "agents", "main", "wire.jsonl")
		if _, err := os.Stat(candidate); err == nil {
			wirePath = candidate
			break
		}
	}
	if wirePath == "" {
		return nil
	}
	f, err := os.Open(wirePath)
	if err != nil {
		return nil
	}
	defer f.Close()

	// Read only the tail (last 64 KiB) to avoid scanning huge logs.
	const tailWindow = 64 << 10
	if info, err := f.Stat(); err == nil && info.Size() > tailWindow {
		_, _ = f.Seek(info.Size()-tailWindow, 0)
	}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 16<<10), 256<<10)
	var lastEnded struct {
		Type    string `json:"type"`
		AgentID string `json:"agentId"`
		Reason  string `json:"reason"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	found := false
	for scanner.Scan() {
		line := scanner.Bytes()
		if !strings.Contains(string(line), `"turn.ended"`) {
			continue
		}
		var rec struct {
			Type    string `json:"type"`
			AgentID string `json:"agentId"`
			Reason  string `json:"reason"`
			Error   *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &rec) == nil && rec.Type == "turn.ended" && rec.AgentID == "main" {
			lastEnded = rec
			found = true
		}
	}
	if !found || lastEnded.Reason != "failed" {
		return nil
	}
	msg := "Kimi stopped this turn because of an error."
	if lastEnded.Error != nil && strings.TrimSpace(lastEnded.Error.Message) != "" {
		msg = strings.TrimSpace(lastEnded.Error.Message)
	}
	return &ACPError{Kind: ACPErrorRPC, Agent: "kimi", Method: "session/prompt", Message: msg}
}

// ---------------------------------------------------------------------------
// GitHub Copilot CLI ACP (`copilot --acp`)
// ---------------------------------------------------------------------------

type copilotACPExtension struct {
	BaseACPExtension
}

func (copilotACPExtension) Name() string { return "copilot" }

func (copilotACPExtension) Match(init acpsdk.InitializeResponse, _ map[string]any) bool {
	return strings.Contains(acpAgentNameLower(init), "copilot")
}

func (copilotACPExtension) AcceptsUnadvertisedStdioMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return true
}

func (copilotACPExtension) ToolOutlivesPrompt(t *acpToolState) bool {
	if t == nil {
		return false
	}
	in := acpDecodeMap(t.rawInput)
	return acpMapString(in, "agent_type") != "" && acpMapString(in, "mode") == "background"
}

func (copilotACPExtension) ExtractToolSubagent(t *acpToolState) (ACPSubagentUpdate, bool) {
	if t == nil {
		return ACPSubagentUpdate{}, false
	}
	in := acpDecodeMap(t.rawInput)
	if acpMapString(in, "agent_type") == "" {
		return ACPSubagentUpdate{}, false
	}
	prompt := acpMapString(in, "prompt")
	if prompt == "" {
		return ACPSubagentUpdate{}, false
	}
	bg := acpMapString(in, "mode") == "background"
	status := "running"
	switch strings.ToLower(strings.TrimSpace(t.status)) {
	case "failed", "error":
		status = "failed"
	case "completed", "done":
		if !bg {
			status = "completed"
		}
	case "cancelled", "canceled":
		status = "cancelled"
	}
	result := ""
	if status != "running" {
		if out := acpDecodeMap(t.rawOutput); out != nil {
			result = acpMapString(out, "content")
		}
	}
	return ACPSubagentUpdate{
		ChildSessionID: fmt.Sprintf("copilot-task:%s", t.id),
		ToolCallID:     t.id,
		Title:          acpMapString(in, "description"),
		Prompt:         prompt,
		Model:          acpMapString(in, "model"),
		Status:         status,
		Result:         result,
	}, true
}

// ---------------------------------------------------------------------------
// Cognition Devin CLI ACP (`devin acp`)
// ---------------------------------------------------------------------------

type devinACPExtension struct {
	BaseACPExtension
}

func (devinACPExtension) Name() string { return "devin" }

func (devinACPExtension) Match(init acpsdk.InitializeResponse, _ map[string]any) bool {
	return strings.Contains(acpAgentNameLower(init), "devin")
}

func (devinACPExtension) AcceptsUnadvertisedStdioMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return true
}

func (devinACPExtension) NormalizeToolCall(t *acpToolState) {
	if t == nil || t.meta == nil {
		return
	}
	if name, ok := t.meta["cognition.ai/inferenceToolName"].(string); ok {
		name = strings.TrimSpace(name)
		if name != "" && (t.title == "" || t.title == "Tool") {
			t.title = name
			if t.name == "" {
				t.name = name
			}
		}
	}
}

func (devinACPExtension) ExtractToolSubagent(t *acpToolState) (ACPSubagentUpdate, bool) {
	if t == nil || t.meta == nil {
		return ACPSubagentUpdate{}, false
	}
	started, _ := t.meta["cognition.ai/subagent_started"].(map[string]any)
	completed, _ := t.meta["cognition.ai/subagent_completed"].(map[string]any)
	data := completed
	if data == nil {
		data = started
	}
	agentID := acpMapString(data, "agentId")
	if agentID == "" {
		return ACPSubagentUpdate{}, false
	}
	status := "running"
	result := ""
	if completed != nil {
		if okVal, exists := completed["success"].(bool); exists && !okVal {
			status = "failed"
		} else {
			status = "completed"
		}
		result = acpMapString(completed, "summary")
	}
	return ACPSubagentUpdate{
		ChildSessionID: agentID,
		ToolCallID:     t.id,
		Title:          acpMapString(started, "title"),
		Prompt:         acpMapString(started, "task"),
		Model:          acpMapString(started, "model"),
		Status:         status,
		Result:         result,
	}, true
}

// FilterPermissionOptions strips Devin's "plan_bypass" option so PineCode
// never auto-approves plan exit via silent bypass.
func (devinACPExtension) FilterPermissionOptions(req acpPermissionRequest) []acpPermissionOption {
	if len(req.Options) == 0 {
		return req.Options
	}
	filtered := make([]acpPermissionOption, 0, len(req.Options))
	for _, opt := range req.Options {
		if strings.TrimSpace(opt.OptionID) == "plan_bypass" {
			continue
		}
		filtered = append(filtered, opt)
	}
	if len(filtered) == 0 {
		return req.Options
	}
	return filtered
}
