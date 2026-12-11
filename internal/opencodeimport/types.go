// Package opencodeimport imports session histories from an OpenCode SQLite
// database (opencode.db) into PineCode's session and session_entry tables.
//
// The importer is strictly read-only against the OpenCode source database: it
// opens opencode.db with mode=ro and query_only=1 (falling back to immutable=1
// for read-only media without a WAL) and never mutates the source.
//
// Both OpenCode v2 (session_v2 + session_message) and legacy OpenCode v1
// (session + message + part) schemas are supported so Linux, macOS, and
// Windows installations work across versions.
package opencodeimport

import "encoding/json"

// ConflictMode controls what happens when a session from the same source ID
// already exists in PineCode.
type ConflictMode string

const (
	ConflictSkip      ConflictMode = "skip"
	ConflictUpdate    ConflictMode = "update"
	ConflictOverwrite ConflictMode = "overwrite"
)

// SourceCandidate describes a detected OpenCode database file on disk.
type SourceCandidate struct {
	Path         string `json:"path"`
	SessionCount int    `json:"sessionCount"`
}

// ScanOptions configures a dry-run scan of an OpenCode SQLite database.
type ScanOptions struct {
	SourcePath       string
	IncludeSubagents bool
	IncludeArchived  bool
}

// ProjectSummary groups discovered OpenCode sessions by canonical project directory.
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
	SourcePath       string            `json:"sourcePath"`
	Candidates       []SourceCandidate `json:"candidates"`
	TotalSessions    int               `json:"totalSessions"`
	SubagentSessions int               `json:"subagentSessions"`
	ArchivedSessions int               `json:"archivedSessions"`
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
	SourcePath       string
	CWDs             []string // optional whitelist; empty imports all projects
	IncludeSubagents bool
	IncludeArchived  bool
	Mode             ConflictMode
	ModelMap         map[string]string // optional source "<provider>/<model>" -> target "<provider>/<model>"
	SaveMedia        MediaSaver
	OnProgress       func(done, total int, currentTitle string)
}

// SessionError records one source session that could not be migrated.
type SessionError struct {
	SourceID string `json:"sourceId"`
	Title    string `json:"title,omitempty"`
	Error    string `json:"error"`
}

// ImportResult reports the outcome of a migration run.
type ImportResult struct {
	SourcePath       string         `json:"sourcePath"`
	Imported         int            `json:"imported"`
	Updated          int            `json:"updated"`
	Skipped          int            `json:"skipped"`
	Failed           int            `json:"failed"`
	EntriesWritten   int            `json:"entriesWritten"`
	MediaSaved       int            `json:"mediaSaved"`
	ProjectsResolved int            `json:"projectsResolved"`
	Errors           []SessionError `json:"errors"`
}

// ---- OpenCode SQLite source schemas ----

type schemaVersion int

const (
	schemaV2 schemaVersion = 2
	schemaV1 schemaVersion = 1
)

type ocProject struct {
	ID       string
	Worktree string
	Vcs      string
	Name     string
}

type ocSession struct {
	ID               string
	ProjectID        string
	ProjectWorktree  string
	ParentID         string
	Slug             string
	Directory        string
	Subpath          string
	Title            string
	Version          string
	Agent            string
	ModelRaw         string
	Cost             float64
	TokensInput      int64
	TokensOutput     int64
	TokensReasoning  int64
	TokensCacheRead  int64
	TokensCacheWrite int64
	TimeCreated      int64
	TimeUpdated      int64
	TimeArchived     int64
	TimeIdle         int64
	TimeViewed       int64
	IdleOutcome      string
	Schema           schemaVersion
	Depth            int
	IsSubagent       bool
	MessageCount     int
}

type ocMessageRow struct {
	ID          string
	Type        string
	Seq         int64
	TimeCreated int64
	TimeUpdated int64
	Data        string
}

// ---- OpenCode v2 JSON payloads (session_message.data) ----

type ocModelRef struct {
	ID         string `json:"id"`
	ModelID    string `json:"modelID"`
	ProviderID string `json:"providerID"`
	Variant    string `json:"variant,omitempty"`
}

func (m ocModelRef) resolvedModelID() string {
	if m.ID != "" {
		return m.ID
	}
	return m.ModelID
}

type ocTokens struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	Reasoning float64 `json:"reasoning"`
	Cache     struct {
		Read  float64 `json:"read"`
		Write float64 `json:"write"`
	} `json:"cache"`
}

type ocTime struct {
	Created    float64 `json:"created"`
	FirstToken float64 `json:"firstToken"`
	Streamed   float64 `json:"streamed"`
	Completed  float64 `json:"completed"`
	Ran        float64 `json:"ran"`
	Start      float64 `json:"start"`
	End        float64 `json:"end"`
}

type ocError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Name    string `json:"name"`
	Data    struct {
		Message string `json:"message"`
	} `json:"data"`
}

func (e *ocError) normalized() (errType, msg string) {
	if e == nil {
		return "", ""
	}
	errType = e.Type
	if errType == "" {
		errType = e.Name
	}
	msg = e.Message
	if msg == "" {
		msg = e.Data.Message
	}
	if errType == "" && msg != "" {
		errType = "unknown"
	}
	return errType, msg
}

type ocFileAttachment struct {
	Data   string `json:"data"`
	URI    string `json:"uri"`
	URL    string `json:"url"`
	Mime   string `json:"mime"`
	Name   string `json:"name"`
	Source any    `json:"source,omitempty"`
}

type ocUserData struct {
	Text     string             `json:"text"`
	Time     ocTime             `json:"time"`
	Files    []ocFileAttachment `json:"files"`
	Agents   json.RawMessage    `json:"agents"`
	Skills   json.RawMessage    `json:"skills"`
	Metadata json.RawMessage    `json:"metadata"`
}

type ocAssistantSnapshot struct {
	Start string   `json:"start"`
	End   string   `json:"end"`
	Files []string `json:"files"`
}

type ocAssistantData struct {
	Agent     string               `json:"agent"`
	Model     *ocModelRef          `json:"model"`
	Content   []ocContentPart      `json:"content"`
	Snapshot  *ocAssistantSnapshot `json:"snapshot"`
	Finish    string               `json:"finish"`
	RawFinish string               `json:"rawFinish"`
	Cost      float64              `json:"cost"`
	Tokens    *ocTokens            `json:"tokens"`
	Error     *ocError             `json:"error"`
	Time      ocTime               `json:"time"`
}

type ocContentPart struct {
	Type     string          `json:"type"`
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Text     string          `json:"text"`
	Executed *bool           `json:"executed"`
	Time     *ocTime         `json:"time"`
	State    *ocToolState    `json:"state"`
	Metadata json.RawMessage `json:"metadata"`
}

type ocToolState struct {
	Status   string          `json:"status"`
	Input    json.RawMessage `json:"input"`
	Content  []ocToolContent `json:"content"`
	Output   string          `json:"output"`
	Metadata map[string]any  `json:"metadata"`
	Error    json.RawMessage `json:"error"`
	Time     *ocTime         `json:"time"`
}

type ocToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Mime string `json:"mime"`
	URI  string `json:"uri"`
	Data string `json:"data"`
	Name string `json:"name"`
}

type ocIdleData struct {
	Time    ocTime   `json:"time"`
	Outcome string   `json:"outcome"`
	Error   *ocError `json:"error"`
}

type ocCompactionData struct {
	Time    ocTime      `json:"time"`
	Status  string      `json:"status"`
	Reason  string      `json:"reason"`
	Summary string      `json:"summary"`
	Recent  string      `json:"recent"`
	Model   *ocModelRef `json:"model"`
	Tokens  *ocTokens   `json:"tokens"`
	Cost    float64     `json:"cost"`
}
