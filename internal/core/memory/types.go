// Package memory implements PineCode's transparent, weight-driven long-term
// memory and Dream consolidation engine.
//
// Design synthesizes three proven ideas into one pure-Go, SQLite-backed core:
//   - Layered prompt budget (Letta): pinned/high-weight `core` memories sit in
//     the system prompt within a strict CJK-aware token budget (sorted stably
//     by ID to preserve LLM prompt caches); `working` / `episodic` memories are
//     recalled on demand.
//   - Explicit multi-factor weight & degradation (OMP Mnemopi / BEAM):
//     `effectiveWeight = importance * strength * veracityWeight * tierWeight`,
//     with Weibull-like recall-reinforced decay, Tier 1→2→3 degradation, and
//     soft-invalidation chains (`superseded_by`).
//   - Shadow preservation & reviewable Dream consolidation (Open Oneiros +
//     Letta Reflection): decayed or superseded items sink into `shadow` instead
//     of hard deletion, and background Dream runs can emit human-reviewable
//     proposals (`review` mode) or apply automatically (`auto` mode).
package memory

import (
	"context"
	"time"
)

// Tier represents where a memory sits in the cognitive lifecycle.
type Tier string

const (
	TierCore     Tier = "core"
	TierWorking  Tier = "working"
	TierEpisodic Tier = "episodic"
	TierShadow   Tier = "shadow"
)

// Kind classifies the semantic category of a memory.
type Kind string

const (
	KindPreference Kind = "preference"
	KindCorrection Kind = "correction"
	KindFact       Kind = "fact"
	KindDecision   Kind = "decision"
	KindWorkflow   Kind = "workflow"
)

// Veracity captures provenance reliability (mirroring Mnemopi veracity weights).
type Veracity string

const (
	VeracityStated    Veracity = "stated"
	VeracityConfirmed Veracity = "confirmed"
	VeracityUnknown   Veracity = "unknown"
	VeracityInferred  Veracity = "inferred"
	VeracityImported  Veracity = "imported"
	VeracityTool      Veracity = "tool"
	VeracityFalse     Veracity = "false"
)

// Status tracks review and conflict state.
type Status string

const (
	StatusTentative  Status = "tentative"
	StatusConfirmed  Status = "confirmed"
	StatusConflicted Status = "conflicted"
	StatusArchived   Status = "archived"
)

// Scope decides whether a memory applies globally or to a single project.
type Scope string

const (
	ScopeGlobal  Scope = "global"
	ScopeProject Scope = "project"
)

// Item is one structured memory record with explicit weight and provenance.
type Item struct {
	ID                 string    `json:"id"`
	Scope              Scope     `json:"scope"`
	ProjectID          string    `json:"projectID,omitempty"`
	Tier               Tier      `json:"tier"`
	Kind               Kind      `json:"kind"`
	Status             Status    `json:"status"`
	Veracity           Veracity  `json:"veracity"`
	DegradeTier        int       `json:"degradeTier"`
	Pinned             bool      `json:"pinned"`
	Title              string    `json:"title"`
	Content            string    `json:"content"`
	Tags               []string  `json:"tags"`
	Importance         float64   `json:"importance"`
	Strength           float64   `json:"strength"`
	EffectiveWeight    float64   `json:"effectiveWeight"`
	RecallCount        int       `json:"recallCount"`
	LastRecalledAt     int64     `json:"lastRecalledAt,omitempty"`
	SourceSessionID    string    `json:"sourceSessionID,omitempty"`
	SupersededBy       string    `json:"supersededBy,omitempty"`
	ArchiveReason      string    `json:"archiveReason,omitempty"`
	EmbeddingModel     string    `json:"embeddingModel,omitempty"`
	EmbeddingDim       int       `json:"embeddingDim,omitempty"`
	Embedding          []float32 `json:"-"`
	SearchTokens       string    `json:"-"`
	TokenEstimate      int       `json:"tokenEstimate"`
	DecayDaysRemaining int       `json:"decayDaysRemaining"`
	CreatedAt          int64     `json:"createdAt"`
	UpdatedAt          int64     `json:"updatedAt"`
	DegradedAt         int64     `json:"degradedAt,omitempty"`
}

// ProposalAction names what a Dream proposal intends to do if approved.
type ProposalAction string

const (
	ProposalCreate          ProposalAction = "create"
	ProposalPromoteCore     ProposalAction = "promote_core"
	ProposalUpdate          ProposalAction = "update"
	ProposalResolveConflict ProposalAction = "resolve_conflict"
	ProposalArchive         ProposalAction = "archive"
)

// Proposal is a reviewable memory change produced by a Dream run.
type Proposal struct {
	ID              string         `json:"id"`
	RunID           string         `json:"runID"`
	Action          ProposalAction `json:"action"`
	TargetID        string         `json:"targetID,omitempty"`
	SecondaryID     string         `json:"secondaryID,omitempty"`
	Scope           Scope          `json:"scope"`
	ProjectID       string         `json:"projectID,omitempty"`
	Kind            Kind           `json:"kind"`
	Title           string         `json:"title"`
	Content         string         `json:"content"`
	Tags            []string       `json:"tags"`
	Importance      float64        `json:"importance"`
	Reason          string         `json:"reason"`
	SourceSessionID string         `json:"sourceSessionID,omitempty"`
	Status          string         `json:"status"` // pending | approved | rejected
	CreatedAt       int64          `json:"createdAt"`
	ResolvedAt      int64          `json:"resolvedAt,omitempty"`
}

// Run records one Dream consolidation execution for observability and audit.
type Run struct {
	ID              string `json:"id"`
	Trigger         string `json:"trigger"` // manual | auto | command
	Status          string `json:"status"`  // running | succeeded | skipped | failed
	Phase           string `json:"phase"`
	SessionsScanned int    `json:"sessionsScanned"`
	CreatedCount    int    `json:"createdCount"`
	PromotedCount   int    `json:"promotedCount"`
	DegradedCount   int    `json:"degradedCount"`
	ShadowedCount   int    `json:"shadowedCount"`
	ProposalsCount  int    `json:"proposalsCount"`
	Summary         string `json:"summary"`
	Error           string `json:"error,omitempty"`
	StartedAt       int64  `json:"startedAt"`
	FinishedAt      int64  `json:"finishedAt,omitempty"`
	DurationMs      int64  `json:"durationMs"`
	CursorAt        int64  `json:"-"`
}

// Stats powers the Memory & Dream dashboard header and health bar.
type Stats struct {
	Enabled             bool   `json:"enabled"`
	CoreTokensUsed      int    `json:"coreTokensUsed"`
	CoreTokenBudget     int    `json:"coreTokenBudget"`
	TotalCount          int    `json:"totalCount"`
	CoreCount           int    `json:"coreCount"`
	WorkingCount        int    `json:"workingCount"`
	EpisodicCount       int    `json:"episodicCount"`
	ShadowCount         int    `json:"shadowCount"`
	TentativeCount      int    `json:"tentativeCount"`
	ConflictedCount     int    `json:"conflictedCount"`
	PendingProposals    int    `json:"pendingProposals"`
	StaleEmbeddingCount int    `json:"staleEmbeddingCount"`
	EmbeddingEnabled    bool   `json:"embeddingEnabled"`
	EmbeddingModel      string `json:"embeddingModel,omitempty"`
	DreamEnabled        bool   `json:"dreamEnabled"`
	DreamRunning        bool   `json:"dreamRunning"`
	DreamPhase          string `json:"dreamPhase,omitempty"`
	DreamMergeMode      string `json:"dreamMergeMode"`
	LastDreamAt         int64  `json:"lastDreamAt,omitempty"`
	SessionsSinceDream  int    `json:"sessionsSinceDream"`
	DreamMinSessions    int    `json:"dreamMinSessions"`
	DreamIntervalHours  int    `json:"dreamIntervalHours"`
}

// Config is the effective runtime configuration for Memory + Dream.
type Config struct {
	Enabled              bool   `json:"enabled"`
	CoreTokenBudget      int    `json:"coreTokenBudget"`
	AutoRecall           bool   `json:"autoRecall"`
	DreamEnabled         bool   `json:"dreamEnabled"`
	DreamIntervalHours   int    `json:"dreamIntervalHours"`
	DreamMinSessions     int    `json:"dreamMinSessions"`
	DreamMergeMode       string `json:"dreamMergeMode"` // review | auto
	DreamModel           string `json:"dreamModel,omitempty"`
	EmbeddingEnabled     bool   `json:"embeddingEnabled"`
	EmbeddingURL         string `json:"embeddingURL,omitempty"`
	EmbeddingAPIKey      string `json:"embeddingAPIKey,omitempty"`
	HasEmbeddingAPIKey   bool   `json:"hasEmbeddingAPIKey"`
	EmbeddingModel       string `json:"embeddingModel,omitempty"`
	EmbeddingQueryPrefix string `json:"embeddingQueryPrefix,omitempty"`
	EmbeddingDim         int    `json:"embeddingDim,omitempty"`
}

// EmbeddingPreset describes a recommended Chinese-capable embedding endpoint.
type EmbeddingPreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Model       string `json:"model"`
	QueryPrefix string `json:"queryPrefix,omitempty"`
	Dim         int    `json:"dim"`
	Local       bool   `json:"local"`
	Note        string `json:"note"`
}

// ListFilter filters memories for API and tool queries.
type ListFilter struct {
	Scope     Scope
	ProjectID string
	Tier      Tier
	Kind      Kind
	Status    Status
	Query     string
	Sort      string // weight | recent | recalled | created
	Limit     int
	Offset    int
}

// RecallQuery asks the memory engine for ranked relevant memories.
type RecallQuery struct {
	Query         string
	ProjectID     string
	IncludeShadow bool
	Limit         int
	RecordHit     bool
}

// RecallHit is a ranked memory search match with score breakdown.
type RecallHit struct {
	Item         Item    `json:"item"`
	Score        float64 `json:"score"`
	LexicalScore float64 `json:"lexicalScore"`
	VectorScore  float64 `json:"vectorScore"`
	WeightFactor float64 `json:"weightFactor"`
}

// SessionTranscript is a bounded recent session snapshot fed into Dream extraction.
type SessionTranscript struct {
	SessionID string
	ProjectID string
	Title     string
	UpdatedAt time.Time
	Text      string
}

// CompleteFunc invokes a fast LLM model for Dream extraction/consolidation.
type CompleteFunc func(ctx context.Context, systemPrompt, userPrompt string) (string, error)

// SessionFeedFunc lists recently idle sessions updated after `since` for Dream.
type SessionFeedFunc func(ctx context.Context, since time.Time, limit int) ([]SessionTranscript, error)

// Store is the persistence contract implemented by `model/memory_store.go`.
type Store interface {
	ListItems(ctx context.Context, filter ListFilter) ([]Item, error)
	GetItem(ctx context.Context, id string) (*Item, error)
	UpsertItem(ctx context.Context, item Item) error
	DeleteItem(ctx context.Context, id string) error
	RecordHit(ctx context.Context, id string, recalledAt int64, strength float64) error

	ListProposals(ctx context.Context, status string, limit int) ([]Proposal, error)
	GetProposal(ctx context.Context, id string) (*Proposal, error)
	UpsertProposal(ctx context.Context, proposal Proposal) error

	ListRuns(ctx context.Context, limit int) ([]Run, error)
	UpsertRun(ctx context.Context, run Run) error
	LastSuccessfulRun(ctx context.Context) (*Run, error)
	LastCursorAt(ctx context.Context) (int64, error)
	RecoverInterruptedRuns(ctx context.Context, reason string, finishedAt int64) (int64, error)
}
