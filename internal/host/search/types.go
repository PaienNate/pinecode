package search

// State values reported by Status.State.
const (
	StateDisabled = "disabled"
	StateIndexing = "indexing"
	StateReady    = "ready"
	StateError    = "error"
)

// Settings holds persisted user preferences for global conversation search.
// Stored separately from the index directory so toggling off does not erase
// configuration and deleting the index cleanly resets index metadata.
type Settings struct {
	Enabled bool `json:"enabled"`
}

// HighlightSegment is one plain-text slice of a title or snippet.
// Structured segments let the UI highlight matches safely without innerHTML.
type HighlightSegment struct {
	Text  string `json:"text"`
	Match bool   `json:"match"`
}

// Progress reports live historical backfill / catch-up status.
type Progress struct {
	ProcessedRows int64   `json:"processedRows"`
	TotalRows     int64   `json:"totalRows"`
	Percent       float64 `json:"percent"`
	DocsPerSecond float64 `json:"docsPerSecond"`
	TargetRowID   int64   `json:"targetRowID"`
}

// IndexStats summarises index size, coverage and sync health.
type IndexStats struct {
	IndexedDocs      int64 `json:"indexedDocs"`
	UserDocs         int64 `json:"userDocs"`
	AssistantDocs    int64 `json:"assistantDocs"`
	SessionTitleDocs int64 `json:"sessionTitleDocs"`
	IndexedSessions  int64 `json:"indexedSessions"`
	SkippedDocs      int64 `json:"skippedDocs"`
	TotalDBMessages  int64 `json:"totalDBMessages"`
	TotalDBSessions  int64 `json:"totalDBSessions"`
	LastIndexedRowID int64 `json:"lastIndexedRowID"`
	MaxDBRowID       int64 `json:"maxDBRowID"`
	DiskBytes        int64 `json:"diskBytes"`
	IndexFiles       int64 `json:"indexFiles"`
	IndexExists      bool  `json:"indexExists"`
	LastBuildMs      int64 `json:"lastBuildMs"`
	LastSyncAt       int64 `json:"lastSyncAt"`
	LastSyncMs       int64 `json:"lastSyncMs"`
	SyncBatches      int64 `json:"syncBatches"`
}

// QueryStats summarises search usage, hit rate and latency.
type QueryStats struct {
	TotalQueries   int64   `json:"totalQueries"`
	HitQueries     int64   `json:"hitQueries"`
	ZeroHitQueries int64   `json:"zeroHitQueries"`
	HitRate        float64 `json:"hitRate"`
	AvgLatencyMs   float64 `json:"avgLatencyMs"`
	P95LatencyMs   float64 `json:"p95LatencyMs"`
	LastLatencyMs  float64 `json:"lastLatencyMs"`
}

// Status is the full status + statistics payload for the search page and settings.
type Status struct {
	Enabled   bool       `json:"enabled"`
	State     string     `json:"state"`
	LastError string     `json:"lastError,omitempty"`
	Progress  Progress   `json:"progress"`
	Index     IndexStats `json:"index"`
	Query     QueryStats `json:"query"`
}

// QueryRequest describes one global conversation search request.
type QueryRequest struct {
	Query     string
	Role      string // "", "all", "user", "assistant"
	ProjectID string
	From      int64  // unix ms, optional
	To        int64  // unix ms, optional
	Sort      string // "relevance" (default) | "newest"
	GroupBy   string // "session" (default) | "message"
	Limit     int
	Offset    int
}

// MessageMatch is one matched message (or session title match) inside a result.
type MessageMatch struct {
	MessageID     string             `json:"messageID"`
	TurnMessageID string             `json:"turnMessageID"`
	SessionID     string             `json:"sessionID"`
	SessionTitle  string             `json:"sessionTitle"`
	ProjectID     string             `json:"projectID"`
	ProjectName   string             `json:"projectName"`
	Directory     string             `json:"directory"`
	Role          string             `json:"role"` // "user" | "assistant" | "title"
	Created       int64              `json:"created"`
	Score         float64            `json:"score"`
	Snippet       []HighlightSegment `json:"snippet"`
}

// SessionGroup groups matched messages belonging to one conversation.
type SessionGroup struct {
	SessionID       string             `json:"sessionID"`
	SessionTitle    string             `json:"sessionTitle"`
	TitleHighlights []HighlightSegment `json:"titleHighlights"`
	TitleMatched    bool               `json:"titleMatched"`
	ProjectID       string             `json:"projectID"`
	ProjectName     string             `json:"projectName"`
	Directory       string             `json:"directory"`
	UpdatedAt       int64              `json:"updatedAt"`
	Score           float64            `json:"score"`
	HitCount        int                `json:"hitCount"`
	Matches         []MessageMatch     `json:"matches"`
}

// QueryResponse is returned by Search().
type QueryResponse struct {
	Query         string         `json:"query"`
	Enabled       bool           `json:"enabled"`
	State         string         `json:"state"`
	Partial       bool           `json:"partial"`
	ProgressPct   float64        `json:"progressPercent"`
	TookMs        float64        `json:"tookMs"`
	TotalHits     int            `json:"totalHits"`
	TotalSessions int            `json:"totalSessions"`
	GroupBy       string         `json:"groupBy"`
	Sort          string         `json:"sort"`
	Sessions      []SessionGroup `json:"sessions"`
	Messages      []MessageMatch `json:"messages"`
}
