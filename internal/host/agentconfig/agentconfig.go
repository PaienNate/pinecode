// Package agentconfig is the agent half of the server's configuration.
//
// It lives in the same ./data/config.yaml as the web server's own settings, under
// one `agent:` section. Keeping the two apart means adding a `gateway:` or
// `plugins:` block later cannot collide with an agent key, and every key here is
// something the UI may show and change.
package agentconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/PaienNate/pineagent/skills"

	"auth/internal/core/hooks"
	"auth/internal/core/permission"
)

// Config is the `agent:` section.
type Config struct {
	// Shell selects the shell the shell tool runs commands with.
	Shell Shell `yaml:"shell" json:"shell"`

	// Model is the selection a new session starts with.
	Model Model `yaml:"model" json:"model"`

	// Permissions are the operator's rules. They are evaluated before anything
	// the reader approved, so a deny here cannot be clicked away.
	Permissions []Rule `yaml:"permissions" json:"permissions"`

	// Agents describes extra agents by name.
	Agents map[string]Agent `yaml:"agents" json:"agents"`

	// Skills and Instructions are extra roots/files, beyond the bundled and home ones.
	Skills       []string `yaml:"skills" json:"skills"`
	Instructions []string `yaml:"instructions" json:"instructions"`

	// PlanMode is the read-only planning phase.
	PlanMode PlanMode `yaml:"plan_mode" json:"plan_mode" mapstructure:"plan_mode"`

	// Prewalk is the one-shot hand-off from the session's model to a cheaper
	// one, at the moment planning ends and implementation starts.
	Prewalk Prewalk `yaml:"prewalk" json:"prewalk"`

	// Models are the per-model settings a reader edits by opening a logical
	// model: its context window, the answer's room, sampling, and the rest.
	Models []ModelSettings `yaml:"models,omitempty" json:"models,omitempty"`

	// Teams are the cadre teams a session can be run by. An empty list means the
	// deployment behaves exactly as it did before teams existed: one session, one
	// model, every tool.
	Teams []Team `yaml:"teams,omitempty" json:"teams,omitempty"`

	Compaction   Compaction   `yaml:"compaction" json:"compaction"`
	Experimental Experimental `yaml:"experimental" json:"experimental"`

	// Hooks are the operator's own commands, run around a turn's tool calls and
	// its compaction. They are validated when the configuration loads, so a
	// misspelled event is refused while the editor that wrote it is still open
	// rather than never firing.
	Hooks []hooks.Config `yaml:"hooks,omitempty" json:"hooks,omitempty"`

	// MCP holds the settings that are not tied to one server declaration. The
	// servers themselves live in mcp.json, next to this file's home directory
	// and in the workspace, because they are a list a reader adds rows to and
	// not a shape the settings page edits.
	MCP MCP `yaml:"mcp,omitempty" json:"mcp,omitempty"`

	// LSP holds lightweight settings for built-in language servers (such as
	// which servers are disabled).
	LSP LSP `yaml:"lsp,omitempty" json:"lsp,omitempty" mapstructure:"lsp"`

	// ModelCatalog configures background syncing of the models.dev metadata
	// catalog (context windows, output limits, multimodal capability, prices)
	// with automatic offline fallback to the cached/embedded snapshot.
	ModelCatalog ModelCatalog `yaml:"model_catalog,omitempty" json:"model_catalog,omitempty" mapstructure:"model_catalog"`

	// Guardrails toggles edit & shell safety/quality guardrails (all default ON).
	Guardrails Guardrails `yaml:"guardrails,omitempty" json:"guardrails,omitempty" mapstructure:"guardrails"`

	// CodeMode configures the embedded QuickJS Codemode sandbox ("off" | "mcp" | "full").
	CodeMode CodeMode `yaml:"codemode,omitempty" json:"codemode,omitempty" mapstructure:"codemode"`

	// Memory configures long-term weight-driven memory, Chinese-capable optional
	// embeddings, and background Dream consolidation.
	Memory Memory `yaml:"memory,omitempty" json:"memory,omitempty" mapstructure:"memory"`

	// Toolbox toggles optional built-in workspace clients (SSH, Redis, MQTT)
	// and their corresponding AI tools and ACP loopback MCP servers.
	Toolbox Toolbox `yaml:"toolbox,omitempty" json:"toolbox,omitempty" mapstructure:"toolbox"`
}

// Toolbox controls which built-in infrastructure tools are active in the UI
// and exposed to AI / ACP agents.
type Toolbox struct {
	SSH   *bool `yaml:"ssh,omitempty"   json:"ssh,omitempty"   mapstructure:"ssh"`
	Redis bool  `yaml:"redis,omitempty" json:"redis,omitempty" mapstructure:"redis"`
	MQTT  bool  `yaml:"mqtt,omitempty"  json:"mqtt,omitempty"  mapstructure:"mqtt"`
}

// SSHEnabled reports whether the SSH workspace & AI tools are enabled (defaults to true).
func (t Toolbox) SSHEnabled() bool { return t.SSH == nil || *t.SSH }

// RedisEnabled reports whether the embedded Redis client & AI tools are enabled (defaults to false).
func (t Toolbox) RedisEnabled() bool { return t.Redis }

// MQTTEnabled reports whether the embedded MQTT client & AI tools are enabled (defaults to false).
func (t Toolbox) MQTTEnabled() bool { return t.MQTT }

// Memory configures PineCode's transparent long-term memory and Dream engine.
type Memory struct {
	Enabled              *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	CoreTokenBudget      int    `yaml:"core_token_budget,omitempty" json:"core_token_budget,omitempty" mapstructure:"core_token_budget"`
	AutoRecall           *bool  `yaml:"auto_recall,omitempty" json:"auto_recall,omitempty" mapstructure:"auto_recall"`
	DreamEnabled         bool   `yaml:"dream_enabled,omitempty" json:"dream_enabled,omitempty" mapstructure:"dream_enabled"`
	DreamIntervalHours   int    `yaml:"dream_interval_hours,omitempty" json:"dream_interval_hours,omitempty" mapstructure:"dream_interval_hours"`
	DreamMinSessions     int    `yaml:"dream_min_sessions,omitempty" json:"dream_min_sessions,omitempty" mapstructure:"dream_min_sessions"`
	DreamMergeMode       string `yaml:"dream_merge_mode,omitempty" json:"dream_merge_mode,omitempty" mapstructure:"dream_merge_mode"`
	DreamModel           string `yaml:"dream_model,omitempty" json:"dream_model,omitempty" mapstructure:"dream_model"`
	EmbeddingEnabled     bool   `yaml:"embedding_enabled,omitempty" json:"embedding_enabled,omitempty" mapstructure:"embedding_enabled"`
	EmbeddingURL         string `yaml:"embedding_url,omitempty" json:"embedding_url,omitempty" mapstructure:"embedding_url"`
	EmbeddingAPIKey      string `yaml:"embedding_api_key,omitempty" json:"embedding_api_key,omitempty" mapstructure:"embedding_api_key"`
	EmbeddingModel       string `yaml:"embedding_model,omitempty" json:"embedding_model,omitempty" mapstructure:"embedding_model"`
	EmbeddingQueryPrefix string `yaml:"embedding_query_prefix,omitempty" json:"embedding_query_prefix,omitempty" mapstructure:"embedding_query_prefix"`
	EmbeddingDim         int    `yaml:"embedding_dim,omitempty" json:"embedding_dim,omitempty" mapstructure:"embedding_dim"`
}

// IsEnabled reports whether long-term memory is active (defaults to true).
func (m Memory) IsEnabled() bool { return m.Enabled == nil || *m.Enabled }

// AutoRecallEnabled reports whether Core memories are injected into prompts (defaults to true).
func (m Memory) AutoRecallEnabled() bool { return m.AutoRecall == nil || *m.AutoRecall }

// EffectiveCoreTokenBudget returns the bounded Core prompt token budget.
func (m Memory) EffectiveCoreTokenBudget() int {
	if m.CoreTokenBudget <= 0 {
		return 2000
	}
	if m.CoreTokenBudget < 300 {
		return 300
	}
	if m.CoreTokenBudget > 16000 {
		return 16000
	}
	return m.CoreTokenBudget
}

// EffectiveDreamIntervalHours returns bounded Dream interval hours.
func (m Memory) EffectiveDreamIntervalHours() int {
	if m.DreamIntervalHours <= 0 {
		return 12
	}
	if m.DreamIntervalHours > 168 {
		return 168
	}
	return m.DreamIntervalHours
}

// EffectiveDreamMinSessions returns bounded Dream minimum new sessions.
func (m Memory) EffectiveDreamMinSessions() int {
	if m.DreamMinSessions <= 0 {
		return 3
	}
	if m.DreamMinSessions > 50 {
		return 50
	}
	return m.DreamMinSessions
}

// EffectiveDreamMergeMode returns "review" (default) or "auto".
func (m Memory) EffectiveDreamMergeMode() string {
	if strings.EqualFold(strings.TrimSpace(m.DreamMergeMode), "auto") {
		return "auto"
	}
	return "review"
}

// CodeMode configures the embedded pure-Go QuickJS sandbox for tool orchestration.
type CodeMode struct {
	// Mode selects how tools are exposed to the model:
	//   - "off"  (default): disabled; every tool is exposed directly.
	//   - "mcp":  built-ins stay direct; MCP server tools are routed through
	//             `codemode_search` + `execute`.
	//   - "full": built-in tools (except interactive/plan gates) and MCP tools
	//             are orchestrated inside the QuickJS sandbox (`full_codemode`).
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`

	// TimeoutSeconds bounds a single `execute` script run (default 60, max 300).
	TimeoutSeconds int `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty" mapstructure:"timeout_seconds"`

	// MemoryLimitMB bounds the QuickJS heap per `execute` run (default 64, range 8..512).
	MemoryLimitMB int `yaml:"memory_limit_mb,omitempty" json:"memory_limit_mb,omitempty" mapstructure:"memory_limit_mb"`
}

// NormalizedMode returns "off", "mcp", or "full" (defaulting to "off").
func (c CodeMode) NormalizedMode() string {
	switch strings.ToLower(strings.TrimSpace(c.Mode)) {
	case "mcp":
		return "mcp"
	case "full":
		return "full"
	default:
		return "off"
	}
}

// EffectiveTimeoutSeconds returns the bounded script timeout in seconds.
func (c CodeMode) EffectiveTimeoutSeconds() int {
	if c.TimeoutSeconds <= 0 {
		return 60
	}
	if c.TimeoutSeconds < 5 {
		return 5
	}
	if c.TimeoutSeconds > 300 {
		return 300
	}
	return c.TimeoutSeconds
}

// EffectiveMemoryLimitMB returns the bounded QuickJS heap limit in MiB.
func (c CodeMode) EffectiveMemoryLimitMB() int {
	if c.MemoryLimitMB <= 0 {
		return 64
	}
	if c.MemoryLimitMB < 8 {
		return 8
	}
	if c.MemoryLimitMB > 512 {
		return 512
	}
	return c.MemoryLimitMB
}

// Guardrails configures built-in edit & shell guardrails. Every toggle defaults
// to true when omitted so new installations follow reference best practices.
type Guardrails struct {
	AutoGeneratedGuard *bool `yaml:"auto_generated_guard,omitempty" json:"auto_generated_guard,omitempty" mapstructure:"auto_generated_guard"`
	AutoFormat         *bool `yaml:"auto_format,omitempty" json:"auto_format,omitempty" mapstructure:"auto_format"`
	BashInterceptor    *bool `yaml:"bash_interceptor,omitempty" json:"bash_interceptor,omitempty" mapstructure:"bash_interceptor"`
}

// AutoGeneratedGuardEnabled reports whether editing generated files is blocked.
func (g Guardrails) AutoGeneratedGuardEnabled() bool {
	return g.AutoGeneratedGuard == nil || *g.AutoGeneratedGuard
}

// AutoFormatEnabled reports whether post-edit auto-formatting is enabled.
func (g Guardrails) AutoFormatEnabled() bool {
	return g.AutoFormat == nil || *g.AutoFormat
}

// BashInterceptorEnabled reports whether pure read/search/sed shell calls are
// redirected back to structured tools.
func (g Guardrails) BashInterceptorEnabled() bool {
	return g.BashInterceptor == nil || *g.BashInterceptor
}

// ModelCatalog controls how PineCode refreshes its model specification catalog.
type ModelCatalog struct {
	// AutoSync enables background async fetching of models.dev/api.json with
	// automatic offline fallback. Nil defaults to true.
	AutoSync *bool `yaml:"auto_sync,omitempty" json:"auto_sync,omitempty" mapstructure:"auto_sync"`

	// SourceURL optionally overrides the default https://models.dev/api.json
	// endpoint (for mirrors or private registries).
	SourceURL string `yaml:"source_url,omitempty" json:"source_url,omitempty" mapstructure:"source_url"`
}

// AutoSyncEnabled reports whether background models.dev syncing is active.
// Unset defaults to true.
func (m ModelCatalog) AutoSyncEnabled() bool {
	return m.AutoSync == nil || *m.AutoSync
}

// MCP is the discovery policy for MCP servers.
type MCP struct {
	// ProjectTrust is what to do with the servers a workspace declares in
	// <cwd>/.pinecode/mcp.json. "ask" (the default) starts none of them until
	// that exact declaration is approved in this workspace, "allow" starts them
	// automatically, "deny" never loads them.
	//
	// A workspace declaration is repository content: it arrives with a clone and
	// may name any command to run. That is why the default is not "allow".
	ProjectTrust string `yaml:"project_trust,omitempty" json:"project_trust,omitempty" mapstructure:"project_trust"`

	// IdleTimeoutSeconds is how long a server that no session holds keeps
	// running before it is stopped. Nil means the default (300); 0 stops a
	// server as soon as the last session lets it go.
	IdleTimeoutSeconds *int `yaml:"idle_timeout_seconds,omitempty" json:"idle_timeout_seconds,omitempty" mapstructure:"idle_timeout_seconds"`
}

// LSP holds settings for built-in language servers.
type LSP struct {
	// Disabled lists built-in language server IDs (e.g. "gopls", "typescript")
	// that should not be started automatically.
	Disabled []string `yaml:"disabled,omitempty" json:"disabled,omitempty" mapstructure:"disabled"`
}

// IsDisabled reports whether a built-in language server ID is disabled.
func (l LSP) IsDisabled(id string) bool {
	target := strings.ToLower(strings.TrimSpace(id))
	if target == "" {
		return false
	}
	for _, item := range l.Disabled {
		if strings.ToLower(strings.TrimSpace(item)) == target {
			return true
		}
	}
	return false
}

// ModelSettings is one logical model's settings, keyed by Model:
// "<providerID>/<modelID>", the same reference the model list reports.
//
// Every field is a choice the provider cannot make for us. The context window is
// the one that matters most: a listing that reports none leaves the window
// unknown, and compaction has to measure against something.
type ModelSettings struct {
	// Model is the reference this entry belongs to.
	Model string `yaml:"model" json:"model"`

	// MaxTokens bounds the answer's length for one assistant message.
	MaxTokens int `yaml:"max_tokens,omitempty" json:"max_tokens,omitempty" mapstructure:"max_tokens"`

	// Temperature is the sampling temperature.
	Temperature float64 `yaml:"temperature,omitempty" json:"temperature,omitempty"`

	// MaxContextTokens pins the context window, overriding what the provider's
	// listing or the built-in catalog reports. 0 leaves that order in charge.
	MaxContextTokens int `yaml:"max_context_tokens,omitempty" json:"max_context_tokens,omitempty" mapstructure:"max_context_tokens"`

	// Multimodal says the model accepts image and file inputs.
	Multimodal bool `yaml:"multimodal,omitempty" json:"multimodal,omitempty"`

	// Stream selects SSE. Nil means streaming, the default; an explicit false
	// asks for one blocking request, for servers that handle SSE badly.
	Stream *bool `yaml:"stream,omitempty" json:"stream,omitempty"`

	// ReasoningLevels overrides the levels offered for this model. Nil
	// auto-detects from the model id; an empty list hides the selector.
	ReasoningLevels []string `yaml:"reasoning_levels,omitempty" json:"reasoning_levels,omitempty" mapstructure:"reasoning_levels"`

	// ReasoningDefault is the level preselected for new chats.
	ReasoningDefault string `yaml:"reasoning_default,omitempty" json:"reasoning_default,omitempty" mapstructure:"reasoning_default"`

	// AllowReasoningOff offers Off in the reasoning selector.
	AllowReasoningOff bool `yaml:"allow_reasoning_off,omitempty" json:"allow_reasoning_off,omitempty" mapstructure:"allow_reasoning_off"`

	// Toolset names the toolset a session on this model is offered.
	Toolset string `yaml:"toolset,omitempty" json:"toolset,omitempty"`

	// FallbackModels is an ordered list of logical model refs ("<providerID>/<modelID>")
	// tried automatically when the primary model fails before producing output
	// (e.g. 429 rate limits, 5xx outages, quota exhaustion, or context overflow).
	FallbackModels []string `yaml:"fallback_models,omitempty" json:"fallback_models,omitempty" mapstructure:"fallback_models"`
}

// ModelSettingsFor returns the entry a model reference names, if the file has one.
func (c Config) ModelSettingsFor(ref string) (ModelSettings, bool) {
	ref = strings.TrimSpace(ref)
	for _, entry := range c.Models {
		if entry.Model == ref {
			return entry, true
		}
	}

	return ModelSettings{}, false
}

// Shell selects the shell a command runs in.
type Shell struct {
	// Command is the shell binary; empty uses the host default.
	Command string `yaml:"command" json:"command"`
}

// Model is a provider and model reference.
type Model struct {
	ProviderID string `yaml:"providerID" json:"providerID"`
	ID         string `yaml:"id" json:"id"`
	Variant    string `yaml:"variant,omitempty" json:"variant,omitempty"`
}

// Rule is one permission rule as written in the file.
type Rule struct {
	Action   string `yaml:"action" json:"action"`
	Resource string `yaml:"resource" json:"resource"`
	Effect   string `yaml:"effect" json:"effect"`
}

// Agent describes one agent.
type Agent struct {
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Model       string `yaml:"model,omitempty" json:"model,omitempty"`
	Prompt      string `yaml:"prompt,omitempty" json:"prompt,omitempty"`
}

// Compaction bounds how much history a turn replays.
type Compaction struct {
	Auto  *bool `yaml:"auto,omitempty" json:"auto,omitempty"`
	Limit int   `yaml:"limit,omitempty" json:"limit,omitempty"`
}

// Experimental holds settings that are still settling.
type Experimental struct {
	// PermissionMode is ask, accept_edits or bypass. It replaces the separate
	// permission-mode.json file, which said the same thing beside the config.
	PermissionMode string `yaml:"permissionMode,omitempty" json:"permissionMode,omitempty"`

	// Unattended refuses a call that would ask instead of waiting for an answer
	// nobody is there to give.
	Unattended *bool `yaml:"unattended,omitempty" json:"unattended,omitempty"`

	// MaxCostUSD caps estimated USD spend per session before halting tool
	// execution. 0 disables the cap.
	MaxCostUSD float64 `yaml:"maxCostUSD,omitempty" json:"maxCostUSD,omitempty" mapstructure:"maxCostUSD"`
}

// Default is the configuration a fresh install starts from.
//
// Only what changes behaviour is set; an empty value means "the built-in
// behaviour", which keeps this file from pinning a default that later improves.
func Default() Config {
	automatic := true

	return Config{
		Compaction: Compaction{Auto: &automatic},
	}
}

// ValidatePermissions rejects rules with empty actions or unrecognized effects
// so configuration typos fail loudly instead of weakening deny rules.
func (c Config) ValidatePermissions() error {
	for i, rule := range c.Permissions {
		if strings.TrimSpace(rule.Action) == "" {
			return fmt.Errorf("agent.permissions[%d]: action is required", i)
		}
		switch strings.ToLower(strings.TrimSpace(rule.Effect)) {
		case "allow", "deny", "ask":
		default:
			return fmt.Errorf("agent.permissions[%d]: invalid effect %q (want allow, deny, or ask)", i, rule.Effect)
		}
	}
	return nil
}

// Ruleset converts the file's rules into the engine's vocabulary.
//
// An unknown effect fails closed to Deny rather than being dropped: a typo
// such as "denied" must never silently fall through to a broader Allow rule.
func (c Config) Ruleset() permission.Ruleset {
	if len(c.Permissions) == 0 {
		return nil
	}

	out := make(permission.Ruleset, 0, len(c.Permissions))
	for _, rule := range c.Permissions {
		if strings.TrimSpace(rule.Action) == "" {
			continue
		}
		var effect permission.Effect
		switch strings.ToLower(strings.TrimSpace(rule.Effect)) {
		case "allow":
			effect = permission.Allow
		case "deny":
			effect = permission.Deny
		case "ask":
			effect = permission.Ask
		default:
			effect = permission.Deny
		}

		resource := strings.TrimSpace(rule.Resource)
		if resource == "" {
			resource = "*"
		}

		out = append(out, permission.Rule{
			Action:   strings.TrimSpace(rule.Action),
			Resource: resource,
			Effect:   effect,
		})
	}

	return out
}

// PermissionMode returns the operator's mode, or ask.
func (c Config) PermissionMode() string {
	switch strings.ToLower(strings.TrimSpace(c.Experimental.PermissionMode)) {
	case "ask", "accept_edits", "bypass":
		return strings.ToLower(strings.TrimSpace(c.Experimental.PermissionMode))
	}

	return "ask"
}

// Home is the agent's state directory: sessions, skills, logs.
//
// PINECODE_HOME wins; CODDY_HOME is still read so an install that predates the
// rename keeps its sessions, and both fall back to ~/.pinecode.
func Home() string {
	for _, name := range []string{"PINECODE_HOME", "CODDY_HOME"} {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}

	if userHome, err := os.UserHomeDir(); err == nil {
		return filepath.Join(userHome, ".pinecode")
	}

	return ".pinecode"
}

// AgentsSkillsDir is where the `npx skills` CLI installs, which is why a skill
// put there by another tool still shows up here. Empty when the user's home
// cannot be read, in which case there is nothing to look at anyway.
func AgentsSkillsDir() string {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	return filepath.Join(userHome, ".agents", "skills")
}

// SkillRoots names every place a session looks for skills, after the bundled
// set, in the order a later root wins over an earlier one by name: the shared
// `npx skills` install, this agent's own home, the workspace's copies of both,
// then whatever the config lists.
func (c Config) SkillRoots(cwd string) []skills.Root {
	roots := make([]skills.Root, 0, len(c.Skills)+4)
	roots = append(roots, skills.Root{Dir: AgentsSkillsDir(), Scope: skills.ScopeGlobal})
	roots = append(roots, skills.Root{Dir: filepath.Join(Home(), "skills"), Scope: skills.ScopeGlobal})
	if trimmed := strings.TrimSpace(cwd); trimmed != "" {
		roots = append(roots, skills.Root{Dir: filepath.Join(trimmed, ".agents", "skills"), Scope: skills.ScopeProject})
		roots = append(roots, skills.Root{Dir: filepath.Join(trimmed, ".pinecode", "skills"), Scope: skills.ScopeProject})
	}
	for _, extra := range c.Skills {
		if trimmed := strings.TrimSpace(extra); trimmed != "" {
			roots = append(roots, skills.Root{Dir: trimmed, Scope: skills.ScopeGlobal})
		}
	}

	return roots
}

// DisabledSkillsFile is the list of skills the user switched off. It is one file
// rather than a marker inside each skill, because the directories skills are
// installed into are not all ours.
func (c Config) DisabledSkillsFile() string {
	return filepath.Join(Home(), "skills.disabled")
}
