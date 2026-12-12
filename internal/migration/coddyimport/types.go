// Package coddyimport imports session bundles from coddy-agent into PineCode's
// SQLite session and session_entry tables.
//
// The importer is strictly read-only against the coddy-agent source directory:
// it never writes, locks, or mutates any file in the source tree.
package coddyimport

import "encoding/json"

// ConflictMode controls what happens when a session from the same source ID
// already exists in PineCode.
type ConflictMode string

const (
	ConflictSkip      ConflictMode = "skip"
	ConflictUpdate    ConflictMode = "update"
	ConflictOverwrite ConflictMode = "overwrite"
)

// SourceCandidate describes a detected coddy-agent sessions directory on disk.
type SourceCandidate struct {
	Path         string `json:"path"`
	SessionCount int    `json:"sessionCount"`
}

// ScanOptions configures a dry-run scan of a coddy-agent sessions directory.
type ScanOptions struct {
	SourceDir        string
	IncludeSubagents bool
	IncludeArchived  bool
	IncludeScheduler bool
}

// ProjectSummary groups discovered coddy-agent sessions by working directory.
type ProjectSummary struct {
	CWD             string `json:"cwd"`
	SessionCount    int    `json:"sessionCount"`
	SubagentCount   int    `json:"subagentCount"`
	AlreadyImported int    `json:"alreadyImported"`
	Updatable       int    `json:"updatable"`
	MessageCount    int    `json:"messageCount"`
}

// ScanResult is the preview produced before running an import.
type ScanResult struct {
	SourceDir        string            `json:"sourceDir"`
	Candidates       []SourceCandidate `json:"candidates"`
	TotalSessions    int               `json:"totalSessions"`
	SubagentSessions int               `json:"subagentSessions"`
	ArchivedSessions int               `json:"archivedSessions"`
	SchedulerSkipped int               `json:"schedulerSkipped"`
	AlreadyImported  int               `json:"alreadyImported"`
	Updatable        int               `json:"updatable"`
	TotalMessages    int               `json:"totalMessages"`
	Projects         []ProjectSummary  `json:"projects"`
	SourceModels     []string          `json:"sourceModels"`
}

// MediaSaver persists a binary image/media blob and returns its content hash.
type MediaSaver func(mimeType string, data []byte) (string, error)

// ImportOptions configures an actual migration run.
type ImportOptions struct {
	SourceDir        string
	CWDs             []string // optional whitelist; empty imports all projects
	IncludeSubagents bool
	IncludeArchived  bool
	IncludeScheduler bool
	Mode             ConflictMode
	ModelMap         map[string]string // optional source model -> target "<provider>/<model>"
	SaveMedia        MediaSaver
	OnProgress       func(done, total int, currentTitle string)
}

// SessionError records one bundle that could not be migrated.
type SessionError struct {
	SourceID string `json:"sourceId"`
	Title    string `json:"title,omitempty"`
	Error    string `json:"error"`
}

// ImportResult reports the outcome of a migration run.
type ImportResult struct {
	SourceDir        string         `json:"sourceDir"`
	Imported         int            `json:"imported"`
	Updated          int            `json:"updated"`
	Skipped          int            `json:"skipped"`
	Failed           int            `json:"failed"`
	EntriesWritten   int            `json:"entriesWritten"`
	MediaSaved       int            `json:"mediaSaved"`
	ProjectsResolved int            `json:"projectsResolved"`
	Errors           []SessionError `json:"errors"`
}

// ---- coddy-agent on-disk bundle schemas ----

type coddyMeta struct {
	Version               int             `json:"version"`
	ID                    string          `json:"id"`
	CWD                   string          `json:"cwd"`
	Mode                  string          `json:"mode"`
	SelectedModelID       string          `json:"selectedModelId"`
	SelectedReasoning     string          `json:"selectedReasoning"`
	Title                 string          `json:"title"`
	TitlePinned           string          `json:"titlePinned"`
	Tags                  []string        `json:"tags"`
	Archived              bool            `json:"archived"`
	ArchivedAt            string          `json:"archivedAt"`
	Origin                string          `json:"origin"`
	Pinned                bool            `json:"pinned"`
	PinnedAt              string          `json:"pinnedAt"`
	UpdatedAt             string          `json:"updatedAt"`
	CreatedAt             string          `json:"createdAt"`
	LastUsedAt            string          `json:"lastUsedAt"`
	MessageCount          *int            `json:"messageCount"`
	SchedulerRun          bool            `json:"schedulerRun"`
	SchedulerJobID        string          `json:"schedulerJobId"`
	SubagentRun           bool            `json:"subagentRun"`
	ParentSessionID       string          `json:"parentSessionId"`
	SubagentName          string          `json:"subagentName"`
	SubagentTaskID        string          `json:"subagentTaskId"`
	SubagentDepth         int             `json:"subagentDepth"`
	SessionPermissionMode string          `json:"sessionPermissionMode"`
	Goal                  json.RawMessage `json:"goal"`
}

type coddyMessagesFile struct {
	Version  int            `json:"version"`
	Messages []coddyMessage `json:"messages"`
}

type coddyMessage struct {
	Role                string           `json:"role"`
	Content             string           `json:"content"`
	ImageParts          []coddyImagePart `json:"image_parts"`
	Artifacts           []coddyArtifact  `json:"artifacts"`
	Reasoning           string           `json:"reasoning"`
	ReasoningSignature  string           `json:"reasoning_signature"`
	ReasoningDurationMs int64            `json:"reasoning_duration_ms"`
	ReasoningTokens     int              `json:"reasoning_tokens"`
	Truncated           bool             `json:"truncated"`
	ToolCalls           []coddyToolCall  `json:"tool_calls"`
	ToolCallID          string           `json:"tool_call_id"`
	Rules               string           `json:"rules"`
	Model               string           `json:"model"`
	CreatedAt           string           `json:"created_at"`
	PlanDocument        *coddyPlanDoc    `json:"plan_document"`
	CompactionSummary   bool             `json:"compaction_summary"`
	CompactionBlock     bool             `json:"compaction_block"`
	BackgroundWake      json.RawMessage  `json:"background_wake"`
	GoalTurn            *coddyGoalTurn   `json:"goal_turn"`
	FollowUp            bool             `json:"follow_up"`
	Goal                string           `json:"goal"`
	AgentTools          []coddyAgentTool `json:"agent_tools"`
}

type coddyToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	InputJSON string `json:"input"`
}

type coddyImagePart struct {
	DataURL       string `json:"data_url"`
	Name          string `json:"name"`
	FilePath      string `json:"file_path"`
	ThumbnailPath string `json:"thumbnail_path"`
	MIMEType      string `json:"mime_type"`
	Size          int    `json:"size"`
}

type coddyArtifact struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type coddyPlanDoc struct {
	Content   string `json:"content"`
	Body      string `json:"body"`
	Path      string `json:"path"`
	Discarded bool   `json:"discarded"`
}

type coddyGoalTurn struct {
	Kind string `json:"kind"`
}

type coddyAgentTool struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	Input       string `json:"input"`
	Output      string `json:"output"`
	OutputLines int    `json:"output_lines"`
	TextOffset  int    `json:"text_offset"`
}

type coddyToolMeta struct {
	ToolCallID string `json:"toolCallId"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
}

type discoveredBundle struct {
	Dir            string
	SourceID       string
	ParentSourceID string
	Meta           coddyMeta
	IsSubagent     bool
	Depth          int
	EstimatedMsgs  int
}
