package tooling

import (
	"context"

	"auth/internal/core/memory"
	"auth/internal/workspace/jobs"
	"auth/internal/workspace/mqttbox"
	"auth/internal/workspace/redisbox"
	"auth/internal/workspace/sshbox"
)

// Env is what a tool call may read about the turn it runs in.
//
// Only CWD is always set. Every other field is optional and nil when the surface
// does not provide it, so a tool must check before use; a capability the surface
// lacks degrades instead of failing the call.
type Env struct {
	// CWD is the session working directory. Relative tool paths resolve here.
	CWD string

	// SessionID names the session this call belongs to. Tools that keep state
	// across calls — the hashline snapshot store — key on it, because a tool
	// call itself carries nothing between turns.
	SessionID string

	// ProjectID identifies the active project (used to scope project memories).
	ProjectID string

	// CanvasSession is set only for the session workspace.
	CanvasSession string

	// Shell is the shell a command runs in, from the agent's configuration. Empty
	// means the host default.
	Shell string

	// SessionDir is the persisted session bundle (<root>/<id>/) when disk
	// persistence is on. Search tools hide its parent so another session's
	// transcript cannot leak into this one's context.
	SessionDir string

	// LocalDir is the root `local://` names resolve under: the session's own
	// scratch space, where planning artifacts live without touching the working
	// tree. Empty means the scheme is unavailable and a local:// path is refused.
	LocalDir string

	// PlanMode is set for a turn that must not touch the working tree: only
	// `local://` artifacts may be written. It is what makes a plan a plan
	// instead of the first half of the change.
	PlanMode bool

	// ProposePlan submits the plan for approval and says what happens next. Nil
	// where no client can approve, and `propose` then reports the block instead
	// of pretending the plan was accepted.
	ProposePlan func(ctx context.Context, slug string) (string, error)

	// Confined is set for a turn whose reads stay inside CWD: a tool that walks
	// the tree does not follow symbolic links out of it.
	Confined bool

	// AttachImage hands the model a picture together with the result of the
	// running call. Nil where no agent runs the call, and read then refuses the
	// file as binary.
	AttachImage func(name, mimeType string, data []byte) error

	// ImageRefusal says why the session cannot take a picture now - its model
	// does not read images - or nil when it can. Nil where no refusal applies.
	ImageRefusal func() error

	// ToolCallID names the call this environment belongs to, when the surface
	// tracks one.
	ToolCallID string

	// LoadSkillBody returns a catalogued skill's full instructions. `available`
	// names every skill the session has when the asked-for one is missing, so the
	// model can correct itself instead of guessing.
	LoadSkillBody func(name string) (body string, available []string, found bool)

	// AskQuestions puts structured questions to the reader and blocks until one
	// is answered. Nil where no client can answer, and `question` then refuses
	// the call instead of hanging the turn.
	AskQuestions AskQuestions

	// OutputLineLimits caps how many lines each tool result or error may
	// contribute to the model's context, keyed by tool name; the empty-string key
	// carries the default applied to unlisted tools. A positive value also
	// activates the hard byte ceiling. Nil or 0 disables both.
	OutputLineLimits map[string]int

	// Details collects structured metadata emitted alongside a tool result
	// (such as question answers, diff files, or match counts) so UI renderers
	// can display rich cards live and after reload.
	Details map[string]any

	// OnProgress pushes incremental metadata updates (such as streaming shell
	// output or a spawned subagent sessionID) while the tool is still running.
	OnProgress func(details map[string]any)

	// Jobs manages asynchronous shell jobs and process-group cleanup across the
	// session. When nil, the shell tool falls back to foreground-only execution
	// and the job control tool is omitted.
	Jobs *jobs.Manager

	// ExtraShellEnv injects additional environment variables (for example
	// loopback egress proxy settings and harmless credential-broker
	// placeholders) into child shell invocations.
	ExtraShellEnv []string

	// SteerNotify returns a channel that closes as soon as a mid-turn user
	// steering prompt arrives after the call. Long-running foreground tools (such
	// as shell) can select on it to promote work to the background and yield the
	// turn immediately.
	SteerNotify func() <-chan struct{}

	// SearchSessions searches past conversation transcripts across sessions via
	// the host search index. Nil when conversation search is unavailable.
	SearchSessions func(ctx context.Context, req SessionSearchRequest) ([]SessionSearchHit, error)

	// ReadSession reads a bounded slice of messages from a past session.
	ReadSession func(ctx context.Context, req SessionReadRequest) (SessionReadResult, error)

	// Guardrail toggles populated from agent.guardrails config.
	AutoGeneratedGuard bool
	AutoFormat         bool
	BashInterceptor    bool

	// WebFetchValidateIP enables webfetch's private/reserved-address guard.
	// Off by default so TUN-mode fake-IP DNS resolutions stay fetchable.
	WebFetchValidateIP bool

	// ShellSnapshotPath points to a session-scoped login environment snapshot
	// script on Unix hosts, sourced before running non-login shell commands.
	ShellSnapshotPath string

	// CodeMode configures the optional QuickJS Codemode sandbox for this turn:
	// "" / "off" (disabled), "mcp" (MCP tools only), or "full" (built-ins + MCP).
	CodeMode               string
	CodeModeTimeoutSeconds int
	CodeModeMemoryLimitMB  int

	// BeforeInnerToolCall runs the turn's permission and hook gate for every
	// inner tool call invoked inside a Codemode `execute` script so scripted
	// calls obey the exact same policy as direct tool calls.
	BeforeInnerToolCall func(ctx context.Context, callID, toolName string, args []byte) error

	// Memory exposes PineCode's transparent long-term memory engine to memory tools.
	Memory *memory.Manager

	// SSH exposes PineCode's managed SSH workspace engine to passwordless SSH tools.
	SSH *sshbox.Manager

	// Redis exposes PineCode's managed Redis connections to passwordless Redis tools.
	Redis *redisbox.Manager

	// MQTT exposes PineCode's embedded MQTT console to passwordless MQTT tools.
	MQTT *mqttbox.Manager
}

// SessionSearchRequest describes a model-initiated historical session search.
type SessionSearchRequest struct {
	Query          string
	Role           string // "", "all", "user", "assistant"
	Scope          string // "project" (default) | "all"
	Limit          int
	IncludeCurrent bool
}

// SessionSearchHit is one matched message or session returned to session_search.
type SessionSearchHit struct {
	SessionID    string
	SessionTitle string
	EntryID      string
	Role         string
	CreatedAt    int64
	Snippet      string
	ProjectName  string
}

// SessionReadRequest asks for a bounded window of messages from one session.
type SessionReadRequest struct {
	SessionID     string
	AroundEntryID string
	Before        int
	After         int
}

// SessionReadEntry is one rendered message from a past session.
type SessionReadEntry struct {
	EntryID   string
	Role      string
	CreatedAt int64
	Text      string
}

// SessionReadResult is the bounded transcript returned to session_read.
type SessionReadResult struct {
	SessionID    string
	SessionTitle string
	TotalEntries int
	Entries      []SessionReadEntry
}

// SetDetail records one structured metadata field for the current tool call.
func (e *Env) SetDetail(key string, value any) {
	if e == nil || key == "" {
		return
	}
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	e.Details[key] = value
}

// EmitProgress publishes a partial metadata snapshot for the running tool call.
func (e *Env) EmitProgress(details map[string]any) {
	if e == nil || e.OnProgress == nil || len(details) == 0 {
		return
	}
	e.OnProgress(details)
}

// OutputLineLimit returns the effective line ceiling for a tool: its own entry
// when present, otherwise the default (empty-string) entry. 0 disables all
// output limiting for that tool.
func (e *Env) OutputLineLimit(tool string) int {
	if e == nil || e.OutputLineLimits == nil {
		return 0
	}
	if value, ok := e.OutputLineLimits[tool]; ok {
		return value
	}
	return e.OutputLineLimits[""]
}
