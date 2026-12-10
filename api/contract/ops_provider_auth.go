package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// ProviderACPModes maps session modes onto ACP agent mode ids.
type ProviderACPModes struct {
	Agent string `json:"agent,omitempty"`
	Plan  string `json:"plan,omitempty"`
	Ask   string `json:"ask,omitempty"`
}

// ProviderACPConfig configures the stdio agent program for an "acp" provider.
type ProviderACPConfig struct {
	Command        string            `json:"command"`
	Args           []string          `json:"args,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	CWD            string            `json:"cwd,omitempty"`
	AuthMethod     string            `json:"authMethod,omitempty"`
	Permissions    string            `json:"permissions,omitempty" enum:",ask,allow,deny"`
	Modes          *ProviderACPModes `json:"modes,omitempty"`
	IdleTimeoutMS  int               `json:"idleTimeoutMS,omitempty"`
	Process        string            `json:"process,omitempty" enum:",shared,per_session"`
	ClientFSRead   *bool             `json:"clientFSRead,omitempty"`
	ClientFSWrite  *bool             `json:"clientFSWrite,omitempty"`
	ClientTerminal *bool             `json:"clientTerminal,omitempty"`
}

// ProviderACPModeOption describes one session mode advertised by an ACP agent.
type ProviderACPModeOption struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// ProviderACPConfigOptionChoice describes one choice of a dynamic ACP select option.
type ProviderACPConfigOptionChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// ProviderACPConfigOption describes one extra dynamic ACP session configOption
// (excluding model/mode/thought_level which have dedicated pickers).
type ProviderACPConfigOption struct {
	ID           string                          `json:"id"`
	Name         string                          `json:"name,omitempty"`
	Description  string                          `json:"description,omitempty"`
	Category     string                          `json:"category,omitempty"`
	Type         string                          `json:"type" enum:"select,boolean"`
	CurrentValue string                          `json:"currentValue,omitempty"`
	CurrentBool  *bool                           `json:"currentBool,omitempty"`
	Options      []ProviderACPConfigOptionChoice `json:"options,omitempty"`
}

// ProviderACPInspectRequest inspects an ACP provider draft or stored row to
// discover available session modes, auth methods, and current defaults.
type ProviderACPInspectRequest struct {
	Body struct {
		ProviderID *ProviderID        `json:"providerID,omitempty"`
		Name       string             `json:"name,omitempty"`
		Type       string             `json:"type" required:"true"`
		Proxy      *string            `json:"proxy,omitempty"`
		TimeoutMS  *int               `json:"timeoutMS,omitempty"`
		ACP        *ProviderACPConfig `json:"acp,omitempty"`
	}
}

// ProviderACPInspectResponse returns what an ACP agent advertises in initialize + session/new.
type ProviderACPInspectResponse struct {
	Body struct {
		Modes         []ProviderACPModeOption   `json:"modes"`
		ConfigOptions []ProviderACPConfigOption `json:"configOptions,omitempty"`
		AuthMethods   []string                  `json:"authMethods,omitempty"`
		CurrentModel  string                    `json:"currentModel,omitempty"`
		CurrentMode   string                    `json:"currentMode,omitempty"`
	}
}

// ProviderACPCapabilities summarizes what standard ACP capabilities an agent
// advertised during initialize.
type ProviderACPCapabilities struct {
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

// ProviderACPRuntimeStatus describes the runtime state of one configured ACP
// provider (whether its child process is running, its discovered modes,
// dynamic config options, commands, capabilities, and forwarded HTTP MCP servers).
type ProviderACPRuntimeStatus struct {
	ProviderID       ProviderID                `json:"providerID"`
	Name             string                    `json:"name"`
	DisplayName      string                    `json:"displayName,omitempty"`
	Running          bool                      `json:"running"`
	PID              int                       `json:"pid,omitempty"`
	ActiveSessions   int                       `json:"activeSessions"`
	AgentName        string                    `json:"agentName,omitempty"`
	AgentVersion     string                    `json:"agentVersion,omitempty"`
	ProtocolVersion  int                       `json:"protocolVersion,omitempty"`
	SupportsSteering bool                      `json:"supportsSteering,omitempty"`
	Tier             string                    `json:"tier,omitempty"`
	Modes            []ProviderACPModeOption   `json:"modes"`
	CurrentMode      string                    `json:"currentMode,omitempty"`
	ConfigOptions    []ProviderACPConfigOption `json:"configOptions"`
	Commands         []string                  `json:"commands"`
	MCPServers       []string                  `json:"mcpServers"`
	Capabilities     ProviderACPCapabilities   `json:"capabilities"`
}

// ProviderACPStatusRequest queries runtime status for all configured ACP providers.
type ProviderACPStatusRequest struct {
	Directory string `query:"directory"`
}

// ProviderACPStatusResponse returns the runtime status list of configured ACP providers.
type ProviderACPStatusResponse struct {
	Body struct {
		Data []ProviderACPRuntimeStatus `json:"data"`
	}
}

// ProviderACPRestartRequest stops and evicts running ACP child processes for one provider.
type ProviderACPRestartRequest struct {
	ProviderID ProviderID `path:"providerID" required:"true"`
}

// ProviderACPRestartResponse reports how many ACP child processes were stopped.
type ProviderACPRestartResponse struct {
	Body struct {
		Restarted int `json:"restarted"`
	}
}

// ProviderACPDetectedAgent describes a local ACP CLI agent detected on PATH.
type ProviderACPDetectedAgent struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Command       string   `json:"command"`
	ResolvedPath  string   `json:"resolvedPath"`
	Args          []string `json:"args"`
	AuthMethod    string   `json:"authMethod,omitempty"`
	PlanMode      string   `json:"planMode,omitempty"`
	Description   string   `json:"description,omitempty"`
	SupportsSteer bool     `json:"supportsSteer,omitempty"`
}

// ProviderACPDetectRequest scans local PATH for installed ACP agent CLIs.
type ProviderACPDetectRequest struct{}

// ProviderACPDetectResponse returns all detected local ACP CLI presets.
type ProviderACPDetectResponse struct {
	Body struct {
		Agents []ProviderACPDetectedAgent `json:"agents"`
	}
}

// ProviderACPSessionItem describes one external session returned by an ACP
// agent's session/list RPC, enriched with any existing PineCode session link.
type ProviderACPSessionItem struct {
	ACPSessionID      string   `json:"acpSessionID"`
	CWD               string   `json:"cwd"`
	AdditionalDirs    []string `json:"additionalDirs,omitempty"`
	Title             string   `json:"title,omitempty"`
	UpdatedAt         string   `json:"updatedAt,omitempty"`
	PinecodeSessionID string   `json:"pinecodeSessionID,omitempty"`
}

// ProviderACPSessionsListRequest lists external sessions managed by one ACP provider.
type ProviderACPSessionsListRequest struct {
	ProviderID ProviderID `path:"providerID" required:"true"`
	Directory  string     `query:"directory"`
	Cursor     string     `query:"cursor"`
}

// ProviderACPSessionsListResponse returns one page of external ACP sessions.
type ProviderACPSessionsListResponse struct {
	Body struct {
		Sessions       []ProviderACPSessionItem `json:"sessions"`
		NextCursor     string                   `json:"nextCursor,omitempty"`
		SupportsDelete bool                     `json:"supportsDelete"`
	}
}

// ProviderACPSessionsAttachRequest attaches/takes over an external ACP session
// into a PineCode session (reusing an existing linked PineCode session if present).
type ProviderACPSessionsAttachRequest struct {
	ProviderID ProviderID `path:"providerID" required:"true"`
	Body       struct {
		ACPSessionID string `json:"acpSessionID" required:"true"`
		Directory    string `json:"directory,omitempty"`
		Title        string `json:"title,omitempty"`
		ModelID      string `json:"modelID,omitempty"`
	}
}

// ProviderACPSessionsAttachResponse returns the attached PineCode session.
type ProviderACPSessionsAttachResponse struct {
	Body struct {
		Data    SessionInfo `json:"data"`
		Created bool        `json:"created"`
	}
}

// ProviderACPSessionsDeleteRequest deletes an external session on the ACP agent.
type ProviderACPSessionsDeleteRequest struct {
	ProviderID   ProviderID `path:"providerID" required:"true"`
	ACPSessionID string     `path:"acpSessionID" required:"true"`
}

// ProviderACPSessionsDeleteResponse confirms external ACP session deletion.
type ProviderACPSessionsDeleteResponse struct {
	Body struct {
		Deleted bool `json:"deleted"`
	}
}

// ProviderLocalServer describes one running local OpenAI-compatible server
// (Ollama or LM Studio) discovered on loopback.
type ProviderLocalServer struct {
	Name           string   `json:"name"`
	BaseURL        string   `json:"baseURL"`
	Models         []string `json:"models"`
	SuggestedModel string   `json:"suggestedModel,omitempty"`
}

// ProviderLocalDetectRequest probes loopback for running Ollama / LM Studio servers.
type ProviderLocalDetectRequest struct{}

// ProviderLocalDetectResponse lists discovered local inference servers.
type ProviderLocalDetectResponse struct {
	Body struct {
		Servers []ProviderLocalServer `json:"servers"`
	}
}

// ModelDoctorCheck is one capability check result from model.doctor.run.
type ModelDoctorCheck struct {
	Name         string `json:"name"`
	OK           bool   `json:"ok"`
	Skipped      bool   `json:"skipped,omitempty"`
	Detail       string `json:"detail,omitempty"`
	LatencyMS    int64  `json:"latencyMS"`
	FirstTokenMS int64  `json:"firstTokenMS,omitempty"`
}

// ModelDoctorUsage summarizes the tokens spent running the probe.
type ModelDoctorUsage struct {
	InputTokens  int `json:"inputTokens"`
	OutputTokens int `json:"outputTokens"`
}

// ModelDoctorReport is the full capability report for one logical model.
type ModelDoctorReport struct {
	Model    string             `json:"model"`
	ProbedAt string             `json:"probedAt"`
	AllOK    bool               `json:"allOK"`
	Checks   []ModelDoctorCheck `json:"checks"`
	Usage    ModelDoctorUsage   `json:"usage"`
}

// ModelDoctorListRequest reads all cached model doctor reports.
type ModelDoctorListRequest struct{}

// ModelDoctorListResponse returns cached capability reports keyed in a list.
type ModelDoctorListResponse struct {
	Body struct {
		Data []ModelDoctorReport `json:"data"`
	}
}

// ModelDoctorRunRequest triggers live capability checks for one model.
type ModelDoctorRunRequest struct {
	Body struct {
		Model string `json:"model" required:"true"`
	}
}

// ModelDoctorRunResponse returns the fresh capability report.
type ModelDoctorRunResponse struct {
	Body struct {
		Data ModelDoctorReport `json:"data"`
	}
}

// ProviderAuthStatus describes the stored login / credential status of a sign-in provider.
type ProviderAuthStatus struct {
	Connected   bool   `json:"connected"`
	Source      string `json:"source"`
	Account     string `json:"account,omitempty"`
	Masked      string `json:"masked,omitempty"`
	Hub         string `json:"hub,omitempty"`
	EndpointHub string `json:"endpointHub,omitempty"`
	CLILoginRow string `json:"cliLoginRow,omitempty"`
}

// ProviderAuthDeviceResponse is returned when starting, polling, or pasting into a sign-in flow.
type ProviderAuthDeviceResponse struct {
	LoginID         string `json:"loginID,omitempty"`
	VerificationURL string `json:"verificationURL,omitempty"`
	UserCode        string `json:"userCode,omitempty"`
	Status          string `json:"status,omitempty" enum:",pending,completed,failed"`
	Connected       bool   `json:"connected"`
	SaveRequired    bool   `json:"saveRequired,omitempty"`
	Error           string `json:"error,omitempty"`
	KimiIdentity    string `json:"kimiIdentity,omitempty"`
	Region          string `json:"region,omitempty"`
	Mode            string `json:"mode,omitempty"`
}

type ProviderAuthStatusRequest struct {
	ProviderType string `path:"providerType" required:"true" enum:"codex,neuraldeep,opencode,devin,kimi"`
	ProviderName string `path:"providerName" required:"true"`
	APIBase      string `query:"apiBase"`
	Mode         string `query:"mode"`
	Region       string `query:"region"`
	KimiIdentity string `query:"kimiIdentity"`
}

type ProviderAuthStatusResponse struct {
	Body ProviderAuthStatus
}

type ProviderAuthLogoutRequest struct {
	ProviderType string `path:"providerType" required:"true" enum:"codex,neuraldeep,opencode,devin,kimi"`
	ProviderName string `path:"providerName" required:"true"`
	Proxy        string `query:"proxy"`
	Mode         string `query:"mode"`
	Region       string `query:"region"`
	KimiIdentity string `query:"kimiIdentity"`
}

type ProviderAuthLogoutResponse struct {
	Body ProviderAuthStatus
}

type ProviderAuthDeviceStartRequest struct {
	ProviderType string `path:"providerType" required:"true" enum:"codex,neuraldeep,opencode,devin,kimi"`
	ProviderName string `path:"providerName" required:"true"`
	Body         struct {
		APIBase      *string `json:"apiBase,omitempty"`
		Proxy        *string `json:"proxy,omitempty"`
		Mode         *string `json:"mode,omitempty"`
		Region       *string `json:"region,omitempty"`
		KimiIdentity *string `json:"kimiIdentity,omitempty"`
	}
}

type ProviderAuthDeviceStartResponse struct {
	Body ProviderAuthDeviceResponse
}

type ProviderAuthDevicePollRequest struct {
	ProviderType string `path:"providerType" required:"true" enum:"codex,neuraldeep,opencode,devin,kimi"`
	ProviderName string `path:"providerName" required:"true"`
	LoginID      string `path:"loginID" required:"true"`
	Mode         string `query:"mode"`
	Region       string `query:"region"`
	KimiIdentity string `query:"kimiIdentity"`
}

type ProviderAuthDevicePollResponse struct {
	Body ProviderAuthDeviceResponse
}

type ProviderAuthDeviceCancelRequest struct {
	ProviderType string `path:"providerType" required:"true" enum:"codex,neuraldeep,opencode,devin,kimi"`
	ProviderName string `path:"providerName" required:"true"`
	LoginID      string `path:"loginID" required:"true"`
	Mode         string `query:"mode"`
	Region       string `query:"region"`
	KimiIdentity string `query:"kimiIdentity"`
}

type ProviderAuthDeviceCancelResponse struct {
	Body struct {
		Cancelled bool `json:"cancelled"`
	}
}

type ProviderAuthDevicePasteRequest struct {
	ProviderType string `path:"providerType" required:"true" enum:"codex,neuraldeep,opencode,devin,kimi"`
	ProviderName string `path:"providerName" required:"true"`
	LoginID      string `path:"loginID" required:"true"`
	Body         struct {
		URL string `json:"url"`
	}
}

type ProviderAuthDevicePasteResponse struct {
	Body ProviderAuthDeviceResponse
}

func registerProviderAuth(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{
		OperationID: "provider.auth.status",
		Method:      http.MethodGet,
		Path:        "/api/provider/auth/{providerType}/{providerName}",
		Tags:        []string{"provider"},
		Summary:     "Read provider OAuth sign-in status",
	}, wrap[ProviderAuthStatusRequest, ProviderAuthStatusResponse]("provider.auth.status", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.auth.logout",
		Method:      http.MethodDelete,
		Path:        "/api/provider/auth/{providerType}/{providerName}",
		Tags:        []string{"provider"},
		Summary:     "Sign out and remove stored provider OAuth credentials",
	}, wrap[ProviderAuthLogoutRequest, ProviderAuthLogoutResponse]("provider.auth.logout", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.auth.device.start",
		Method:      http.MethodPost,
		Path:        "/api/provider/auth/{providerType}/{providerName}/device",
		Tags:        []string{"provider"},
		Summary:     "Start a device or browser sign-in for a provider",
	}, wrap[ProviderAuthDeviceStartRequest, ProviderAuthDeviceStartResponse]("provider.auth.device.start", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.auth.device.poll",
		Method:      http.MethodGet,
		Path:        "/api/provider/auth/{providerType}/{providerName}/device/{loginID}",
		Tags:        []string{"provider"},
		Summary:     "Poll a pending provider sign-in attempt",
	}, wrap[ProviderAuthDevicePollRequest, ProviderAuthDevicePollResponse]("provider.auth.device.poll", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.auth.device.cancel",
		Method:      http.MethodDelete,
		Path:        "/api/provider/auth/{providerType}/{providerName}/device/{loginID}",
		Tags:        []string{"provider"},
		Summary:     "Cancel a pending provider sign-in attempt",
	}, wrap[ProviderAuthDeviceCancelRequest, ProviderAuthDeviceCancelResponse]("provider.auth.device.cancel", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.auth.device.paste",
		Method:      http.MethodPost,
		Path:        "/api/provider/auth/{providerType}/{providerName}/device/{loginID}/paste",
		Tags:        []string{"provider"},
		Summary:     "Submit a pasted OAuth callback URL to complete a pending sign-in",
	}, wrap[ProviderAuthDevicePasteRequest, ProviderAuthDevicePasteResponse]("provider.auth.device.paste", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.acp.inspect",
		Method:      http.MethodPost,
		Path:        "/api/provider/acp/inspect",
		Tags:        []string{"provider"},
		Summary:     "Inspect an ACP agent to discover supported modes and auth methods",
	}, wrap[ProviderACPInspectRequest, ProviderACPInspectResponse]("provider.acp.inspect", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.acp.status",
		Method:      http.MethodGet,
		Path:        "/api/provider/acp/status",
		Tags:        []string{"provider"},
		Summary:     "List runtime status, capabilities, and modes of configured ACP providers",
	}, wrap[ProviderACPStatusRequest, ProviderACPStatusResponse]("provider.acp.status", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.acp.restart",
		Method:      http.MethodPost,
		Path:        "/api/provider/{providerID}/acp/restart",
		Tags:        []string{"provider"},
		Summary:     "Stop and restart the running ACP agent process for a provider",
	}, wrap[ProviderACPRestartRequest, ProviderACPRestartResponse]("provider.acp.restart", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.acp.detect",
		Method:      http.MethodGet,
		Path:        "/api/provider/acp/detect",
		Tags:        []string{"provider"},
		Summary:     "Detect locally installed ACP CLI agents on PATH",
	}, wrap[ProviderACPDetectRequest, ProviderACPDetectResponse]("provider.acp.detect", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.acp.sessions.list",
		Method:      http.MethodGet,
		Path:        "/api/provider/{providerID}/acp/sessions",
		Tags:        []string{"provider"},
		Summary:     "List external sessions managed by an ACP provider",
	}, wrap[ProviderACPSessionsListRequest, ProviderACPSessionsListResponse]("provider.acp.sessions.list", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.acp.sessions.attach",
		Method:      http.MethodPost,
		Path:        "/api/provider/{providerID}/acp/sessions/attach",
		Tags:        []string{"provider"},
		Summary:     "Attach an external ACP session to a PineCode session",
	}, wrap[ProviderACPSessionsAttachRequest, ProviderACPSessionsAttachResponse]("provider.acp.sessions.attach", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.acp.sessions.delete",
		Method:      http.MethodDelete,
		Path:        "/api/provider/{providerID}/acp/sessions/{acpSessionID}",
		Tags:        []string{"provider"},
		Summary:     "Delete an external session on an ACP provider",
	}, wrap[ProviderACPSessionsDeleteRequest, ProviderACPSessionsDeleteResponse]("provider.acp.sessions.delete", h))

	huma.Register(api, huma.Operation{
		OperationID: "provider.local.detect",
		Method:      http.MethodGet,
		Path:        "/api/provider/local/detect",
		Tags:        []string{"provider"},
		Summary:     "Detect locally running Ollama or LM Studio inference servers",
	}, wrap[ProviderLocalDetectRequest, ProviderLocalDetectResponse]("provider.local.detect", h))

	huma.Register(api, huma.Operation{
		OperationID: "model.doctor.list",
		Method:      http.MethodGet,
		Path:        "/api/model/doctor",
		Tags:        []string{"model"},
		Summary:     "List cached model capability doctor reports",
	}, wrap[ModelDoctorListRequest, ModelDoctorListResponse]("model.doctor.list", h))

	huma.Register(api, huma.Operation{
		OperationID: "model.doctor.run",
		Method:      http.MethodPost,
		Path:        "/api/model/doctor",
		Tags:        []string{"model"},
		Summary:     "Run live streaming, system prompt, and tool-calling checks on a model",
	}, wrap[ModelDoctorRunRequest, ModelDoctorRunResponse]("model.doctor.run", h))
}
