// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

// AbsolutePath mirrors the contract schema "AbsolutePath".
type AbsolutePath string

// Agent.Color mirrors the contract schema "Agent.Color".
type AgentColor string

// Agent.ID mirrors the contract schema "Agent.ID".
type AgentID string

// AgentInfo mirrors the contract schema "Agent.Info".
type AgentInfo struct {
	Color        *AgentColor       `json:"color,omitempty"`
	Description  *string           `json:"description,omitempty"`
	Hidden       bool              `json:"hidden"`
	ID           AgentID           `json:"id"`
	Instructions any               `json:"instructions,omitempty"`
	Mode         string            `json:"mode"`
	Model        *ModelRef         `json:"model,omitempty"`
	Name         string            `json:"name"`
	Permissions  PermissionRuleset `json:"permissions"`
	Request      ProviderRequest   `json:"request"`
	Steps        *int64            `json:"steps,omitempty"`
	System       *string           `json:"system,omitempty"`
}

// CommandInfo mirrors the contract schema "Command.Info".
type CommandInfo struct {
	Description *string     `json:"description,omitempty"`
	Name        string      `json:"name"`
	ProviderID  *ProviderID `json:"providerID,omitempty"`
}

type ConfigAgentEncodedRequest struct {
	Body    map[string]JSONValue `json:"body,omitempty"`
	Headers map[string]string    `json:"headers,omitempty"`
}

// ConfigAgentEncoded mirrors the contract schema "Config.AgentEncoded".
type ConfigAgentEncoded struct {
	Color       *string                    `json:"color,omitempty"`
	Description *string                    `json:"description,omitempty"`
	Disabled    *bool                      `json:"disabled,omitempty"`
	Hidden      *bool                      `json:"hidden,omitempty"`
	Mode        *string                    `json:"mode,omitempty"`
	Model       any                        `json:"model,omitempty"`
	Permissions *PermissionRuleset         `json:"permissions,omitempty"`
	Request     *ConfigAgentEncodedRequest `json:"request,omitempty"`
	Steps       *int64                     `json:"steps,omitempty"`
	System      *string                    `json:"system,omitempty"`
}

// ConfigCommandEncoded mirrors the contract schema "Config.CommandEncoded".
type ConfigCommandEncoded struct {
	Agent       *string `json:"agent,omitempty"`
	Description *string `json:"description,omitempty"`
	Model       any     `json:"model,omitempty"`
	Subagent    *bool   `json:"subagent,omitempty"`
	// Deprecated alias for subagent.
	Subtask  *bool  `json:"subtask,omitempty"`
	Template string `json:"template"`
}

// ConfigDirectoryEncoded mirrors the contract schema "Config.DirectoryEncoded".
type ConfigDirectoryEncoded struct {
	Path AbsolutePath `json:"path"`
	Type string       `json:"type" enum:"directory"`
}

// ConfigDocumentEncoded mirrors the contract schema "Config.DocumentEncoded".
type ConfigDocumentEncoded struct {
	Info ConfigInfoEncoded `json:"info"`
	Path *AbsolutePath     `json:"path,omitempty"`
	Type string            `json:"type" enum:"document"`
}

// Config.Entry mirrors the contract schema "Config.Entry".
// JSONValue is one JSON value: what an open record holds.
//
// The contract keeps a few shapes loose on purpose (metadata, native, tool
// input), and `map[string]JSONValue` publishes as a bare object the generator can only
// write as `{}` - a type nothing can read a key from. Naming the value gives the
// record an index signature.
type JSONValue struct {
	Value any `json:"-"`
}

type ConfigEntry struct {
	Value any `json:"-"`
}

type ConfigInfoEncodedCompactionKeep struct {
	Tokens *int64 `json:"tokens,omitempty"`
}

type ConfigInfoEncodedCompaction struct {
	Auto       *bool                            `json:"auto,omitempty"`
	Background *bool                            `json:"background,omitempty"`
	Buffer     any                              `json:"buffer,omitempty"`
	Keep       *ConfigInfoEncodedCompactionKeep `json:"keep,omitempty"`
}

type ConfigInfoEncodedEnterprise struct {
	URL *string `json:"url,omitempty"`
}

type ConfigInfoEncodedExperimentalPoliciesItem struct {
	Action   string `json:"action"`
	Effect   string `json:"effect"`
	Resource string `json:"resource"`
}

type ConfigInfoEncodedExperimental struct {
	AllFlags             *bool                                       `json:"all_flags,omitempty"`
	Artifacts            *bool                                       `json:"artifacts,omitempty"`
	BrowserStreamTunnel  *bool                                       `json:"browser_stream_tunnel,omitempty"`
	CodeMode             *string                                     `json:"codemode,omitempty" enum:"off,mcp,full"`
	CodemodeAgents       *bool                                       `json:"codemode_agents,omitempty"`
	CodemodeVm           *bool                                       `json:"codemode_vm,omitempty"`
	CompactionJobs       *bool                                       `json:"compaction_jobs,omitempty"`
	ConsoleWatches       *bool                                       `json:"console_watches,omitempty"`
	FullCodemode         *bool                                       `json:"full_codemode,omitempty"`
	GoogleAiPlan         *bool                                       `json:"google_ai_plan,omitempty"`
	HomeMemory           *bool                                       `json:"home_memory,omitempty"`
	ImageGenerate        any                                         `json:"image_generate,omitempty"`
	LocationIdleTimeout  any                                         `json:"location_idle_timeout,omitempty"`
	Machines             *bool                                       `json:"machines,omitempty"`
	MaxCostUSD           *float64                                    `json:"max_cost_usd,omitempty"`
	MCPSkills            *bool                                       `json:"mcp_skills,omitempty"`
	MediaBlob            *bool                                       `json:"media_blob,omitempty"`
	ModelSpeeds          *bool                                       `json:"model_speeds,omitempty"`
	OpencodeAPI          *bool                                       `json:"opencode_api,omitempty"`
	PartRows             *bool                                       `json:"part_rows,omitempty"`
	Policies             []ConfigInfoEncodedExperimentalPoliciesItem `json:"policies,omitempty"`
	PortableShellScanner *bool                                       `json:"portable_shell_scanner,omitempty"`
	ProjectOverlay       *bool                                       `json:"project_overlay,omitempty"`
	SqliteFts            *bool                                       `json:"sqlite_fts,omitempty"`
	SubagentDepth        *int64                                      `json:"subagent_depth,omitempty"`
	Todo                 *bool                                       `json:"todo,omitempty"`
	VideoGenerate        any                                         `json:"video_generate,omitempty"`
}

type ConfigInfoEncodedMCPTimeout struct {
	Catalog   *int64 `json:"catalog,omitempty"`
	Execution *int64 `json:"execution,omitempty"`
	Startup   *int64 `json:"startup,omitempty"`
}

type ConfigInfoEncodedMCP struct {
	Servers map[string]JSONValue         `json:"servers,omitempty"`
	Timeout *ConfigInfoEncodedMCPTimeout `json:"timeout,omitempty"`
}

type ConfigInfoEncodedMediaImage struct {
	AutoResize     *bool  `json:"auto_resize,omitempty"`
	MaxBase64Bytes *int64 `json:"max_base64_bytes,omitempty"`
	MaxHeight      *int64 `json:"max_height,omitempty"`
	MaxWidth       *int64 `json:"max_width,omitempty"`
}

type ConfigInfoEncodedMedia struct {
	Image *ConfigInfoEncodedMediaImage `json:"image,omitempty"`
}

type ConfigInfoEncodedPoliciesItem struct {
	Action   string `json:"action"`
	Effect   string `json:"effect"`
	Resource string `json:"resource"`
}

type ConfigInfoEncodedToolOutput struct {
	MaxBytes *int64 `json:"max_bytes,omitempty"`
	MaxLines *int64 `json:"max_lines,omitempty"`
}

type ConfigInfoEncodedWatcher struct {
	Ignore []string `json:"ignore,omitempty"`
}

type ConfigInfoEncodedDesktop struct {
	Browser *string `json:"browser,omitempty"`
	Enabled bool    `json:"enabled"`
}

// ConfigInfoEncoded mirrors the contract schema "Config.InfoEncoded".
type ConfigInfoEncoded struct {
	Schema       *string                          `json:"$schema,omitempty"`
	Agents       map[string]ConfigAgentEncoded    `json:"agents,omitempty"`
	Automations  *bool                            `json:"automations,omitempty"`
	Commands     map[string]ConfigCommandEncoded  `json:"commands,omitempty"`
	Compaction   *ConfigInfoEncodedCompaction     `json:"compaction,omitempty"`
	DefaultAgent *string                          `json:"default_agent,omitempty"`
	Desktop      *ConfigInfoEncodedDesktop        `json:"desktop,omitempty"`
	Enterprise   *ConfigInfoEncodedEnterprise     `json:"enterprise,omitempty"`
	Experimental *ConfigInfoEncodedExperimental   `json:"experimental,omitempty"`
	Formatter    any                              `json:"formatter,omitempty"`
	Instructions []string                         `json:"instructions,omitempty"`
	LSP          any                              `json:"lsp,omitempty"`
	MCP          *ConfigInfoEncodedMCP            `json:"mcp,omitempty"`
	Media        *ConfigInfoEncodedMedia          `json:"media,omitempty"`
	Model        any                              `json:"model,omitempty"`
	Permissions  *PermissionRuleset               `json:"permissions,omitempty"`
	Plugins      []any                            `json:"plugins,omitempty"`
	Policies     []ConfigInfoEncodedPoliciesItem  `json:"policies,omitempty"`
	Providers    map[string]ConfigProviderEncoded `json:"providers,omitempty"`
	References   map[string]JSONValue             `json:"references,omitempty"`
	Share        *string                          `json:"share,omitempty"`
	Shell        *string                          `json:"shell,omitempty"`
	Skills       []string                         `json:"skills,omitempty"`
	Snapshots    *bool                            `json:"snapshots,omitempty"`
	Timezone     *string                          `json:"timezone,omitempty"`
	ToolOutput   *ConfigInfoEncodedToolOutput     `json:"tool_output,omitempty"`
	Update       *string                          `json:"update,omitempty"`
	Username     *string                          `json:"username,omitempty"`
	Warming      any                              `json:"warming,omitempty"`
	Watcher      *ConfigInfoEncodedWatcher        `json:"watcher,omitempty"`
	Websearch    any                              `json:"websearch,omitempty"`
	Worktree     *ConfigWorktree                  `json:"worktree,omitempty"`
}

// ConfigLSPServerEncoded mirrors the contract schema "Config.LSP.ServerEncoded".
type ConfigLSPServerEncoded struct {
	Command        []string             `json:"command"`
	Disabled       *bool                `json:"disabled,omitempty"`
	Env            map[string]string    `json:"env,omitempty"`
	Extensions     []string             `json:"extensions,omitempty"`
	Initialization map[string]JSONValue `json:"initialization,omitempty"`
}

// ConfigModelCapabilities mirrors the contract schema "Config.Model.Capabilities".
type ConfigModelCapabilities struct {
	Freeform    []ToolFreeformFormat  `json:"freeform,omitempty"`
	Input       []string              `json:"input,omitempty"`
	Output      []string              `json:"output,omitempty"`
	Reasoning   *ConfigModelReasoning `json:"reasoning,omitempty"`
	Temperature *bool                 `json:"temperature,omitempty"`
	Tools       *bool                 `json:"tools,omitempty"`
}

// Config.Model.Reasoning mirrors the contract schema "Config.Model.Reasoning".
type ConfigModelReasoning any

// Config.Model.Settings mirrors the contract schema "Config.Model.Settings".
type ConfigModelSettings any

// Config.Model.VariantSettings mirrors the contract schema "Config.Model.VariantSettings".
type ConfigModelVariantSettings any

type ConfigModelEncodedLimit struct {
	Context *int64 `json:"context,omitempty"`
	Input   *int64 `json:"input,omitempty"`
	Output  *int64 `json:"output,omitempty"`
}

type ConfigModelEncodedVariantsItem struct {
	Body     map[string]JSONValue        `json:"body,omitempty"`
	Headers  map[string]string           `json:"headers,omitempty"`
	ID       string                      `json:"id"`
	Settings *ConfigModelVariantSettings `json:"settings,omitempty"`
}

// ConfigModelEncoded mirrors the contract schema "Config.ModelEncoded".
type ConfigModelEncoded struct {
	Body          map[string]JSONValue     `json:"body,omitempty"`
	Capabilities  *ConfigModelCapabilities `json:"capabilities,omitempty"`
	Compatibility *ModelCompatibility      `json:"compatibility,omitempty"`
	Cost          any                      `json:"cost,omitempty"`
	Disabled      *bool                    `json:"disabled,omitempty"`
	Family        *string                  `json:"family,omitempty"`
	Headers       map[string]string        `json:"headers,omitempty"`
	Limit         *ConfigModelEncodedLimit `json:"limit,omitempty"`
	ModelID       *string                  `json:"modelID,omitempty"`
	Name          *string                  `json:"name,omitempty"`
	Package       *string                  `json:"package,omitempty"`
	// Release date as YYYY-MM-DD or YYYY-MM
	ReleaseDate *string                          `json:"releaseDate,omitempty"`
	Settings    *ConfigModelSettings             `json:"settings,omitempty"`
	Type        *ModelType                       `json:"type,omitempty"`
	Variants    []ConfigModelEncodedVariantsItem `json:"variants,omitempty"`
}

// Config.ModelShort mirrors the contract schema "Config.ModelShort".
type ConfigModelShort string

type ConfigPatchAgentsTitle struct {
	Model *ConfigModelShort `json:"model,omitempty"`
}

type ConfigPatchAgents struct {
	Title *ConfigPatchAgentsTitle `json:"title,omitempty"`
}

type ConfigPatchDesktop struct {
	Browser *string `json:"browser,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

// ConfigPatch mirrors the contract schema "Config.Patch".
type ConfigPatch struct {
	Agents     *ConfigPatchAgents  `json:"agents,omitempty"`
	CodeMode   *string             `json:"codemode,omitempty" enum:"off,mcp,full"`
	Desktop    *ConfigPatchDesktop `json:"desktop,omitempty"`
	MaxCostUSD *float64            `json:"max_cost_usd,omitempty"`
	Model      *ConfigModelShort   `json:"model,omitempty"`
	Shell      *string             `json:"shell,omitempty"`
}

// Config.Provider.Settings mirrors the contract schema "Config.Provider.Settings".
type ConfigProviderSettings any

// ConfigProviderEncoded mirrors the contract schema "Config.ProviderEncoded".
type ConfigProviderEncoded struct {
	Body          map[string]JSONValue          `json:"body,omitempty"`
	Canonical     *ProviderID                   `json:"canonical,omitempty"`
	Compatibility *ProviderCompatibility        `json:"compatibility,omitempty"`
	Env           []string                      `json:"env,omitempty"`
	Headers       map[string]string             `json:"headers,omitempty"`
	Models        map[string]ConfigModelEncoded `json:"models,omitempty"`
	Name          *string                       `json:"name,omitempty"`
	Package       *string                       `json:"package,omitempty"`
	Settings      *ConfigProviderSettings       `json:"settings,omitempty"`
}

// ConfigWorktree mirrors the contract schema "Config.Worktree".
type ConfigWorktree struct {
	Directory string `json:"directory"`
}

// ConfigShellOption mirrors the contract schema "ConfigShell.Option".
type ConfigShellOption struct {
	Acceptable bool   `json:"acceptable"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	Portable   bool   `json:"portable,omitempty"`
}

// ConfigShellTestRequestBody configures POST /api/config/shell/test.
type ConfigShellTestRequestBody struct {
	Mode  string `enum:"basic,pty,all" json:"mode,omitempty"`
	Shell string `json:"shell,omitempty"`
}

// ConfigShellTestCheck holds the result of a single shell self-test probe.
type ConfigShellTestCheck struct {
	DurationMS    int64  `json:"durationMs"`
	Error         string `json:"error,omitempty"`
	ExitCode      int    `json:"exitCode"`
	InteractiveOK *bool  `json:"interactiveOk,omitempty"`
	IsTTY         *bool  `json:"isTty,omitempty"`
	OK            bool   `json:"ok"`
	Output        string `json:"output"`
	UTF8OK        bool   `json:"utf8Ok"`
}

// ConfigShellTestResult is returned by POST /api/config/shell/test.
type ConfigShellTestResult struct {
	Acceptable bool                  `json:"acceptable"`
	Basic      *ConfigShellTestCheck `json:"basic,omitempty"`
	HostOS     string                `json:"hostOS"`
	PTY        *ConfigShellTestCheck `json:"pty,omitempty"`
	Portable   bool                  `json:"portable"`
	ShellKind  string                `json:"shellKind"`
	ShellName  string                `json:"shellName"`
	ShellPath  string                `json:"shellPath"`
}

// ConfigBrowserOption describes one detected Chromium-family browser on the host.
type ConfigBrowserOption struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// ConfigEgressDomainRule assigns an egress policy decision to a domain pattern.
type ConfigEgressDomainRule struct {
	Effect  string `enum:"allow,ask,deny" json:"effect"`
	Pattern string `json:"pattern"`
}

// ConfigEgressCredentialView describes one configured brokered credential without exposing its secret plaintext.
type ConfigEgressCredentialView struct {
	AllowedHosts   []string `json:"allowedHosts"`
	AllowedMethods []string `json:"allowedMethods,omitempty"`
	AllowedPaths   []string `json:"allowedPaths,omitempty"`
	EnvName        string   `json:"envName"`
	HasSecret      bool     `json:"hasSecret"`
	Name           string   `json:"name"`
	SecretPreview  string   `json:"secretPreview,omitempty"`
}

// ConfigEgressCredentialInput updates or creates a brokered credential. Leaving Secret empty preserves an existing secret.
type ConfigEgressCredentialInput struct {
	AllowedHosts   []string `json:"allowedHosts"`
	AllowedMethods []string `json:"allowedMethods,omitempty"`
	AllowedPaths   []string `json:"allowedPaths,omitempty"`
	EnvName        string   `json:"envName"`
	Name           string   `json:"name"`
	Secret         string   `json:"secret,omitempty"`
}

// ConfigEgressState is returned by GET/PATCH /api/config/egress.
type ConfigEgressState struct {
	Credentials   []ConfigEgressCredentialView `json:"credentials"`
	DefaultPolicy string                       `enum:"allow,ask,deny" json:"defaultPolicy"`
	DomainRules   []ConfigEgressDomainRule     `json:"domainRules"`
	Enabled       bool                         `json:"enabled"`
	HTTPProxyURL  string                       `json:"httpProxyUrl,omitempty"`
	SOCKSProxyURL string                       `json:"socksProxyUrl,omitempty"`
}

// ConfigEgressUpdateBody updates the loopback egress proxy & credential broker configuration.
type ConfigEgressUpdateBody struct {
	Credentials   []ConfigEgressCredentialInput `json:"credentials,omitempty"`
	DefaultPolicy *string                       `enum:"allow,ask,deny" json:"defaultPolicy,omitempty"`
	DomainRules   []ConfigEgressDomainRule      `json:"domainRules,omitempty"`
	Enabled       *bool                         `json:"enabled,omitempty"`
}

// Event.ID mirrors the contract schema "Event.ID".
type EventID string

// Event.Seq mirrors the contract schema "Event.Seq".
type EventSeq int64

// Event.VersionEncoded_c77c5abcb68d mirrors the contract schema "Event.VersionEncoded_c77c5abcb68d".
type EventVersionEncodedC77c5abcb68d float64

// FileDiffInfo mirrors the contract schema "FileDiff.Info".
type FileDiffInfo struct {
	Additions int64  `json:"additions"`
	Deletions int64  `json:"deletions"`
	File      string `json:"file"`
	More      *bool  `json:"more,omitempty"`
	Patch     string `json:"patch"`
	Status    string `json:"status"`
}

type FileNotFoundErrorEncoded struct {
	Tag     string `json:"_tag" enum:"FileNotFoundError"`
	Message string `json:"message"`
	Path    string `json:"path"`
}

// FileSystemEntry mirrors the contract schema "FileSystem.Entry".
type FileSystemEntry struct {
	Path RelativePath `json:"path"`
	Type string       `json:"type"`
}

// FileSystemWrite mirrors the contract schema "FileSystem.Write".
type FileSystemWrite struct {
	Path AbsolutePath `json:"path"`
}

// Form.Answer mirrors the contract schema "Form.Answer".
type FormAnswer map[string]FormValue

// FormBooleanField mirrors the contract schema "Form.BooleanField".
type FormBooleanField struct {
	Default     *bool      `json:"default,omitempty"`
	Description *string    `json:"description,omitempty"`
	Hidden      *bool      `json:"hidden,omitempty"`
	Key         string     `json:"key"`
	Required    *bool      `json:"required,omitempty"`
	Title       *string    `json:"title,omitempty"`
	Type        string     `json:"type" enum:"boolean"`
	When        []FormWhen `json:"when,omitempty"`
}

// FormExternalField mirrors the contract schema "Form.ExternalField".
type FormExternalField struct {
	Description *string `json:"description,omitempty"`
	Key         string  `json:"key"`
	Title       *string `json:"title,omitempty"`
	Type        string  `json:"type" enum:"external"`
	URL         string  `json:"url"`
}

// Form.Field mirrors the contract schema "Form.Field".
type FormField struct {
	Value any `json:"-"`
}

// Form.Fields mirrors the contract schema "Form.Fields".
type FormFields []FormField

// Form.ID mirrors the contract schema "Form.ID".
type FormID string

// FormInfo mirrors the contract schema "Form.Info".
type FormInfo struct {
	Fields    FormFields    `json:"fields"`
	ID        FormID        `json:"id"`
	Metadata  *FormMetadata `json:"metadata,omitempty"`
	SessionID string        `json:"sessionID"`
	Title     string        `json:"title"`
}

// FormIntegerField mirrors the contract schema "Form.IntegerField".
type FormIntegerField struct {
	Default     any        `json:"default,omitempty"`
	Description *string    `json:"description,omitempty"`
	Hidden      *bool      `json:"hidden,omitempty"`
	Key         string     `json:"key"`
	Maximum     any        `json:"maximum,omitempty"`
	Minimum     any        `json:"minimum,omitempty"`
	Required    *bool      `json:"required,omitempty"`
	Title       *string    `json:"title,omitempty"`
	Type        string     `json:"type" enum:"integer"`
	When        []FormWhen `json:"when,omitempty"`
}

// Form.Metadata mirrors the contract schema "Form.Metadata".
type FormMetadata map[string]JSONValue

// FormMultiselectField mirrors the contract schema "Form.MultiselectField".
type FormMultiselectField struct {
	Custom      *bool        `json:"custom,omitempty"`
	Default     []string     `json:"default,omitempty"`
	Description *string      `json:"description,omitempty"`
	Hidden      *bool        `json:"hidden,omitempty"`
	Key         string       `json:"key"`
	MaxItems    *int64       `json:"maxItems,omitempty"`
	MinItems    *int64       `json:"minItems,omitempty"`
	Options     []FormOption `json:"options"`
	Required    *bool        `json:"required,omitempty"`
	Title       *string      `json:"title,omitempty"`
	Type        string       `json:"type" enum:"multiselect"`
	When        []FormWhen   `json:"when,omitempty"`
}

// FormNumberField mirrors the contract schema "Form.NumberField".
type FormNumberField struct {
	Default     any        `json:"default,omitempty"`
	Description *string    `json:"description,omitempty"`
	Hidden      *bool      `json:"hidden,omitempty"`
	Key         string     `json:"key"`
	Maximum     any        `json:"maximum,omitempty"`
	Minimum     any        `json:"minimum,omitempty"`
	Required    *bool      `json:"required,omitempty"`
	Title       *string    `json:"title,omitempty"`
	Type        string     `json:"type" enum:"number"`
	When        []FormWhen `json:"when,omitempty"`
}

// FormOption mirrors the contract schema "Form.Option".
type FormOption struct {
	Description *string `json:"description,omitempty"`
	Label       string  `json:"label"`
	Value       string  `json:"value"`
}

// FormReply mirrors the contract schema "Form.Reply".
type FormReply struct {
	Answer FormAnswer `json:"answer"`
}

// FormStringField mirrors the contract schema "Form.StringField".
type FormStringField struct {
	Custom      *bool        `json:"custom,omitempty"`
	Default     *string      `json:"default,omitempty"`
	Description *string      `json:"description,omitempty"`
	Format      *string      `json:"format,omitempty"`
	Hidden      *bool        `json:"hidden,omitempty"`
	Key         string       `json:"key"`
	MaxLength   *int64       `json:"maxLength,omitempty"`
	MinLength   *int64       `json:"minLength,omitempty"`
	Options     []FormOption `json:"options,omitempty"`
	Pattern     *string      `json:"pattern,omitempty"`
	Placeholder *string      `json:"placeholder,omitempty"`
	Required    *bool        `json:"required,omitempty"`
	Title       *string      `json:"title,omitempty"`
	Type        string       `json:"type" enum:"string"`
	When        []FormWhen   `json:"when,omitempty"`
}

// Form.Value mirrors the contract schema "Form.Value".
type FormValue any

// FormWhen mirrors the contract schema "Form.When".
type FormWhen struct {
	Key   string `json:"key"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

type FormAlreadySettledErrorEncoded struct {
	Tag     string `json:"_tag" enum:"FormAlreadySettledError"`
	ID      string `json:"id"`
	Message string `json:"message"`
}

type FormNotFoundErrorEncoded struct {
	Tag     string `json:"_tag" enum:"FormNotFoundError"`
	ID      string `json:"id"`
	Message string `json:"message"`
}

// Integration.ID mirrors the contract schema "Integration.ID".
type IntegrationID string

// JobCodeMode mirrors the contract schema "Job.CodeMode".
type JobCodeMode struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind" enum:"codemode"`
	SessionID SessionID `json:"sessionID"`
	Status    JobStatus `json:"status" enum:"running,completed,error,cancelled"`
	Time      JobTime   `json:"time"`
	Title     *string   `json:"title,omitempty"`
}

// JobImage mirrors the contract schema "Job.Image".
type JobImage struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind" enum:"image"`
	Model     string    `json:"model"`
	Path      string    `json:"path"`
	SessionID SessionID `json:"sessionID"`
	Status    JobStatus `json:"status" enum:"running,completed,error,cancelled"`
	Time      JobTime   `json:"time"`
	Title     *string   `json:"title,omitempty"`
}

// Job.Info mirrors the contract schema "Job.Info".
type JobInfo struct {
	Value any `json:"-"`
}

// JobKind lists the "Job.Kind" values.
type JobKind string

const (
	JobKindShell    JobKind = "shell"
	JobKindSubagent JobKind = "subagent"
	JobKindImage    JobKind = "image"
	JobKindVideo    JobKind = "video"
	JobKindCodemode JobKind = "codemode"
)

// JobShell mirrors the contract schema "Job.Shell".
type JobShell struct {
	Command   string    `json:"command"`
	ID        string    `json:"id"`
	Kind      string    `json:"kind" enum:"shell"`
	SessionID SessionID `json:"sessionID"`
	ShellID   string    `json:"shellID"`
	Status    JobStatus `json:"status" enum:"running,completed,error,cancelled"`
	Time      JobTime   `json:"time"`
	Title     *string   `json:"title,omitempty"`
}

// JobStatus lists the "Job.Status" values.
type JobStatus string

const (
	JobStatusRunning   JobStatus = "running"
	JobStatusCompleted JobStatus = "completed"
	JobStatusError     JobStatus = "error"
	JobStatusCancelled JobStatus = "cancelled"
)

// JobSubagent mirrors the contract schema "Job.Subagent".
type JobSubagent struct {
	Agent          string    `json:"agent"`
	ChildSessionID SessionID `json:"childSessionID"`
	Description    string    `json:"description"`
	ID             string    `json:"id"`
	Kind           string    `json:"kind" enum:"subagent"`
	SessionID      SessionID `json:"sessionID"`
	Status         JobStatus `json:"status" enum:"running,completed,error,cancelled"`
	Time           JobTime   `json:"time"`
	Title          *string   `json:"title,omitempty"`
}

// JobTime mirrors the contract schema "Job.Time".
type JobTime struct {
	Completed *float64 `json:"completed,omitempty"`
	// Start time in milliseconds since the Unix epoch
	Started float64 `json:"started"`
}

// JobVideo mirrors the contract schema "Job.Video".
type JobVideo struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind" enum:"video"`
	Path      string    `json:"path"`
	SessionID SessionID `json:"sessionID"`
	Status    JobStatus `json:"status" enum:"running,completed,error,cancelled"`
	Time      JobTime   `json:"time"`
	Title     *string   `json:"title,omitempty"`
}

type LocationPublicInfoProject struct {
	Canonical AbsolutePath `json:"canonical"`
	Directory AbsolutePath `json:"directory"`
	ID        ProjectID    `json:"id"`
}

// LocationPublicInfo mirrors the contract schema "Location.PublicInfo".
type LocationPublicInfo struct {
	Directory AbsolutePath              `json:"directory"`
	Project   LocationPublicInfoProject `json:"project"`
}

// LocationPublicRef mirrors the contract schema "Location.PublicRef".
type LocationPublicRef struct {
	Directory AbsolutePath `json:"directory"`
}

// LocationRef mirrors the contract schema "Location.Ref".
type LocationRef struct {
	Directory   AbsolutePath `json:"directory"`
	WorkspaceID *WorkspaceID `json:"workspaceID,omitempty"`
}

type LocationNotFoundErrorEncoded struct {
	Tag      string            `json:"_tag" enum:"LocationNotFoundError"`
	Location LocationPublicRef `json:"location"`
	Message  string            `json:"message"`
}

// McpResource mirrors the contract schema "Mcp.Resource".
type McpResource struct {
	Description *string `json:"description,omitempty"`
	MimeType    *string `json:"mimeType,omitempty"`
	Name        string  `json:"name"`
	Server      string  `json:"server"`
	URI         string  `json:"uri"`
}

// McpResourceCatalog mirrors the contract schema "Mcp.ResourceCatalog".
type McpResourceCatalog struct {
	Resources []McpResource         `json:"resources"`
	Templates []McpResourceTemplate `json:"templates"`
}

// McpResourceTemplate mirrors the contract schema "Mcp.ResourceTemplate".
type McpResourceTemplate struct {
	Description *string `json:"description,omitempty"`
	MimeType    *string `json:"mimeType,omitempty"`
	Name        string  `json:"name"`
	Server      string  `json:"server"`
	URITemplate string  `json:"uriTemplate"`
}

// McpServer mirrors the contract schema "Mcp.Server".
type McpServer struct {
	IntegrationID *IntegrationID `json:"integrationID,omitempty"`
	Name          string         `json:"name"`
	Scope         *McpScope      `json:"scope,omitempty"`
	Status        McpStatus      `json:"status"`
	Title         *string        `json:"title,omitempty"`
}

// McpScope says which file a server declaration lives in.
//
// It is "project" rather than "local" on purpose: "local" already means the stdio
// transport in this contract, and a word that means two things is a bug waiting to
// be written.
type McpScope string

const (
	// McpScopeProject is the workspace's own <cwd>/.pinecode/mcp.json, which
	// travels with the checkout.
	McpScopeProject McpScope = "project"
	// McpScopeGlobal is <pinecode home>/mcp.json, shared by every workspace.
	McpScopeGlobal McpScope = "global"
)

// McpToolInfo is one tool a server offered, as a screen lists it.
type McpToolInfo struct {
	// Description is what the server says the tool does. It is often long, which is
	// why a screen shows one truncated line of it and the rest behind a click.
	Description *string `json:"description,omitempty"`
	// Enabled is false for a tool the reader switched off, which keeps it out of
	// the model's tool list without removing the server.
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	// Schema is the JSON Schema of the tool's arguments, as the server sent it, so
	// a reader can see what a call takes without opening the server's own docs.
	Schema *JSONValue `json:"schema,omitempty"`
}

// McpServerDetail mirrors the contract schema "Mcp.ServerDetail".
//
// It is what the editor reads and what a save answers with. Environment and
// header values are always Redacted: a secret that has been typed once does not
// need to travel back to the browser to be editable.
type McpServerDetail struct {
	Args          []string          `json:"args"`
	Command       string            `json:"command"`
	Disabled      bool              `json:"disabled"`
	DisabledTools []string          `json:"disabledTools"`
	Environment   map[string]string `json:"environment"`
	// Error explains a failed server, empty otherwise.
	Error *string `json:"error,omitempty"`
	// Fingerprint identifies the exact declaration on disk, so a save can refuse
	// to overwrite one that changed since this was read.
	Fingerprint string            `json:"fingerprint"`
	Headers     map[string]string `json:"headers"`
	Name        string            `json:"name"`
	Scope       McpScope          `json:"scope" enum:"project,global"`
	Status      McpStatus         `json:"status"`
	// Tools is what the connected server offered; empty until it connects.
	Tools     []McpToolInfo `json:"tools"`
	Transport string        `json:"transport" enum:"stdio,http,sse"`
	URL       string        `json:"url"`
}

// McpServerSetBody mirrors the contract schema "Mcp.ServerSet".
//
// It is the declaration alone: the status, the fingerprint and the discovered
// tools are the server's to report, not the editor's to set.
type McpServerSetBody struct {
	// Args is only meaningful for a stdio server, so it is optional.
	Args []string `json:"args,omitempty"`
	// Command is the stdio program; a remote server leaves it out.
	Command  string `json:"command,omitempty"`
	Disabled bool   `json:"disabled"`
	// DisabledTools names the tools of this server the model is not offered.
	DisabledTools []string `json:"disabledTools"`
	// Environment is the stdio environment; values may be "<redacted>" to keep
	// what the file already holds.
	Environment map[string]string `json:"environment,omitempty"`
	// Headers are a remote server's static request headers, and follow the same
	// masking rule as Environment.
	Headers map[string]string `json:"headers,omitempty"`
	// Transport decides which of Command/URL is required.
	Transport string `json:"transport" enum:"stdio,http,sse"`
	// URL is the remote endpoint; a stdio server leaves it out.
	URL string `json:"url,omitempty"`
}

// McpStatus is an MCP server's status, one of the branches below. The field used
// to be `any`, which the generator could only publish as `unknown`, so no screen
// could read the state it renders.
type McpStatus struct {
	Value any `json:"-"`
}

// McpStatusConnected mirrors the contract schema "Mcp.Status.Connected".
type McpStatusConnected struct {
	Status string `json:"status" enum:"connected"`
}

// McpStatusDisabled mirrors the contract schema "Mcp.Status.Disabled".
type McpStatusDisabled struct {
	Status string `json:"status" enum:"disabled"`
}

// McpStatusFailed mirrors the contract schema "Mcp.Status.Failed".
type McpStatusFailed struct {
	Error  string `json:"error"`
	Status string `json:"status" enum:"failed"`
}

// McpStatusNeedsAuth mirrors the contract schema "Mcp.Status.NeedsAuth".
type McpStatusNeedsAuth struct {
	Error  string `json:"error"`
	Status string `json:"status" enum:"needs_auth"`
}

// McpStatusPending mirrors the contract schema "Mcp.Status.Pending".
type McpStatusPending struct {
	Status string `json:"status" enum:"pending"`
}

// MediaHash mirrors the contract schema "MediaHash".
type MediaHash string

type MessageNotFoundErrorEncoded struct {
	Tag       string `json:"_tag" enum:"MessageNotFoundError"`
	Message   string `json:"message"`
	MessageID string `json:"messageID"`
	SessionID string `json:"sessionID"`
}

// ModelCacheFormat lists the "Model.CacheFormat" values.
type ModelCacheFormat string

const (
	ModelCacheFormatAnthropic ModelCacheFormat = "anthropic"
	ModelCacheFormatAlibaba   ModelCacheFormat = "alibaba"
)

// ModelCapabilities mirrors the contract schema "Model.Capabilities".
type ModelCapabilities struct {
	Freeform    []ToolFreeformFormat `json:"freeform,omitempty"`
	Input       []string             `json:"input"`
	Output      []string             `json:"output"`
	Temperature *bool                `json:"temperature,omitempty"`
	Tools       bool                 `json:"tools"`
}

// ModelCompatibility mirrors the contract schema "Model.Compatibility".
type ModelCompatibility struct {
	CacheFormat                  *ModelCacheFormat    `json:"cacheFormat,omitempty"`
	MaxTokensField               *ModelMaxTokensField `json:"maxTokensField,omitempty"`
	MediaInput                   *ModelMediaInput     `json:"mediaInput,omitempty"`
	ReasoningField               *ModelReasoningField `json:"reasoningField,omitempty"`
	RequireAssistantAfterTool    *bool                `json:"requireAssistantAfterTool,omitempty"`
	RequireFinishReason          *bool                `json:"requireFinishReason,omitempty"`
	RequireReasoning             *bool                `json:"requireReasoning,omitempty"`
	RequireSignature             *bool                `json:"requireSignature,omitempty"`
	StreamUsage                  *bool                `json:"streamUsage,omitempty"`
	SupportsEffortUpdates        *bool                `json:"supportsEffortUpdates,omitempty"`
	SupportsPromptCacheKey       *bool                `json:"supportsPromptCacheKey,omitempty"`
	SupportsSystemUpdates        *bool                `json:"supportsSystemUpdates,omitempty"`
	SupportsThinkingBlockBinding *bool                `json:"supportsThinkingBlockBinding,omitempty"`
}

type ModelCostCache struct {
	Read  MoneyUSDPerMillionTokens `json:"read"`
	Write MoneyUSDPerMillionTokens `json:"write"`
}

type ModelCostTier struct {
	Size int64  `json:"size"`
	Type string `json:"type"`
}

// ModelCost mirrors the contract schema "Model.Cost".
type ModelCost struct {
	Cache  ModelCostCache           `json:"cache"`
	Input  MoneyUSDPerMillionTokens `json:"input"`
	Output MoneyUSDPerMillionTokens `json:"output"`
	Tier   *ModelCostTier           `json:"tier,omitempty"`
}

type ModelInfoExperimental struct {
	Speed *ModelSpeed `json:"speed,omitempty"`
}

type ModelInfoLimit struct {
	Estimated bool   `json:"estimated,omitempty"`
	Context   int64  `json:"context"`
	Input     *int64 `json:"input,omitempty"`
	Output    int64  `json:"output"`
}

type ModelInfoTime struct {
	Released float64 `json:"released"`
}

// ModelBenchmarkInfo exposes unified cross-provider capability scores
// (Artificial Analysis Intelligence / Coding Index, 0-100 scale) and a concise
// description so models from different providers can be compared on one scale.
type ModelBenchmarkInfo struct {
	Coding       *float64 `json:"coding,omitempty"`
	Intelligence *float64 `json:"intelligence,omitempty"`
	Source       *string  `json:"source,omitempty"`
	Summary      *string  `json:"summary,omitempty"`
}

// ModelPlanInfo describes whether a model is included in the provider's active
// subscription plan (e.g. Command Code GOAT) and its monthly credit pool.
type ModelPlanInfo struct {
	Eligible       bool    `json:"eligible"`
	Free           bool    `json:"free,omitempty"`
	MonthlyCredits *string `json:"monthlyCredits,omitempty"`
	Plan           string  `json:"plan"`
}

// ModelInfo mirrors the contract schema "Model.Info".
type ModelInfo struct {
	Benchmark      *ModelBenchmarkInfo    `json:"benchmark,omitempty"`
	Body           map[string]JSONValue   `json:"body,omitempty"`
	Canonical      *ProviderID            `json:"canonical,omitempty"`
	Capabilities   ModelCapabilities      `json:"capabilities"`
	Compatibility  *ModelCompatibility    `json:"compatibility,omitempty"`
	Cost           []ModelCost            `json:"cost"`
	DefaultVariant *string                `json:"defaultVariant,omitempty"`
	Enabled        bool                   `json:"enabled"`
	Experimental   *ModelInfoExperimental `json:"experimental,omitempty"`
	Family         *string                `json:"family,omitempty"`
	Headers        map[string]string      `json:"headers,omitempty"`
	ID             string                 `json:"id"`
	Knowledge      *string                `json:"knowledge,omitempty"`
	Limit          ModelInfoLimit         `json:"limit"`
	ModelID        string                 `json:"modelID"`
	Name           string                 `json:"name"`
	Package        *string                `json:"package,omitempty"`
	Plan           *ModelPlanInfo         `json:"plan,omitempty"`
	ProviderID     ProviderID             `json:"providerID"`
	Settings       *ModelSettings         `json:"settings,omitempty"`
	Status         string                 `json:"status"`
	Time           ModelInfoTime          `json:"time"`
	Type           *ModelType             `json:"type,omitempty"`
	Variants       []ModelVariant         `json:"variants"`
}

// ModelMaxTokensField lists the "Model.MaxTokensField" values.
type ModelMaxTokensField string

const (
	ModelMaxTokensFieldMaxCompletionTokens ModelMaxTokensField = "max_completion_tokens"
	ModelMaxTokensFieldMaxTokens           ModelMaxTokensField = "max_tokens"
)

// ModelMediaInput lists the "Model.MediaInput" values.
type ModelMediaInput string

const (
	ModelMediaInputAssets ModelMediaInput = "assets"
	ModelMediaInputState  ModelMediaInput = "state"
	ModelMediaInputRoot   ModelMediaInput = "root"
)

// Model.ReasoningField mirrors the contract schema "Model.ReasoningField".
type ModelReasoningField any

// ModelRef mirrors the contract schema "Model.Ref".
type ModelRef struct {
	ID         string     `json:"id"`
	ProviderID ProviderID `json:"providerID"`
	Variant    *string    `json:"variant,omitempty"`
}

// Model.Settings mirrors the contract schema "Model.Settings".
type ModelSettings any

// ModelSpeed mirrors the contract schema "Model.Speed".
type ModelSpeed struct {
	Base   string `json:"base"`
	Faster bool   `json:"faster"`
	ID     string `json:"id"`
}

// Model.Type mirrors the contract schema "Model.Type".
type ModelType any

// ModelVariant mirrors the contract schema "Model.Variant".
type ModelVariant struct {
	Body     map[string]JSONValue  `json:"body,omitempty"`
	Headers  map[string]string     `json:"headers,omitempty"`
	ID       string                `json:"id"`
	Settings *ModelVariantSettings `json:"settings,omitempty"`
}

// Model.VariantSettings mirrors the contract schema "Model.VariantSettings".
type ModelVariantSettings any

// Money.USD mirrors the contract schema "Money.USD".
type MoneyUSD float64

// Money.USDPerMillionTokens mirrors the contract schema "Money.USDPerMillionTokens".
type MoneyUSDPerMillionTokens float64

// PermissionEffect lists the "Permission.Effect" values.
type PermissionEffect string

const (
	PermissionEffectAllow PermissionEffect = "allow"
	PermissionEffectDeny  PermissionEffect = "deny"
	PermissionEffectAsk   PermissionEffect = "ask"
)

// Permission.ID mirrors the contract schema "Permission.ID".
type PermissionID string

// PermissionReply lists the "Permission.Reply" values.
type PermissionReply string

const (
	PermissionReplyOnce   PermissionReply = "once"
	PermissionReplyAlways PermissionReply = "always"
	PermissionReplyReject PermissionReply = "reject"
)

// PermissionRequest mirrors the contract schema "Permission.Request".
type PermissionRequest struct {
	Action    string               `json:"action"`
	ID        PermissionID         `json:"id"`
	Message   *string              `json:"message,omitempty"`
	Metadata  map[string]JSONValue `json:"metadata,omitempty"`
	Resources []string             `json:"resources"`
	Save      []string             `json:"save,omitempty"`
	SessionID SessionID            `json:"sessionID"`
	Source    *PermissionSource    `json:"source,omitempty"`
}

// PermissionRule mirrors the contract schema "Permission.Rule".
type PermissionRule struct {
	Action   string           `json:"action"`
	Effect   PermissionEffect `json:"effect"`
	Resource string           `json:"resource"`
}

// Permission.Ruleset mirrors the contract schema "Permission.Ruleset".
type PermissionRuleset []PermissionRule

// PermissionSource mirrors the contract schema "Permission.Source".
type PermissionSource struct {
	ID        string `json:"id"`
	MessageID string `json:"messageID"`
	Type      string `json:"type"`
}

type PermissionNotFoundErrorEncoded struct {
	Tag       string `json:"_tag" enum:"PermissionNotFoundError"`
	Message   string `json:"message"`
	RequestID string `json:"requestID"`
}

// PermissionSaved.ID mirrors the contract schema "PermissionSaved.ID".
type PermissionSavedID string

type PermissionSavedInfoTime struct {
	Created float64 `json:"created"`
	Updated float64 `json:"updated"`
}

// PermissionSavedInfo mirrors the contract schema "PermissionSaved.Info".
type PermissionSavedInfo struct {
	Action    string                  `json:"action"`
	ID        PermissionSavedID       `json:"id"`
	ProjectID ProjectID               `json:"projectID"`
	Resource  string                  `json:"resource"`
	Time      PermissionSavedInfoTime `json:"time"`
}

type Project struct {
	Canonical AbsolutePath     `json:"canonical"`
	Commands  *ProjectCommands `json:"commands,omitempty"`
	Icon      *ProjectIcon     `json:"icon,omitempty"`
	ID        ProjectID        `json:"id"`
	Name      *string          `json:"name,omitempty"`
	Sandboxes []string         `json:"sandboxes"`
	Time      ProjectTime      `json:"time"`
	VCS       *ProjectVcs      `json:"vcs,omitempty"`
}

// ProjectCommands mirrors the contract schema "Project.Commands".
type ProjectCommands struct {
	// Startup script to run when creating a new workspace (worktree)
	Start *string `json:"start,omitempty"`
}

// Project.ID mirrors the contract schema "Project.ID".
type ProjectID string

// ProjectIcon mirrors the contract schema "Project.Icon".
type ProjectIcon struct {
	Color    *string `json:"color,omitempty"`
	Override *string `json:"override,omitempty"`
	URL      *string `json:"url,omitempty"`
}

// ProjectTime mirrors the contract schema "Project.Time".
type ProjectTime struct {
	Active   int64  `json:"active"`
	Archived *int64 `json:"archived,omitempty"`
	Created  int64  `json:"created"`
	Updated  int64  `json:"updated"`
}

// Project.Vcs mirrors the contract schema "Project.Vcs".
type ProjectVcs string

// An agent @-mentioned in the prompt, such as @explore, to suggest the model use it. Only the @name in text reaches the model; this records which agent it names and doesn't change the session's own agent.
// PromptAgentAttachment mirrors the contract schema "Prompt.AgentAttachment".
type PromptAgentAttachment struct {
	Mention *PromptMention `json:"mention,omitempty"`
	Name    string         `json:"name"`
}

// Prompt.Base64 mirrors the contract schema "Prompt.Base64".
type PromptBase64 string

// PromptFileAttachment mirrors the contract schema "Prompt.FileAttachment".
type PromptFileAttachment struct {
	Data        PromptBase64     `json:"data"`
	Description *string          `json:"description,omitempty"`
	Mention     *PromptMention   `json:"mention,omitempty"`
	Mime        string           `json:"mime"`
	Name        *string          `json:"name,omitempty"`
	Source      PromptFileSource `json:"source"`
}

// Prompt.FileSource mirrors the contract schema "Prompt.FileSource".
type PromptFileSource any

// PromptMention mirrors the contract schema "Prompt.Mention".
type PromptMention struct {
	End   float64 `json:"end"`
	Start float64 `json:"start"`
	Text  string  `json:"text"`
}

// PromptSkillAttachment mirrors the contract schema "Prompt.SkillAttachment".
type PromptSkillAttachment struct {
	ID      SkillID        `json:"id"`
	Mention *PromptMention `json:"mention,omitempty"`
	Name    SkillName      `json:"name"`
	Text    *string        `json:"text,omitempty"`
}

// PromptInputFileAttachment mirrors the contract schema "PromptInput.FileAttachment".
type PromptInputFileAttachment struct {
	Description *string           `json:"description,omitempty"`
	Mention     *PromptMention    `json:"mention,omitempty"`
	Name        *string           `json:"name,omitempty"`
	Source      *PromptFileSource `json:"source,omitempty"`
	// A file: URL on the server (a file, a directory, or ?start=N&end=M for lines of a text file), a data: URL, or a media: ref from a message. Up to 20 MB.
	URI string `json:"uri"`
}

// PromptInputSkillAttachment mirrors the contract schema "PromptInput.SkillAttachment".
type PromptInputSkillAttachment struct {
	ID      SkillID        `json:"id"`
	Mention *PromptMention `json:"mention,omitempty"`
}

// ProviderCompatibility mirrors the contract schema "Provider.Compatibility".
type ProviderCompatibility struct {
	CacheFormat               *ModelCacheFormat    `json:"cacheFormat,omitempty"`
	MaxTokensField            *ModelMaxTokensField `json:"maxTokensField,omitempty"`
	MediaInput                *ModelMediaInput     `json:"mediaInput,omitempty"`
	ReasoningField            *ModelReasoningField `json:"reasoningField,omitempty"`
	RequireAssistantAfterTool *bool                `json:"requireAssistantAfterTool,omitempty"`
	RequireFinishReason       *bool                `json:"requireFinishReason,omitempty"`
	RequireReasoning          *bool                `json:"requireReasoning,omitempty"`
	RequireSignature          *bool                `json:"requireSignature,omitempty"`
	StreamUsage               *bool                `json:"streamUsage,omitempty"`
	SupportsPromptCacheKey    *bool                `json:"supportsPromptCacheKey,omitempty"`
}

// Provider.ID mirrors the contract schema "Provider.ID".
type ProviderID string

// ProviderInfo mirrors the contract schema "Provider.Info".
type ProviderInfo struct {
	Balance         *ProviderBalanceConfig `json:"balance,omitempty"`
	HasBalanceToken *bool                  `json:"hasBalanceToken,omitempty"`
	HasAPIKey       *bool                  `json:"hasAPIKey,omitempty"`
	Activation      string                 `json:"activation"`
	APIKey          *string                `json:"apiKey,omitempty"`
	APIKeyCommand   *string                `json:"apiKeyCommand,omitempty"`
	BaseURL         *string                `json:"baseURL,omitempty"`
	Body            map[string]JSONValue   `json:"body,omitempty"`
	Canonical       *ProviderID            `json:"canonical,omitempty"`
	Compatibility   *ProviderCompatibility `json:"compatibility,omitempty"`
	DefaultModel    *string                `json:"defaultModel,omitempty"`
	Headers         map[string]string      `json:"headers,omitempty"`
	ID              ProviderID             `json:"id"`
	IntegrationID   *IntegrationID         `json:"integrationID,omitempty"`
	Models          []ProviderModel        `json:"models,omitempty"`
	Name            string                 `json:"name"`
	Package         string                 `json:"package"`
	Settings        *ProviderSettings      `json:"settings,omitempty"`
	Slug            *string                `json:"slug,omitempty"`
	Type            *string                `json:"type,omitempty"`
	Mode            *string                `json:"mode,omitempty"`
	Region          *string                `json:"region,omitempty"`
	KimiIdentity    *string                `json:"kimiIdentity,omitempty"`
	UserAgent       *string                `json:"userAgent,omitempty"`
	// ClientPreset is the simulated client fingerprint of an openai/deepseek
	// row: an id from internal/clientpreset/clients.json. Empty (absent) means
	// no simulation.
	ClientPreset *string            `json:"clientPreset,omitempty"`
	Proxy        *string            `json:"proxy,omitempty"`
	TimeoutMS    *int               `json:"timeoutMS,omitempty"`
	ACP          *ProviderACPConfig `json:"acp,omitempty"`
	// WireAPI is the wire protocol an openai row speaks: "chat" (or absent) for
	// /chat/completions, "responses" for the Responses API.
	WireAPI *string `json:"wireAPI,omitempty"`
}

// ProviderModel mirrors the contract schema "Provider.Model".
type ProviderModel struct {
	Benchmark *ModelBenchmarkInfo `json:"benchmark,omitempty"`
	// ContextWindow is the window in tokens the provider reports, else the one the
	// built-in catalog knows for this model id. Absent when neither says.
	ContextWindow *int64         `json:"context_window,omitempty"`
	ID            string         `json:"id"`
	Name          *string        `json:"name,omitempty"`
	Plan          *ModelPlanInfo `json:"plan,omitempty"`
	// ReasoningLevels and DefaultReasoning carry provider-advertised thinking
	// levels (such as ACP per-model thought_level options or Kimi levels).
	ReasoningLevels  []string `json:"reasoning_levels,omitempty"`
	DefaultReasoning *string  `json:"default_reasoning,omitempty"`
}

// ProviderRequest mirrors the contract schema "Provider.Request".
type ProviderRequest struct {
	Body     map[string]JSONValue `json:"body"`
	Headers  map[string]string    `json:"headers"`
	Settings ProviderSettings     `json:"settings"`
}

// Provider.Settings mirrors the contract schema "Provider.Settings".
type ProviderSettings any

// RelativePath mirrors the contract schema "RelativePath".
type RelativePath string

type ServerInfoCapabilities struct {
	PersistentPTY *bool `json:"persistentPty,omitempty"`
}

type ServerInfoPaths struct {
	Tmp string `json:"tmp"`
}

type ServerInfo struct {
	Capabilities *ServerInfoCapabilities `json:"capabilities,omitempty"`
	Hostname     *string                 `json:"hostname,omitempty"`
	OS           string                  `json:"os,omitempty"`
	Paths        ServerInfoPaths         `json:"paths"`
	Pid          int64                   `json:"pid"`
	URLs         []string                `json:"urls"`
	Version      string                  `json:"version"`
}

type ServiceUnavailableErrorEncoded struct {
	Tag     string  `json:"_tag" enum:"ServiceUnavailableError"`
	Message string  `json:"message"`
	Service *string `json:"service,omitempty"`
}

// Session.ID mirrors the contract schema "Session.ID".
type SessionID string

type SessionInboxCompactionTime struct {
	Created float64 `json:"created"`
}

// SessionInboxCompaction mirrors the contract schema "Session.Inbox.Compaction".
type SessionInboxCompaction struct {
	Delivery  SessionInboxDelivery          `json:"delivery"`
	ID        SessionMessageID              `json:"id"`
	Payload   SessionInboxCompactionPayload `json:"payload"`
	SessionID SessionID                     `json:"sessionID"`
	Time      SessionInboxCompactionTime    `json:"time"`
	Type      string                        `json:"type" enum:"compaction"`
}

// Session.Inbox.CompactionPayload is unconstrained in the contract.
type SessionInboxCompactionPayload = any

// steer delivers before the agent's next model call, even mid-work. queue waits until the agent finishes its current work, then delivers one queued item at a time. Sending defaults to steer.
// SessionInboxDelivery lists the "Session.Inbox.Delivery" values.
type SessionInboxDelivery string

const (
	SessionInboxDeliverySteer SessionInboxDelivery = "steer"
	SessionInboxDeliveryQueue SessionInboxDelivery = "queue"
)

// Session.Inbox.Info mirrors the contract schema "Session.Inbox.Info".
type SessionInboxInfo struct {
	Value any `json:"-"`
}

type SessionInboxMoveTime struct {
	Created float64 `json:"created"`
}

// SessionInboxMove mirrors the contract schema "Session.Inbox.Move".
type SessionInboxMove struct {
	Delivery  SessionInboxDelivery    `json:"delivery"`
	ID        SessionMessageID        `json:"id"`
	Payload   SessionInboxMovePayload `json:"payload"`
	SessionID SessionID               `json:"sessionID"`
	Time      SessionInboxMoveTime    `json:"time"`
	Type      string                  `json:"type" enum:"move"`
}

// SessionInboxMovePayload mirrors the contract schema "Session.Inbox.MovePayload".
type SessionInboxMovePayload struct {
	Location  LocationPublicRef `json:"location"`
	ProjectID ProjectID         `json:"projectID"`
	Subpath   *RelativePath     `json:"subpath,omitempty"`
}

type SessionInboxSyntheticTime struct {
	Created float64 `json:"created"`
}

// SessionInboxSynthetic mirrors the contract schema "Session.Inbox.Synthetic".
type SessionInboxSynthetic struct {
	Delivery  SessionInboxDelivery         `json:"delivery"`
	ID        SessionMessageID             `json:"id"`
	Payload   SessionInboxSyntheticPayload `json:"payload"`
	SessionID SessionID                    `json:"sessionID"`
	Time      SessionInboxSyntheticTime    `json:"time"`
	Type      string                       `json:"type" enum:"synthetic"`
}

// SessionInboxSyntheticPayload mirrors the contract schema "Session.Inbox.SyntheticPayload".
type SessionInboxSyntheticPayload struct {
	Description *string              `json:"description,omitempty"`
	Metadata    map[string]JSONValue `json:"metadata,omitempty"`
	Text        string               `json:"text"`
}

type SessionInboxUserTime struct {
	Created float64 `json:"created"`
}

// SessionInboxUser mirrors the contract schema "Session.Inbox.User".
type SessionInboxUser struct {
	Delivery  SessionInboxDelivery    `json:"delivery"`
	ID        SessionMessageID        `json:"id"`
	Payload   SessionInboxUserPayload `json:"payload"`
	SessionID SessionID               `json:"sessionID"`
	Time      SessionInboxUserTime    `json:"time"`
	Type      string                  `json:"type" enum:"user"`
}

// SessionInboxUserPayload mirrors the contract schema "Session.Inbox.UserPayload".
type SessionInboxUserPayload struct {
	Agents   []PromptAgentAttachment `json:"agents,omitempty"`
	Files    []PromptFileAttachment  `json:"files,omitempty"`
	Metadata map[string]JSONValue    `json:"metadata,omitempty"`
	Skills   []PromptSkillAttachment `json:"skills,omitempty"`
	Text     string                  `json:"text"`
}

type SessionInfoTime struct {
	Archived *float64 `json:"archived,omitempty"`
	Busy     *float64 `json:"busy,omitempty"`
	Created  float64  `json:"created"`
	Idle     *float64 `json:"idle,omitempty"`
	Updated  float64  `json:"updated"`
	Viewed   *float64 `json:"viewed,omitempty"`
}

// SessionInfo mirrors the contract schema "Session.Info".
type SessionInfo struct {
	Agent       *AgentID           `json:"agent,omitempty"`
	Cost        MoneyUSD           `json:"cost"`
	ID          SessionID          `json:"id"`
	Location    LocationPublicRef  `json:"location"`
	Metadata    *SessionMetadata   `json:"metadata,omitempty"`
	Model       *ModelRef          `json:"model,omitempty"`
	Outcome     *string            `json:"outcome,omitempty"`
	ParentID    *SessionID         `json:"parentID,omitempty"`
	Permissions *PermissionRuleset `json:"permissions,omitempty"`
	ProjectID   ProjectID          `json:"projectID"`
	Revert      *SessionRevert     `json:"revert,omitempty"`
	Subpath     *RelativePath      `json:"subpath,omitempty"`
	Team        *string            `json:"team,omitempty"`
	Time        SessionInfoTime    `json:"time"`
	Title       *string            `json:"title,omitempty"`
	Tokens      TokenUsageInfo     `json:"tokens"`
}

type SessionMessageAgentSelectedTime struct {
	Created float64 `json:"created"`
}

// SessionMessageAgentSelected mirrors the contract schema "Session.Message.AgentSelected".
type SessionMessageAgentSelected struct {
	Agent    AgentID                         `json:"agent"`
	ID       SessionMessageID                `json:"id"`
	Metadata map[string]JSONValue            `json:"metadata,omitempty"`
	Previous *AgentID                        `json:"previous,omitempty"`
	Time     SessionMessageAgentSelectedTime `json:"time"`
	Type     string                          `json:"type" enum:"agent-switched"`
}

type SessionMessageAssistantSnapshot struct {
	End   *SnapshotID    `json:"end,omitempty"`
	Files []RelativePath `json:"files,omitempty"`
	Start *SnapshotID    `json:"start,omitempty"`
}

type SessionMessageAssistantTime struct {
	Completed  *float64 `json:"completed,omitempty"`
	Created    float64  `json:"created"`
	FirstToken *float64 `json:"firstToken,omitempty"`
	Streamed   *float64 `json:"streamed,omitempty"`
}

// SessionMessageAssistant mirrors the contract schema "Session.Message.Assistant".
// Session.Message.Assistant.Content mirrors the contract schema
// "Session.Message.Assistant.Content".
type SessionMessageAssistantContent struct {
	Value any `json:"-"`
}

type SessionMessageAssistant struct {
	Agent     AgentID                          `json:"agent"`
	Content   []SessionMessageAssistantContent `json:"content"`
	Cost      *MoneyUSD                        `json:"cost,omitempty"`
	Error     *SessionStructuredError          `json:"error,omitempty"`
	Finish    *string                          `json:"finish,omitempty"`
	ID        SessionMessageID                 `json:"id"`
	Metadata  map[string]JSONValue             `json:"metadata,omitempty"`
	Model     ModelRef                         `json:"model"`
	Native    *SessionMessageNative            `json:"native,omitempty"`
	RawFinish *string                          `json:"rawFinish,omitempty"`
	Retry     *SessionMessageAssistantRetry    `json:"retry,omitempty"`
	Snapshot  *SessionMessageAssistantSnapshot `json:"snapshot,omitempty"`
	Time      SessionMessageAssistantTime      `json:"time"`
	Tokens    *TokenUsageInfo                  `json:"tokens,omitempty"`
	Type      string                           `json:"type" enum:"assistant"`
}

type SessionMessageAssistantReasoningTime struct {
	Completed *float64 `json:"completed,omitempty"`
	Created   float64  `json:"created"`
}

// SessionMessageAssistantReasoning mirrors the contract schema "Session.Message.Assistant.Reasoning".
type SessionMessageAssistantReasoning struct {
	Native *SessionMessageNative                 `json:"native,omitempty"`
	Text   string                                `json:"text"`
	Time   *SessionMessageAssistantReasoningTime `json:"time,omitempty"`
	Type   string                                `json:"type" enum:"reasoning"`
}

// SessionMessageAssistantRetry mirrors the contract schema "Session.Message.Assistant.Retry".
type SessionMessageAssistantRetry struct {
	At      float64                `json:"at"`
	Attempt int64                  `json:"attempt"`
	Error   SessionStructuredError `json:"error"`
}

// SessionMessageAssistantText mirrors the contract schema "Session.Message.Assistant.Text".
type SessionMessageAssistantText struct {
	Native *SessionMessageNative `json:"native,omitempty"`
	Text   string                `json:"text"`
	Type   string                `json:"type" enum:"text"`
}

type SessionMessageAssistantToolTime struct {
	Completed *float64 `json:"completed,omitempty"`
	Created   float64  `json:"created"`
	Ran       *float64 `json:"ran,omitempty"`
}

// SessionMessageAssistantTool mirrors the contract schema "Session.Message.Assistant.Tool".
type SessionMessageAssistantTool struct {
	Executed *bool                           `json:"executed,omitempty"`
	ID       string                          `json:"id"`
	Name     string                          `json:"name"`
	Native   *SessionMessageNative           `json:"native,omitempty"`
	State    SessionMessageToolState         `json:"state"`
	Time     SessionMessageAssistantToolTime `json:"time"`
	Type     string                          `json:"type" enum:"tool"`
}

// Session.Message.Compaction mirrors the contract schema "Session.Message.Compaction".
type SessionMessageCompaction struct {
	Value any `json:"-"`
}

type SessionMessageCompactionCompletedTime struct {
	Created float64 `json:"created"`
}

// SessionMessageCompactionCompleted mirrors the contract schema "Session.Message.Compaction.Completed".
type SessionMessageCompactionCompleted struct {
	Cost     *MoneyUSD                             `json:"cost,omitempty"`
	ID       SessionMessageID                      `json:"id"`
	Metadata map[string]JSONValue                  `json:"metadata,omitempty"`
	Model    *ModelRef                             `json:"model,omitempty"`
	Native   *SessionMessageNative                 `json:"native,omitempty"`
	Reason   string                                `json:"reason"`
	Status   string                                `json:"status" enum:"completed"`
	Summary  string                                `json:"summary"`
	Time     SessionMessageCompactionCompletedTime `json:"time"`
	Tokens   *TokenUsageInfo                       `json:"tokens,omitempty"`
	Type     string                                `json:"type" enum:"compaction"`
}

type SessionMessageCompactionFailedTime struct {
	Created float64 `json:"created"`
}

// SessionMessageCompactionFailed mirrors the contract schema "Session.Message.Compaction.Failed".
type SessionMessageCompactionFailed struct {
	Cost     *MoneyUSD                          `json:"cost,omitempty"`
	Error    SessionStructuredError             `json:"error"`
	ID       SessionMessageID                   `json:"id"`
	Metadata map[string]JSONValue               `json:"metadata,omitempty"`
	Reason   string                             `json:"reason"`
	Status   string                             `json:"status" enum:"failed"`
	Time     SessionMessageCompactionFailedTime `json:"time"`
	Tokens   *TokenUsageInfo                    `json:"tokens,omitempty"`
	Type     string                             `json:"type" enum:"compaction"`
}

type SessionMessageCompactionRunningTime struct {
	Created float64 `json:"created"`
}

// SessionMessageCompactionRunning mirrors the contract schema "Session.Message.Compaction.Running".
type SessionMessageCompactionRunning struct {
	ID       SessionMessageID                    `json:"id"`
	Metadata map[string]JSONValue                `json:"metadata,omitempty"`
	Reason   string                              `json:"reason"`
	Status   string                              `json:"status" enum:"running"`
	Summary  string                              `json:"summary"`
	Time     SessionMessageCompactionRunningTime `json:"time"`
	Type     string                              `json:"type" enum:"compaction"`
}

// Session.Message.ID mirrors the contract schema "Session.Message.ID".
type SessionMessageID string

type SessionMessageIdleTime struct {
	Created float64 `json:"created"`
}

// SessionMessageIdle mirrors the contract schema "Session.Message.Idle".
type SessionMessageIdle struct {
	Error    *SessionStructuredError `json:"error,omitempty"`
	ID       SessionMessageID        `json:"id"`
	Metadata map[string]JSONValue    `json:"metadata,omitempty"`
	Outcome  string                  `json:"outcome"`
	Time     SessionMessageIdleTime  `json:"time"`
	Type     string                  `json:"type" enum:"idle"`
}

// Session.Message.Info mirrors the contract schema "Session.Message.Info".
type SessionMessageInfo struct {
	Value any `json:"-"`
}

type SessionMessageLocationSwitchedPrevious struct {
	Location  LocationPublicRef `json:"location"`
	ProjectID *ProjectID        `json:"projectID,omitempty"`
	Subpath   *RelativePath     `json:"subpath,omitempty"`
}

type SessionMessageLocationSwitchedTime struct {
	Created float64 `json:"created"`
}

// SessionMessageLocationSwitched mirrors the contract schema "Session.Message.LocationSwitched".
type SessionMessageLocationSwitched struct {
	ID        SessionMessageID                        `json:"id"`
	Location  LocationPublicRef                       `json:"location"`
	Metadata  map[string]JSONValue                    `json:"metadata,omitempty"`
	Previous  *SessionMessageLocationSwitchedPrevious `json:"previous,omitempty"`
	ProjectID *ProjectID                              `json:"projectID,omitempty"`
	Subpath   *RelativePath                           `json:"subpath,omitempty"`
	Time      SessionMessageLocationSwitchedTime      `json:"time"`
	Type      string                                  `json:"type" enum:"location-switched"`
}

type SessionMessageModelSelectedTime struct {
	Created float64 `json:"created"`
}

// SessionMessageModelSelected mirrors the contract schema "Session.Message.ModelSelected".
type SessionMessageModelSelected struct {
	ID       SessionMessageID                `json:"id"`
	Metadata map[string]JSONValue            `json:"metadata,omitempty"`
	Model    ModelRef                        `json:"model"`
	Previous *ModelRef                       `json:"previous,omitempty"`
	Time     SessionMessageModelSelectedTime `json:"time"`
	Type     string                          `json:"type" enum:"model-switched"`
}

// Session.Message.Native mirrors the contract schema "Session.Message.Native".
type SessionMessageNative map[string]JSONValue

type SessionMessageShellOutput struct {
	Cursor    int64  `json:"cursor"`
	Output    string `json:"output"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
}

type SessionMessageShellTime struct {
	Completed *float64 `json:"completed,omitempty"`
	Created   float64  `json:"created"`
}

// SessionMessageShell mirrors the contract schema "Session.Message.Shell".
type SessionMessageShell struct {
	Command  string                     `json:"command"`
	Exit     any                        `json:"exit,omitempty"`
	ID       SessionMessageID           `json:"id"`
	Metadata map[string]JSONValue       `json:"metadata,omitempty"`
	Output   *SessionMessageShellOutput `json:"output,omitempty"`
	ShellID  ShellID                    `json:"shellID"`
	Status   string                     `json:"status"`
	Time     SessionMessageShellTime    `json:"time"`
	Type     string                     `json:"type" enum:"shell"`
}

type SessionMessageSkillTime struct {
	Created float64 `json:"created"`
}

// SessionMessageSkill mirrors the contract schema "Session.Message.Skill".
type SessionMessageSkill struct {
	ID       SessionMessageID        `json:"id"`
	Metadata map[string]JSONValue    `json:"metadata,omitempty"`
	Name     SkillName               `json:"name"`
	Skill    SkillID                 `json:"skill"`
	Text     string                  `json:"text"`
	Time     SessionMessageSkillTime `json:"time"`
	Type     string                  `json:"type" enum:"skill"`
}

type SessionMessageSyntheticTime struct {
	Created float64 `json:"created"`
}

// SessionMessageSynthetic mirrors the contract schema "Session.Message.Synthetic".
type SessionMessageSynthetic struct {
	Description *string                     `json:"description,omitempty"`
	ID          SessionMessageID            `json:"id"`
	Metadata    map[string]JSONValue        `json:"metadata,omitempty"`
	Text        string                      `json:"text"`
	Time        SessionMessageSyntheticTime `json:"time"`
	Type        string                      `json:"type" enum:"synthetic"`
}

type SessionMessageSystemTime struct {
	Created float64 `json:"created"`
}

// SessionMessageSystem mirrors the contract schema "Session.Message.System".
type SessionMessageSystem struct {
	Description *string                  `json:"description,omitempty"`
	ID          SessionMessageID         `json:"id"`
	Metadata    map[string]JSONValue     `json:"metadata,omitempty"`
	Text        string                   `json:"text"`
	Time        SessionMessageSystemTime `json:"time"`
	Type        string                   `json:"type" enum:"system"`
}

// SessionMessageToolState is a tool call's state, one of the branches below.
//
// It is a wrapper for the same reason ConfigEntry is: the generator can only
// publish a union it is handed by name, and the field used to be declared
// `any`, which the client could only see as `unknown`.
type SessionMessageToolState struct {
	Value any `json:"-"`
}

// SessionMessageToolStateCompleted mirrors the contract schema "Session.Message.ToolState.Completed".
type SessionMessageToolStateCompleted struct {
	Content  []ToolContent        `json:"content"`
	Input    map[string]JSONValue `json:"input"`
	Metadata map[string]JSONValue `json:"metadata,omitempty"`
	Status   string               `json:"status" enum:"completed"`
}

// SessionMessageToolStateError mirrors the contract schema "Session.Message.ToolState.Error".
type SessionMessageToolStateError struct {
	Content  []ToolContent          `json:"content,omitempty"`
	Error    SessionStructuredError `json:"error"`
	Input    map[string]JSONValue   `json:"input"`
	Metadata map[string]JSONValue   `json:"metadata,omitempty"`
	Status   string                 `json:"status" enum:"error"`
}

// SessionMessageToolStateRunning mirrors the contract schema "Session.Message.ToolState.Running".
type SessionMessageToolStateRunning struct {
	Data     any                  `json:"data,omitempty"`
	Input    map[string]JSONValue `json:"input"`
	Metadata map[string]JSONValue `json:"metadata"`
	Status   string               `json:"status" enum:"running"`
}

// SessionMessageToolStateStreaming mirrors the contract schema "Session.Message.ToolState.Streaming".
type SessionMessageToolStateStreaming struct {
	Input  string `json:"input"`
	Status string `json:"status" enum:"streaming"`
}

type SessionMessageUserTime struct {
	Created float64 `json:"created"`
}

// SessionMessageUser mirrors the contract schema "Session.Message.User".
type SessionMessageUser struct {
	Agents   []PromptAgentAttachment `json:"agents,omitempty"`
	Files    []PromptFileAttachment  `json:"files,omitempty"`
	ID       SessionMessageID        `json:"id"`
	Metadata map[string]JSONValue    `json:"metadata,omitempty"`
	Skills   []PromptSkillAttachment `json:"skills,omitempty"`
	Text     string                  `json:"text"`
	Time     SessionMessageUserTime  `json:"time"`
	Type     string                  `json:"type" enum:"user"`
}

// Session.Metadata mirrors the contract schema "Session.Metadata".
type SessionMetadata map[string]JSONValue

// SessionRevert mirrors the contract schema "Session.Revert".
type SessionRevert struct {
	Files     []FileDiffInfo   `json:"files,omitempty"`
	MessageID SessionMessageID `json:"messageID"`
	PartID    *string          `json:"partID,omitempty"`
	Snapshot  *SnapshotID      `json:"snapshot,omitempty"`
}

type SessionStructuredErrorResponse struct {
	Body string `json:"body"`
}

// SessionStructuredError mirrors the contract schema "Session.StructuredError".
type SessionStructuredError struct {
	Message      string                          `json:"message"`
	Response     *SessionStructuredErrorResponse `json:"response,omitempty"`
	RetryAfterMs *int64                          `json:"retryAfterMs,omitempty"`
	Status       *int64                          `json:"status,omitempty"`
	Type         string                          `json:"type"`
}

type SessionGenerateResponseData struct {
	Cost   MoneyUSD       `json:"cost"`
	Text   string         `json:"text"`
	Tokens TokenUsageInfo `json:"tokens"`
}

type SessionGenerateResponse struct {
	Data SessionGenerateResponseData `json:"data"`
}

type SessionInterruptResponse struct {
	// Whether an active execution owned by this OpenCode process was interrupted.
	Interrupted bool `json:"interrupted"`
}

type SessionMessagesResponseCursor struct {
	Next     *string `json:"next,omitempty"`
	Previous *string `json:"previous,omitempty"`
}

type SessionMessagesResponse struct {
	Cursor SessionMessagesResponseCursor `json:"cursor"`
	Data   []SessionMessageInfo          `json:"data"`
}

type SessionNotFoundErrorEncoded struct {
	Tag       string `json:"_tag" enum:"SessionNotFoundError"`
	Message   string `json:"message"`
	SessionID string `json:"sessionID"`
}

// Opaque pagination cursor returned as cursor.previous or cursor.next in the previous response.
// SessionsCursor mirrors the contract schema "SessionsCursor".
type SessionsCursor string

type SessionsResponseCursor struct {
	Next     *SessionsCursor `json:"next,omitempty"`
	Previous *SessionsCursor `json:"previous,omitempty"`
}

type SessionsResponse struct {
	Cursor SessionsResponseCursor `json:"cursor"`
	Data   []SessionInfo          `json:"data"`
}

// Shell.ID mirrors the contract schema "Shell.ID".
type ShellID string

type ShellInfoTime struct {
	Completed *float64 `json:"completed,omitempty"`
	// Start time in milliseconds since the Unix epoch
	Started float64 `json:"started"`
}

// ShellInfo mirrors the contract schema "Shell.Info".
type ShellInfo struct {
	Command  string               `json:"command"`
	Cwd      string               `json:"cwd"`
	Exit     *float64             `json:"exit,omitempty"`
	File     string               `json:"file"`
	ID       ShellID              `json:"id"`
	Metadata map[string]JSONValue `json:"metadata"`
	Pid      *int64               `json:"pid,omitempty"`
	Shell    string               `json:"shell"`
	Signal   *string              `json:"signal,omitempty"`
	Status   string               `json:"status"`
	Time     ShellInfoTime        `json:"time"`
}

type ShellNotFoundErrorEncoded struct {
	Tag     string `json:"_tag" enum:"ShellNotFoundError"`
	ID      string `json:"id"`
	Message string `json:"message"`
}

// Skill.ID mirrors the contract schema "Skill.ID".
type SkillID string

// SkillInfo mirrors the contract schema "Skill.Info".
type SkillInfo struct {
	Autoinvoke *bool `json:"autoinvoke,omitempty"`
	// The SKILL.md body. Empty for a skill whose body loads on demand, such as an MCP skill.
	Content     string  `json:"content"`
	Description *string `json:"description,omitempty"`
	// Enabled reports whether turns may pull the skill in. A disabled skill stays
	// listed with the place it was read from, so it can be switched back on.
	Enabled bool         `json:"enabled"`
	ID      SkillID      `json:"id"`
	Name    SkillName    `json:"name"`
	Path    AbsolutePath `json:"path"`
	// Scope is where the skill came from: "bundled" for the ones compiled in,
	// "global" for the user's home, "project" for the working directory.
	Scope string `json:"scope" enum:"bundled,global,project"`
}

// Skill.Name mirrors the contract schema "Skill.Name".
type SkillName string

// Snapshot.ID mirrors the contract schema "Snapshot.ID".
type SnapshotID string

type TokenUsageInfoCache struct {
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
}

// TokenUsageInfo mirrors the contract schema "TokenUsage.Info".
type TokenUsageInfo struct {
	Cache     TokenUsageInfoCache `json:"cache"`
	Input     float64             `json:"input"`
	Output    float64             `json:"output"`
	Reasoning float64             `json:"reasoning"`
}

// Tool.Content mirrors the contract schema "Tool.Content".
type ToolContent struct {
	Value any `json:"-"`
}

// ToolFileContent mirrors the contract schema "Tool.FileContent".
type ToolFileContent struct {
	Mime string  `json:"mime"`
	Name *string `json:"name,omitempty"`
	Type string  `json:"type" enum:"file"`
	URI  string  `json:"uri"`
}

// ToolFreeformFormat lists the "Tool.FreeformFormat" values.
type ToolFreeformFormat string

const (
	ToolFreeformFormatText  ToolFreeformFormat = "text"
	ToolFreeformFormatRegex ToolFreeformFormat = "regex"
	ToolFreeformFormatLark  ToolFreeformFormat = "lark"
)

// ToolTextContent mirrors the contract schema "Tool.TextContent".
type ToolTextContent struct {
	Text string `json:"text"`
	Type string `json:"type" enum:"text"`
}

// VcsBranch mirrors the contract schema "Vcs.Branch".
type VcsBranch struct {
	Current *string `json:"current,omitempty"`
	Default *string `json:"default,omitempty"`
}

// Vcs.BranchList mirrors the contract schema "Vcs.BranchList".
type VcsBranchList []string

// VcsFileStatus mirrors the contract schema "Vcs.FileStatus".
type VcsFileStatus struct {
	Additions int64  `json:"additions"`
	Deletions int64  `json:"deletions"`
	File      string `json:"file"`
	Status    string `json:"status"`
}

// VcsInfo mirrors the contract schema "Vcs.Info".
type VcsInfo struct {
	Branch   VcsBranch `json:"branch"`
	Provider *string   `json:"provider,omitempty"`
}

// VcsMode lists the "Vcs.Mode" values.
type VcsMode string

const (
	VcsModeWorking   VcsMode = "working"
	VcsModeBranch    VcsMode = "branch"
	VcsModeCommitted VcsMode = "committed"
)

// VcsUntracked lists the "Vcs.Untracked" values.
type VcsUntracked string

const (
	VcsUntrackedFiles   VcsUntracked = "files"
	VcsUntrackedFolders VcsUntracked = "folders"
)

// WebSearch.ID mirrors the contract schema "WebSearch.ID".
type WebSearchID string

// WebSearchProvider mirrors the contract schema "WebSearch.Provider".
type WebSearchProvider struct {
	ID   WebSearchID `json:"id"`
	Name string      `json:"name"`
}

// Workspace.ID mirrors the contract schema "Workspace.ID".
type WorkspaceID string

// WorktreeCreateInput mirrors the contract schema "Worktree.CreateInput".
type WorktreeCreateInput struct {
	Branch    *string       `json:"branch,omitempty"`
	Directory *AbsolutePath `json:"directory,omitempty"`
	From      *AbsolutePath `json:"from,omitempty"`
	Name      *string       `json:"name,omitempty"`
	ProjectID ProjectID     `json:"projectID"`
}

// WorktreeDirectory mirrors the contract schema "Worktree.Directory".
type WorktreeDirectory struct {
	Directory AbsolutePath `json:"directory"`
	Strategy  *string      `json:"strategy,omitempty"`
}

// WorktreeInfo mirrors the contract schema "Worktree.Info".
type WorktreeInfo struct {
	Directory AbsolutePath `json:"directory"`
}

// Worktree.List mirrors the contract schema "Worktree.List".
type WorktreeList []WorktreeDirectory

// WorktreeRemoveInput mirrors the contract schema "Worktree.RemoveInput".
type WorktreeRemoveInput struct {
	Directory AbsolutePath `json:"directory"`
	Force     bool         `json:"force"`
	ProjectID ProjectID    `json:"projectID"`
}

type SessionInboxCancelledData struct {
	InboxID   SessionMessageID `json:"inboxID"`
	SessionID SessionID        `json:"sessionID"`
}

type SessionInboxCancelledDurable struct {
	AggregateID string                          `json:"aggregateID"`
	Seq         EventSeq                        `json:"seq"`
	Version     EventVersionEncodedC77c5abcb68d `json:"version"`
}

// SessionInboxCancelled mirrors the contract schema "session.inbox.cancelled".
type SessionInboxCancelled struct {
	Created  float64                      `json:"created"`
	Data     SessionInboxCancelledData    `json:"data"`
	Durable  SessionInboxCancelledDurable `json:"durable"`
	ID       EventID                      `json:"id"`
	Location *LocationRef                 `json:"location,omitempty"`
	Metadata map[string]JSONValue         `json:"metadata,omitempty"`
	Type     string                       `json:"type" enum:"session.inbox.cancelled"`
}

type SessionInboxDeliveredData struct {
	InboxID   SessionMessageID `json:"inboxID"`
	SessionID SessionID        `json:"sessionID"`
}

type SessionInboxDeliveredDurable struct {
	AggregateID string                          `json:"aggregateID"`
	Seq         EventSeq                        `json:"seq"`
	Version     EventVersionEncodedC77c5abcb68d `json:"version"`
}

// SessionInboxDelivered mirrors the contract schema "session.inbox.delivered".
type SessionInboxDelivered struct {
	Created  float64                      `json:"created"`
	Data     SessionInboxDeliveredData    `json:"data"`
	Durable  SessionInboxDeliveredDurable `json:"durable"`
	ID       EventID                      `json:"id"`
	Location *LocationRef                 `json:"location,omitempty"`
	Metadata map[string]JSONValue         `json:"metadata,omitempty"`
	Type     string                       `json:"type" enum:"session.inbox.delivered"`
}

// AgentListResponseBody mirrors the contract schema "agent.list".
type AgentListResponseBody struct {
	Data     []AgentInfo       `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// CommandListResponseBody mirrors the contract schema "command.list".
type CommandListResponseBody struct {
	Data     []CommandInfo     `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// ExperimentalJobListResponseBody mirrors the contract schema "experimental.job.list".
type ExperimentalJobListResponseBody struct {
	Data []JobInfo `json:"data"`
}

// ExperimentalFsWriteResponseBody mirrors the contract schema "experimental.fs.write".
type ExperimentalFsWriteResponseBody struct {
	Data     FileSystemWrite   `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// FsFindResponseBody mirrors the contract schema "fs.find".
type FsFindResponseBody struct {
	Data     []FileSystemEntry `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// FsListResponseBody mirrors the contract schema "fs.list".
type FsListResponseBody struct {
	Data     []FileSystemEntry `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// ExperimentalFlagGetResponseBody mirrors the contract schema "experimental.flag.get".
type ExperimentalFlagGetResponseBody struct {
	Data     map[string]bool   `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// FormListResponseBody mirrors the contract schema "form.list".
type FormListResponseBody struct {
	Data     []FormInfo        `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// McpListResponseBody mirrors the contract schema "mcp.list".
type McpListResponseBody struct {
	Data     []McpServer       `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// McpResourceCatalogResponseBody mirrors the contract schema "mcp.resource.catalog".
type McpResourceCatalogResponseBody struct {
	Data     McpResourceCatalog `json:"data"`
	Location LocationPublicRef  `json:"location"`
}

// McpServerDetailResponseBody mirrors the contract schema "mcp.server.get".
// The same shape answers mcp.server.set, so a save returns what a read would.
type McpServerDetailResponseBody struct {
	Data     McpServerDetail   `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// ModelListResponseBody mirrors the contract schema "model.list".
type ModelListResponseBody struct {
	Data     []ModelInfo       `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// ModelParams mirrors the contract schema "Model.Params": what the settings
// screen edits when a logical model is opened. An omitted field keeps whatever
// the file already had; a zero or empty value clears it.
type ModelParams struct {
	AllowReasoningOff *bool    `json:"allow_reasoning_off,omitempty"`
	FallbackModels    []string `json:"fallback_models,omitempty"`
	MaxContextTokens  *int64   `json:"max_context_tokens,omitempty"`
	MaxTokens         *int64   `json:"max_tokens,omitempty"`
	Model             string   `json:"model"`
	Multimodal        *bool    `json:"multimodal,omitempty"`
	ReasoningDefault  *string  `json:"reasoning_default,omitempty"`
	ReasoningLevels   []string `json:"reasoning_levels,omitempty"`
	Stream            *bool    `json:"stream,omitempty"`
	Temperature       *float64 `json:"temperature,omitempty"`
	Toolset           *string  `json:"toolset,omitempty"`
}

// ModelConfig mirrors the contract schema "Model.Config": one logical model's
// stored settings beside the context window its provider or the built-in catalog
// reports, which the editor offers as the value to pin.
type ModelConfig struct {
	Params ModelParams `json:"params"`
	// ReportedContextWindow is the window nobody edited: what the provider's
	// listing or the catalog says. 0 means neither reports one.
	ReportedContextWindow int64 `json:"reported_context_window"`
}

type ModelConfigListResponseBody struct {
	Data []ModelConfig `json:"data"`
}

// PermissionRequestListResponseBody mirrors the contract schema "permission.request.list".
type PermissionRequestListResponseBody struct {
	Data     []PermissionRequest `json:"data"`
	Location LocationPublicRef   `json:"location"`
}

// PermissionSavedListResponseBody mirrors the contract schema "permission.saved.list".
type PermissionSavedListResponseBody struct {
	Data []PermissionSavedInfo `json:"data"`
}

// SessionPermissionListResponseBody mirrors the contract schema "session.permission.list".
type SessionPermissionListResponseBody struct {
	Data []PermissionRequest `json:"data"`
}

// ProviderCreateResponseBody mirrors the contract schema "provider.create".
type ProviderCreateResponseBody struct {
	Data ProviderInfo `json:"data"`
}

// ProviderListResponseBody mirrors the contract schema "provider.list".
type ProviderListResponseBody struct {
	Data     []ProviderInfo    `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// ProviderUpdateResponseBody mirrors the contract schema "provider.update".
type ProviderUpdateResponseBody struct {
	Data ProviderInfo `json:"data"`
}

// SessionActiveResponseBody mirrors the contract schema "session.active".
type SessionActiveResponseBody struct {
	Data map[string]JSONValue `json:"data"`
}

// SessionCompactResponseBody mirrors the contract schema "session.compact".
type SessionCompactResponseBody struct {
	Data SessionInboxCompaction `json:"data"`
}

// SessionCreateResponseBody mirrors the contract schema "session.create".
type SessionCreateResponseBody struct {
	Data SessionInfo `json:"data"`
}

// SessionDiffResponseBody mirrors the contract schema "session.diff".
type SessionDiffResponseBody struct {
	Data []FileDiffInfo `json:"data"`
}

// SessionFormListResponseBody mirrors the contract schema "session.form.list".
type SessionFormListResponseBody struct {
	Data []FormInfo `json:"data"`
}

// SessionGetResponseBody mirrors the contract schema "session.get".
type SessionGetResponseBody struct {
	Data SessionInfo `json:"data"`
}

// SessionInboxListResponseBody mirrors the contract schema "session.inbox.list".
type SessionInboxListResponseBody struct {
	Data []SessionInboxInfo `json:"data"`
}

// SessionMessageGetResponseBody mirrors the contract schema "session.message.get".
type SessionMessageGetResponseBody struct {
	Data SessionMessageInfo `json:"data"`
}

// SessionPromptResponseBody mirrors the contract schema "session.prompt".
type SessionPromptResponseBody struct {
	Data SessionInboxUser `json:"data"`
}

// SessionRevertStageResponseBody mirrors the contract schema "session.revert.stage".
type SessionRevertStageResponseBody struct {
	Data SessionRevert `json:"data"`
}

// ShellGetResponseBody mirrors the contract schema "shell.get".
type ShellGetResponseBody struct {
	Data     ShellInfo         `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// ShellListResponseBody mirrors the contract schema "shell.list".
type ShellListResponseBody struct {
	Data     []ShellInfo       `json:"data"`
	Location LocationPublicRef `json:"location"`
}

type ShellOutputResponseBodyData struct {
	Cursor    int64  `json:"cursor"`
	Output    string `json:"output"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
}

// ShellOutputResponseBody mirrors the contract schema "shell.output".
type ShellOutputResponseBody struct {
	Data     ShellOutputResponseBodyData `json:"data"`
	Location LocationPublicRef           `json:"location"`
}

// SkillListResponseBody mirrors the contract schema "skill.list".
type SkillListResponseBody struct {
	Data     []SkillInfo       `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// SkillGetResponseBody mirrors the contract schema "skill.get".
type SkillGetResponseBody struct {
	Data SkillInfo `json:"data"`
}

// VcsBranchListResponseBody mirrors the contract schema "vcs.branch.list".
type VcsBranchListResponseBody struct {
	Data     VcsBranchList     `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// VcsDiffResponseBody mirrors the contract schema "vcs.diff".
type VcsDiffResponseBody struct {
	Data     []FileDiffInfo    `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// VcsGetResponseBody mirrors the contract schema "vcs.get".
type VcsGetResponseBody struct {
	Data     VcsInfo           `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// VcsStatusResponseBody mirrors the contract schema "vcs.status".
type VcsStatusResponseBody struct {
	Data     []VcsFileStatus   `json:"data"`
	Location LocationPublicRef `json:"location"`
}

// WebsearchProvidersResponseBody mirrors the contract schema "websearch.providers".
type WebsearchProvidersResponseBody struct {
	Data     []WebSearchProvider `json:"data"`
	Location LocationPublicRef   `json:"location"`
}
