package llm

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	acpsdk "github.com/coder/acp-go-sdk"
)

// antigravityACPExtension adapts Antigravity (`agy acp`) _meta extensions and
// behavioral quirks while keeping PineCode's core ACP client protocol-standard.
type antigravityACPExtension struct {
	BaseACPExtension
}

func init() {
	RegisterACPExtension(antigravityACPExtension{})
}

func (antigravityACPExtension) Name() string { return "antigravity" }

func (antigravityACPExtension) Match(init acpsdk.InitializeResponse, capMeta map[string]any) bool {
	if capMeta != nil {
		if _, ok := capMeta["antigravity"]; ok {
			return true
		}
	}
	if init.AgentInfo != nil {
		name := strings.ToLower(strings.TrimSpace(init.AgentInfo.Name))
		if strings.Contains(name, "antigravity") || name == "agy" {
			return true
		}
	}
	return false
}

func (antigravityACPExtension) DecorateNewSession(req map[string]any, conv *Conversation, capMeta map[string]any) {
	if req == nil || conv == nil {
		return
	}
	appendText := strings.TrimSpace(conv.SystemPromptAppend)
	if appendText == "" {
		return
	}
	if !antigravitySupportsSystemPromptAppend(capMeta) {
		return
	}
	meta, _ := req["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		req["_meta"] = meta
	}
	ag, _ := meta["antigravity"].(map[string]any)
	if ag == nil {
		ag = map[string]any{}
		meta["antigravity"] = ag
	}
	ag["systemPrompt"] = map[string]any{
		"append": appendText,
	}
}

func (antigravityACPExtension) ExtractSessionMeta(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var env struct {
		Meta struct {
			Antigravity struct {
				Tier *struct {
					Name       string `json:"name,omitempty"`
					ID         string `json:"id,omitempty"`
					UpgradeURI string `json:"upgradeUri,omitempty"`
				} `json:"tier,omitempty"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil
	}
	if env.Meta.Antigravity.Tier == nil || strings.TrimSpace(env.Meta.Antigravity.Tier.Name) == "" {
		return nil
	}
	return map[string]any{
		"tier":     env.Meta.Antigravity.Tier.Name,
		"tier_id":  env.Meta.Antigravity.Tier.ID,
		"provider": "antigravity",
	}
}

var antigravityVersionPattern = regexp.MustCompile(`^(?:v|agy_acp_server_)?(\d+)\.(\d+)\.(\d+)`)

func parseAntigravitySemver(v string) (major, minor, patch int, ok bool) {
	m := antigravityVersionPattern.FindStringSubmatch(strings.TrimSpace(v))
	if len(m) != 4 {
		return 0, 0, 0, false
	}
	maj, e1 := strconv.Atoi(m[1])
	min, e2 := strconv.Atoi(m[2])
	pat, e3 := strconv.Atoi(m[3])
	if e1 != nil || e2 != nil || e3 != nil {
		return 0, 0, 0, false
	}
	return maj, min, pat, true
}

// SupportsPromptSteering returns true for `agy acp` >= 1.5.0, which treats a
// session/prompt sent mid-turn as a live steer instead of requiring cancel.
func (antigravityACPExtension) SupportsPromptSteering(init acpsdk.InitializeResponse, _ map[string]any) bool {
	if init.AgentInfo == nil {
		return false
	}
	maj, min, _, ok := parseAntigravitySemver(init.AgentInfo.Version)
	if !ok {
		return false
	}
	return maj > 1 || (maj == 1 && min >= 5)
}

// AcceptsUnadvertisedHTTPMCP returns true because agy 1.5.x accepts HTTP MCP
// servers on session/new even when mcpCapabilities.http is omitted.
func (antigravityACPExtension) AcceptsUnadvertisedHTTPMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return true
}

// ExtractPermissionQuestion converts agy's `interaction_*` permission requests
// (which are user choice questions, not tool approvals) into a standard
// ElicitationRequest so PineCode renders them in SessionQuestionDock.
func (antigravityACPExtension) ExtractPermissionQuestion(req acpPermissionRequest) (ElicitationRequest, func(ElicitationAnswer) acpPermissionOutcome, bool) {
	if !strings.HasPrefix(req.ToolCall.ToolCallID, "interaction_") || len(req.Options) == 0 {
		return ElicitationRequest{}, nil, false
	}
	seen := map[string]bool{}
	oneOf := make([]map[string]any, 0, len(req.Options))
	for _, opt := range req.Options {
		id := strings.TrimSpace(opt.OptionID)
		if id == "" || seen[id] {
			return ElicitationRequest{}, nil, false
		}
		seen[id] = true
		label := strings.TrimSpace(opt.Name)
		if label == "" {
			label = id
		}
		oneOf = append(oneOf, map[string]any{
			"const": id,
			"title": label,
		})
	}
	question := strings.TrimSpace(req.ToolCall.Title)
	if question == "" {
		question = strings.TrimSpace(req.Title)
	}
	if question == "" {
		question = "Choose an option."
	}
	fieldKey := req.ToolCall.ToolCallID
	schemaObj := map[string]any{
		"type": "object",
		"properties": map[string]any{
			fieldKey: map[string]any{
				"type":        "string",
				"title":       "Question",
				"description": question,
				"oneOf":       oneOf,
			},
		},
		"required": []string{fieldKey},
	}
	schemaBytes, err := json.Marshal(schemaObj)
	if err != nil {
		return ElicitationRequest{}, nil, false
	}
	elicitReq := ElicitationRequest{
		SessionID:       req.SessionID,
		ToolCallID:      req.ToolCall.ToolCallID,
		Mode:            "form",
		Message:         question,
		RequestedSchema: schemaBytes,
	}
	translate := func(ans ElicitationAnswer) acpPermissionOutcome {
		if ans.Action != "accept" || ans.Content == nil {
			return acpPermissionOutcome{Outcome: "cancelled"}
		}
		rawVal, ok := ans.Content[fieldKey]
		if !ok {
			return acpPermissionOutcome{Outcome: "cancelled"}
		}
		var chosen string
		switch v := rawVal.(type) {
		case string:
			chosen = strings.TrimSpace(v)
		case []string:
			if len(v) > 0 {
				chosen = strings.TrimSpace(v[0])
			}
		case []any:
			if len(v) > 0 {
				if s, ok := v[0].(string); ok {
					chosen = strings.TrimSpace(s)
				}
			}
		}
		if chosen == "" {
			return acpPermissionOutcome{Outcome: "cancelled"}
		}
		for _, opt := range req.Options {
			if opt.OptionID == chosen {
				return acpPermissionOutcome{Outcome: "selected", OptionID: opt.OptionID}
			}
		}
		// Fallback: unique label match.
		var matchedID string
		matches := 0
		for _, opt := range req.Options {
			label := strings.TrimSpace(opt.Name)
			if label == "" {
				label = opt.OptionID
			}
			if label == chosen {
				matchedID = opt.OptionID
				matches++
			}
		}
		if matches == 1 {
			return acpPermissionOutcome{Outcome: "selected", OptionID: matchedID}
		}
		return acpPermissionOutcome{Outcome: "cancelled"}
	}
	return elicitReq, translate, true
}

const agySecurityWarningMetaKey = "agy.security.warning"
const agyWarningTextLimit = 512

// PermissionOptionWarning extracts `_meta["agy.security.warning"]` attached by
// agy to high-impact Allow Always permission options.
func (antigravityACPExtension) PermissionOptionWarning(opt acpPermissionOption) string {
	if opt.Meta == nil {
		return ""
	}
	raw, ok := opt.Meta[agySecurityWarningMetaKey]
	if !ok || raw == nil {
		return ""
	}
	m, ok := raw.(map[string]any)
	if !ok {
		if s, ok := raw.(string); ok {
			return acpSingleLine(s, agyWarningTextLimit)
		}
		return ""
	}
	msg, _ := m["message"].(string)
	title, _ := m["title"].(string)
	text := strings.TrimSpace(msg)
	if text == "" {
		text = strings.TrimSpace(title)
	}
	if text == "" {
		return ""
	}
	return acpSingleLine(text, agyWarningTextLimit)
}

// ToolOutlivesPrompt identifies agy background commands and schedule wakes that
// continue running after session/prompt returns.
func (antigravityACPExtension) ToolOutlivesPrompt(t *acpToolState) bool {
	if t == nil {
		return false
	}
	title := strings.TrimSpace(t.title)
	if title == "Run schedule" || title == "Running schedule" || strings.EqualFold(t.name, "schedule") {
		return true
	}
	if t.kind != "execute" {
		return false
	}
	if len(t.rawInput) > 0 {
		var in struct {
			IsDaemon bool `json:"IsDaemon"`
		}
		if json.Unmarshal(t.rawInput, &in) == nil && in.IsDaemon {
			return false
		}
	}
	return true
}

func antigravitySupportsSystemPromptAppend(capMeta map[string]any) bool {
	ag, ok := capMeta["antigravity"].(map[string]any)
	if !ok {
		return false
	}
	sp, ok := ag["systemPrompt"].(map[string]any)
	if !ok {
		return false
	}
	supported, _ := sp["append"].(bool)
	return supported
}
