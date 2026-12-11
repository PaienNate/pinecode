package llm

import (
	"context"
	"encoding/json"
	"sync"

	acpsdk "github.com/coder/acp-go-sdk"
)

// ACPExtension is a pluggable flavor adapter for agent-specific ACP extensions
// advertised through initialize (agentInfo / agentCapabilities._meta).
//
// Core ACP logic stays strictly protocol-standard; agent-specific quirks or
// _meta capabilities live in self-contained extensions registered here and are
// activated automatically only when a connected agent matches them.
// Implementations may embed BaseACPExtension to inherit safe no-op defaults.
type ACPExtension interface {
	// Name returns a stable identifier for this extension (e.g. "antigravity").
	Name() string
	// Match reports whether this extension should activate for an agent based
	// on its initialize response and decoded agentCapabilities._meta map.
	Match(init acpsdk.InitializeResponse, capMeta map[string]any) bool
	// DecorateNewSession may attach agent-specific _meta fields to a
	// session/new request payload without altering standard ACP fields.
	DecorateNewSession(req map[string]any, conv *Conversation, capMeta map[string]any)
	// ExtractSessionMeta extracts optional extension metadata from a
	// session/new or session/resume raw JSON response.
	ExtractSessionMeta(raw json.RawMessage) map[string]any
	// SupportsPromptSteering reports whether sending a new session/prompt while
	// one is already running steers the active turn instead of requiring cancel.
	SupportsPromptSteering(init acpsdk.InitializeResponse, capMeta map[string]any) bool
	// AcceptsUnadvertisedHTTPMCP reports whether the agent accepts HTTP MCP
	// servers on session/new even when mcpCapabilities.http is omitted.
	AcceptsUnadvertisedHTTPMCP(init acpsdk.InitializeResponse, capMeta map[string]any) bool
	// AcceptsUnadvertisedStdioMCP reports whether the agent accepts stdio MCP
	// servers on session/new even when mcpCapabilities.stdio is omitted.
	AcceptsUnadvertisedStdioMCP(init acpsdk.InitializeResponse, capMeta map[string]any) bool
	// ExtractPermissionQuestion converts an agent-specific permission request
	// that actually asks a user choice question (e.g. agy interaction_*) into an
	// ElicitationRequest and a translator back to acpPermissionOutcome.
	ExtractPermissionQuestion(req acpPermissionRequest) (ElicitationRequest, func(ElicitationAnswer) acpPermissionOutcome, bool)
	// FilterPermissionOptions filters agent-specific permission options before
	// automatic policy matching or user prompting (e.g. dropping Devin's plan_bypass).
	FilterPermissionOptions(req acpPermissionRequest) []acpPermissionOption
	// PermissionOptionWarning extracts an optional human-readable security
	// warning from a permission option's _meta (e.g. agy.security.warning).
	PermissionOptionWarning(opt acpPermissionOption) string
	// ToolOutlivesPrompt reports whether a still-running tool call continues in
	// the background after session/prompt settles (so it should not be forced
	// to "completed" prematurely or lose post-settle wakes).
	ToolOutlivesPrompt(t *acpToolState) bool
	// NormalizeToolCall cleans up agent-specific tool metadata/titles/kinds.
	NormalizeToolCall(t *acpToolState)
	// ExtractToolSubagent recognizes agent-specific tool calls that represent
	// subagents (e.g. Claude Agent/Task, Copilot agent_type, Devin subagent).
	ExtractToolSubagent(t *acpToolState) (ACPSubagentUpdate, bool)
	// CheckPromptOutcome performs an optional agent-specific post-prompt check
	// (e.g. Kimi Code's wire.jsonl error detection when stopReason=="end_turn").
	CheckPromptOutcome(ctx context.Context, sessionID, stopReason string) error
}

// BaseACPExtension provides safe protocol-standard defaults for optional
// ACPExtension flavor hooks.
type BaseACPExtension struct{}

func (BaseACPExtension) DecorateNewSession(map[string]any, *Conversation, map[string]any) {}
func (BaseACPExtension) ExtractSessionMeta(json.RawMessage) map[string]any                { return nil }
func (BaseACPExtension) SupportsPromptSteering(acpsdk.InitializeResponse, map[string]any) bool {
	return false
}
func (BaseACPExtension) AcceptsUnadvertisedHTTPMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return false
}
func (BaseACPExtension) AcceptsUnadvertisedStdioMCP(acpsdk.InitializeResponse, map[string]any) bool {
	return false
}
func (BaseACPExtension) ExtractPermissionQuestion(acpPermissionRequest) (ElicitationRequest, func(ElicitationAnswer) acpPermissionOutcome, bool) {
	return ElicitationRequest{}, nil, false
}
func (BaseACPExtension) FilterPermissionOptions(req acpPermissionRequest) []acpPermissionOption {
	return req.Options
}
func (BaseACPExtension) PermissionOptionWarning(acpPermissionOption) string { return "" }
func (BaseACPExtension) ToolOutlivesPrompt(*acpToolState) bool              { return false }
func (BaseACPExtension) NormalizeToolCall(*acpToolState)                    {}
func (BaseACPExtension) ExtractToolSubagent(*acpToolState) (ACPSubagentUpdate, bool) {
	return ACPSubagentUpdate{}, false
}
func (BaseACPExtension) CheckPromptOutcome(context.Context, string, string) error { return nil }

var (
	acpExtensionsMu sync.RWMutex
	acpExtensions   = []ACPExtension{
		antigravityACPExtension{},
		claudeACPExtension{},
		opencodeACPExtension{},
		codexACPExtension{},
		kimiACPExtension{},
		copilotACPExtension{},
		devinACPExtension{},
	}
)

// RegisterACPExtension registers an agent-specific ACP extension plugin.
func RegisterACPExtension(ext ACPExtension) {
	if ext == nil {
		return
	}
	acpExtensionsMu.Lock()
	defer acpExtensionsMu.Unlock()
	for i, existing := range acpExtensions {
		if existing.Name() == ext.Name() {
			acpExtensions[i] = ext
			return
		}
	}
	acpExtensions = append(acpExtensions, ext)
}

func matchACPExtensions(init acpsdk.InitializeResponse, capMeta map[string]any) []ACPExtension {
	acpExtensionsMu.RLock()
	defer acpExtensionsMu.RUnlock()
	var matched []ACPExtension
	for _, ext := range acpExtensions {
		if ext.Match(init, capMeta) {
			matched = append(matched, ext)
		}
	}
	return matched
}

func decodeInitializeCapMeta(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var env struct {
		AgentCapabilities struct {
			Meta map[string]any `json:"_meta"`
		} `json:"agentCapabilities"`
		Capabilities struct {
			Meta map[string]any `json:"_meta"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil
	}
	if len(env.AgentCapabilities.Meta) > 0 {
		return env.AgentCapabilities.Meta
	}
	return env.Capabilities.Meta
}

// acpParsedCaps captures standard ACP agentCapabilities read leniently from
// the raw initialize result (supporting both camelCase and snake_case keys).
type acpParsedCaps struct {
	close           bool
	resume          bool
	load            bool
	fork            bool
	list            bool
	delete          bool
	additionalDirs  bool
	stdioMCP        bool
	httpMCP         bool
	sseMCP          bool
	acpMCP          bool
	embeddedContext bool
	image           bool
	audio           bool
}

func jsonCapabilityPresent(raw json.RawMessage) bool {
	s := string(raw)
	if len(s) == 0 {
		return false
	}
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\r') {
		s = s[1:]
	}
	return s != "" && s != "null" && s != "false"
}

func parseACPCaps(raw json.RawMessage, init acpsdk.InitializeResponse) acpParsedCaps {
	caps := acpParsedCaps{
		close:           init.AgentCapabilities.SessionCapabilities.Close != nil,
		resume:          init.AgentCapabilities.SessionCapabilities.Resume != nil,
		load:            init.AgentCapabilities.LoadSession,
		fork:            init.AgentCapabilities.SessionCapabilities.Fork != nil,
		list:            init.AgentCapabilities.SessionCapabilities.List != nil,
		httpMCP:         init.AgentCapabilities.McpCapabilities.Http,
		sseMCP:          init.AgentCapabilities.McpCapabilities.Sse,
		embeddedContext: init.AgentCapabilities.PromptCapabilities.EmbeddedContext,
		image:           init.AgentCapabilities.PromptCapabilities.Image,
		audio:           init.AgentCapabilities.PromptCapabilities.Audio,
	}
	if len(raw) == 0 {
		return caps
	}
	var loose struct {
		AgentCapabilities struct {
			LoadSession        bool `json:"loadSession"`
			LoadSessionSnake   bool `json:"load_session"`
			PromptCapabilities struct {
				Image           bool `json:"image"`
				Audio           bool `json:"audio"`
				EmbeddedContext bool `json:"embeddedContext"`
			} `json:"promptCapabilities"`
			McpCapabilities struct {
				Stdio bool `json:"stdio"`
				HTTP  bool `json:"http"`
				SSE   bool `json:"sse"`
				ACP   bool `json:"acp"`
			} `json:"mcpCapabilities"`
			McpCapabilitiesSnake struct {
				Stdio bool `json:"stdio"`
				HTTP  bool `json:"http"`
				SSE   bool `json:"sse"`
				ACP   bool `json:"acp"`
			} `json:"mcp_capabilities"`
			SessionCapabilities struct {
				Close                 json.RawMessage `json:"close"`
				Resume                json.RawMessage `json:"resume"`
				Load                  json.RawMessage `json:"load"`
				Fork                  json.RawMessage `json:"fork"`
				List                  json.RawMessage `json:"list"`
				Delete                json.RawMessage `json:"delete"`
				AdditionalDirectories json.RawMessage `json:"additionalDirectories"`
			} `json:"sessionCapabilities"`
			SessionCapabilitiesSnake struct {
				Close                 json.RawMessage `json:"close"`
				Resume                json.RawMessage `json:"resume"`
				Load                  json.RawMessage `json:"load"`
				Fork                  json.RawMessage `json:"fork"`
				List                  json.RawMessage `json:"list"`
				Delete                json.RawMessage `json:"delete"`
				AdditionalDirectories json.RawMessage `json:"additionalDirectories"`
			} `json:"session_capabilities"`
		} `json:"agentCapabilities"`
		// ACP v2 initialize response shape: `capabilities.session.{prompt,mcp,delete,fork,additionalDirectories}`
		Capabilities *struct {
			Session *struct {
				Prompt *struct {
					Image           json.RawMessage `json:"image"`
					Audio           json.RawMessage `json:"audio"`
					EmbeddedContext json.RawMessage `json:"embeddedContext"`
				} `json:"prompt"`
				MCP *struct {
					Stdio json.RawMessage `json:"stdio"`
					HTTP  json.RawMessage `json:"http"`
					SSE   json.RawMessage `json:"sse"`
					ACP   json.RawMessage `json:"acp"`
				} `json:"mcp"`
				Delete                json.RawMessage `json:"delete"`
				Fork                  json.RawMessage `json:"fork"`
				AdditionalDirectories json.RawMessage `json:"additionalDirectories"`
			} `json:"session"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &loose); err != nil {
		return caps
	}
	ac := loose.AgentCapabilities
	caps.close = caps.close || jsonCapabilityPresent(ac.SessionCapabilities.Close) || jsonCapabilityPresent(ac.SessionCapabilitiesSnake.Close)
	caps.resume = caps.resume || jsonCapabilityPresent(ac.SessionCapabilities.Resume) || jsonCapabilityPresent(ac.SessionCapabilitiesSnake.Resume)
	caps.load = caps.load || ac.LoadSession || ac.LoadSessionSnake || jsonCapabilityPresent(ac.SessionCapabilities.Load) || jsonCapabilityPresent(ac.SessionCapabilitiesSnake.Load)
	caps.fork = caps.fork || jsonCapabilityPresent(ac.SessionCapabilities.Fork) || jsonCapabilityPresent(ac.SessionCapabilitiesSnake.Fork)
	caps.list = caps.list || jsonCapabilityPresent(ac.SessionCapabilities.List) || jsonCapabilityPresent(ac.SessionCapabilitiesSnake.List)
	caps.delete = caps.delete || jsonCapabilityPresent(ac.SessionCapabilities.Delete) || jsonCapabilityPresent(ac.SessionCapabilitiesSnake.Delete)
	caps.additionalDirs = jsonCapabilityPresent(ac.SessionCapabilities.AdditionalDirectories) || jsonCapabilityPresent(ac.SessionCapabilitiesSnake.AdditionalDirectories)
	caps.stdioMCP = caps.stdioMCP || ac.McpCapabilities.Stdio || ac.McpCapabilitiesSnake.Stdio
	caps.httpMCP = caps.httpMCP || ac.McpCapabilities.HTTP || ac.McpCapabilitiesSnake.HTTP
	caps.sseMCP = caps.sseMCP || ac.McpCapabilities.SSE || ac.McpCapabilitiesSnake.SSE
	caps.acpMCP = caps.acpMCP || ac.McpCapabilities.ACP || ac.McpCapabilitiesSnake.ACP
	caps.embeddedContext = caps.embeddedContext || ac.PromptCapabilities.EmbeddedContext
	caps.image = caps.image || ac.PromptCapabilities.Image
	caps.audio = caps.audio || ac.PromptCapabilities.Audio

	if loose.Capabilities != nil && loose.Capabilities.Session != nil {
		vs := loose.Capabilities.Session
		caps.list = true
		caps.resume = true
		caps.close = true
		caps.load = true
		caps.delete = caps.delete || jsonCapabilityPresent(vs.Delete)
		caps.fork = caps.fork || jsonCapabilityPresent(vs.Fork)
		caps.additionalDirs = caps.additionalDirs || jsonCapabilityPresent(vs.AdditionalDirectories)
		if vs.Prompt != nil {
			caps.image = caps.image || jsonCapabilityPresent(vs.Prompt.Image)
			caps.audio = caps.audio || jsonCapabilityPresent(vs.Prompt.Audio)
			caps.embeddedContext = caps.embeddedContext || jsonCapabilityPresent(vs.Prompt.EmbeddedContext)
		}
		if vs.MCP != nil {
			caps.stdioMCP = caps.stdioMCP || jsonCapabilityPresent(vs.MCP.Stdio)
			caps.httpMCP = caps.httpMCP || jsonCapabilityPresent(vs.MCP.HTTP)
			caps.sseMCP = caps.sseMCP || jsonCapabilityPresent(vs.MCP.SSE)
			caps.acpMCP = caps.acpMCP || jsonCapabilityPresent(vs.MCP.ACP)
		}
	}
	return caps
}

var (
	acpCommandsMu        sync.RWMutex
	acpCommandsByAgent   = map[string][]ACPCommand{}
	acpModesByAgent      = map[string]acpCachedModes{}
	acpConfigOptsByAgent = map[string][]ACPConfigOptionInfo{}
	acpCommandsHook      func()
)

// SetACPCommandsChangedHook registers a callback invoked whenever an ACP
// agent's advertised slash commands change or are cleared.
func SetACPCommandsChangedHook(fn func()) {
	acpCommandsMu.Lock()
	acpCommandsHook = fn
	acpCommandsMu.Unlock()
}

type acpCachedModes struct {
	modes   []ACPModeOption
	current string
}

func recordACPCommands(agentKey string, cmds []ACPCommand) {
	if agentKey == "" {
		agentKey = "_default"
	}
	copied := make([]ACPCommand, len(cmds))
	copy(copied, cmds)
	acpCommandsMu.Lock()
	acpCommandsByAgent[agentKey] = copied
	hook := acpCommandsHook
	acpCommandsMu.Unlock()
	if hook != nil {
		hook()
	}
}

// RecordACPCommandsForTest populates the per-provider ACP command registry in tests.
func RecordACPCommandsForTest(agentKey string, cmds []ACPCommand) {
	recordACPCommands(agentKey, cmds)
}

func clearACPCommands(agentKey string) {
	if agentKey == "" {
		return
	}
	acpCommandsMu.Lock()
	_, had := acpCommandsByAgent[agentKey]
	delete(acpCommandsByAgent, agentKey)
	delete(acpModesByAgent, agentKey)
	delete(acpConfigOptsByAgent, agentKey)
	hook := acpCommandsHook
	acpCommandsMu.Unlock()
	if had && hook != nil {
		hook()
	}
}

func recordACPConfigOptions(agentKey string, opts []ACPConfigOptionInfo) {
	if agentKey == "" {
		agentKey = "_default"
	}
	copied := cloneACPConfigOptions(opts)
	acpCommandsMu.Lock()
	acpConfigOptsByAgent[agentKey] = copied
	acpCommandsMu.Unlock()
}

// ACPConfigOptionsFor returns the last advertised extra (non-model/mode/thought_level)
// session config options for the named ACP provider, if any.
func ACPConfigOptionsFor(agentKey string) []ACPConfigOptionInfo {
	if agentKey == "" {
		return nil
	}
	acpCommandsMu.RLock()
	defer acpCommandsMu.RUnlock()
	return cloneACPConfigOptions(acpConfigOptsByAgent[agentKey])
}

func cloneACPConfigOptions(opts []ACPConfigOptionInfo) []ACPConfigOptionInfo {
	if len(opts) == 0 {
		return nil
	}
	out := make([]ACPConfigOptionInfo, len(opts))
	for i, o := range opts {
		cp := o
		if o.CurrentBool != nil {
			b := *o.CurrentBool
			cp.CurrentBool = &b
		}
		if len(o.Options) > 0 {
			cp.Options = append([]ACPConfigOptionChoice(nil), o.Options...)
		}
		out[i] = cp
	}
	return out
}

// ACPConfigOptionChoice describes one selectable value of a dynamic ACP session
// config option.
type ACPConfigOptionChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// ACPConfigOptionInfo describes one extra dynamic ACP session configOption
// (excluding model/mode/thought_level which have dedicated controls).
type ACPConfigOptionInfo struct {
	ID           string                  `json:"id"`
	Name         string                  `json:"name,omitempty"`
	Description  string                  `json:"description,omitempty"`
	Category     string                  `json:"category,omitempty"`
	Type         string                  `json:"type"` // "select" or "boolean"
	CurrentValue string                  `json:"currentValue,omitempty"`
	CurrentBool  *bool                   `json:"currentBool,omitempty"`
	Options      []ACPConfigOptionChoice `json:"options,omitempty"`
}

// acpExtraConfigOptionsOf extracts dynamic session config options that are NOT
// already covered by dedicated model, mode, or thought_level selectors.
func acpExtraConfigOptionsOf(opts []acpConfigOption) []ACPConfigOptionInfo {
	if len(opts) == 0 {
		return nil
	}
	var out []ACPConfigOptionInfo
	seen := map[string]bool{}
	for _, o := range opts {
		if o.ID == "" || seen[o.ID] {
			continue
		}
		// Skip options already surfaced by dedicated model / mode / reasoning pickers.
		if o.Category == "model" || o.Category == "mode" || o.Category == "thought_level" ||
			o.ID == "model" || o.ID == "mode" || o.ID == "thought_level" {
			continue
		}
		seen[o.ID] = true
		optType := o.Type
		if optType == "" {
			optType = "select"
		}
		info := ACPConfigOptionInfo{
			ID:          o.ID,
			Name:        o.Name,
			Description: o.Description,
			Category:    o.Category,
			Type:        optType,
		}
		if info.Name == "" {
			info.Name = info.ID
		}
		switch optType {
		case "boolean":
			if b, ok := o.currentBool(); ok {
				bCopy := b
				info.CurrentBool = &bCopy
				if b {
					info.CurrentValue = "true"
				} else {
					info.CurrentValue = "false"
				}
			}
			out = append(out, info)
		case "select":
			info.CurrentValue = o.current()
			vals := o.values()
			if len(vals) == 0 {
				continue
			}
			info.Options = make([]ACPConfigOptionChoice, 0, len(vals))
			for _, v := range vals {
				name := v.Name
				if name == "" {
					name = v.Value
				}
				info.Options = append(info.Options, ACPConfigOptionChoice{
					Value:       v.Value,
					Name:        name,
					Description: v.Description,
				})
			}
			out = append(out, info)
		}
	}
	return out
}

func recordACPModes(agentKey string, modes []ACPModeOption, current string) {
	if agentKey == "" {
		agentKey = "_default"
	}
	copied := make([]ACPModeOption, len(modes))
	copy(copied, modes)
	acpCommandsMu.Lock()
	if len(copied) > 0 {
		acpModesByAgent[agentKey] = acpCachedModes{modes: copied, current: current}
	} else if cur, ok := acpModesByAgent[agentKey]; ok && current != "" {
		cur.current = current
		acpModesByAgent[agentKey] = cur
	}
	acpCommandsMu.Unlock()
}

// ACPModesFor returns the last advertised session modes and current mode ID
// for the named ACP provider, if any.
func ACPModesFor(agentKey string) ([]ACPModeOption, string) {
	if agentKey == "" {
		return nil, ""
	}
	acpCommandsMu.RLock()
	defer acpCommandsMu.RUnlock()
	cached, ok := acpModesByAgent[agentKey]
	if !ok {
		return nil, ""
	}
	out := make([]ACPModeOption, len(cached.modes))
	copy(out, cached.modes)
	return out, cached.current
}

// ACPAvailableCommands returns the deduplicated slash commands last advertised
// by running ACP agents via available_commands_update.
func ACPAvailableCommands() []ACPCommand {
	acpCommandsMu.RLock()
	defer acpCommandsMu.RUnlock()
	if len(acpCommandsByAgent) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []ACPCommand
	for _, list := range acpCommandsByAgent {
		for _, c := range list {
			if _, ok := seen[c.Name]; ok {
				continue
			}
			seen[c.Name] = struct{}{}
			out = append(out, c)
		}
	}
	return out
}

// ACPAvailableCommandsFor returns the slash commands last advertised by the
// named ACP provider. When agentKey is empty, it falls back to the union of
// all connected ACP agents.
func ACPAvailableCommandsFor(agentKey string) []ACPCommand {
	if agentKey == "" {
		return ACPAvailableCommands()
	}
	acpCommandsMu.RLock()
	defer acpCommandsMu.RUnlock()
	list := acpCommandsByAgent[agentKey]
	if len(list) == 0 {
		return nil
	}
	out := make([]ACPCommand, len(list))
	copy(out, list)
	return out
}

// HasACPCommand reports whether name matches a command advertised by any
// connected ACP agent.
func HasACPCommand(name string) bool {
	if name == "" {
		return false
	}
	acpCommandsMu.RLock()
	defer acpCommandsMu.RUnlock()
	for _, list := range acpCommandsByAgent {
		for _, c := range list {
			if c.Name == name {
				return true
			}
		}
	}
	return false
}

// HasACPCommandFor reports whether the named ACP provider advertised command
// name via available_commands_update.
func HasACPCommandFor(agentKey, name string) bool {
	if agentKey == "" || name == "" {
		return false
	}
	acpCommandsMu.RLock()
	defer acpCommandsMu.RUnlock()
	for _, c := range acpCommandsByAgent[agentKey] {
		if c.Name == name {
			return true
		}
	}
	return false
}

// ACPRuntimeCapabilities summarizes the standard ACP capabilities an agent
// advertised during initialize.
type ACPRuntimeCapabilities struct {
	Resume          bool `json:"resume"`
	Load            bool `json:"load"`
	Fork            bool `json:"fork"`
	Close           bool `json:"close"`
	List            bool `json:"list"`
	Delete          bool `json:"delete"`
	StdioMCP        bool `json:"stdioMCP"`
	HTTPMCP         bool `json:"httpMCP"`
	SSEMCP          bool `json:"sseMCP"`
	ACPMCP          bool `json:"acpMCP"`
	AdditionalDirs  bool `json:"additionalDirs"`
	EmbeddedContext bool `json:"embeddedContext"`
	Image           bool `json:"image"`
	Audio           bool `json:"audio"`
	Compact         bool `json:"compact"`
}

// ACPRuntimeSnapshot describes one running ACP agent process in the pool.
type ACPRuntimeSnapshot struct {
	ProviderName     string                 `json:"providerName"`
	Running          bool                   `json:"running"`
	PID              int                    `json:"pid,omitempty"`
	ActiveSessions   int                    `json:"activeSessions"`
	AgentName        string                 `json:"agentName,omitempty"`
	AgentVersion     string                 `json:"agentVersion,omitempty"`
	ProtocolVersion  int                    `json:"protocolVersion,omitempty"`
	SupportsSteering bool                   `json:"supportsSteering,omitempty"`
	Tier             string                 `json:"tier,omitempty"`
	Modes            []ACPModeOption        `json:"modes,omitempty"`
	CurrentMode      string                 `json:"currentMode,omitempty"`
	ConfigOptions    []ACPConfigOptionInfo  `json:"configOptions,omitempty"`
	Commands         []string               `json:"commands,omitempty"`
	Capabilities     ACPRuntimeCapabilities `json:"capabilities"`
}
