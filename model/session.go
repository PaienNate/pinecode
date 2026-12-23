package model

// SessionModel is one conversation. The right-hand side of the UI lists the
// sessions of the selected project, so the row carries the project it belongs
// to and the directory it runs in.
//
// Only the columns needed to list, create and fetch a conversation are here;
// messages, tool calls and the rest of the runtime state land in their own
// tables as those features are implemented.
type SessionModel struct {
	ID string `gorm:"column:id;type:text;primaryKey"`

	// ProjectID is the project row this session belongs to. Sessions are always
	// listed per project, so it is indexed and never empty.
	ProjectID string `gorm:"column:project_id;type:text;not null;index"`

	// ParentID marks a child session (a subagent run or a fork).
	ParentID string `gorm:"column:parent_id;type:text;index"`

	// Directory is where the session runs; Subpath narrows it further.
	Directory string `gorm:"column:directory;type:text;not null"`
	Subpath   string `gorm:"column:subpath;type:text"`

	TitleAttempted bool   `gorm:"column:title_attempted;not null;default:false"`
	Title          string `gorm:"column:title;type:text"`

	// Slug is the stable, human-readable handle for the session; Version is the
	// contract version the row was written against.
	Slug    string `gorm:"column:slug;type:text;not null"`
	Version string `gorm:"column:version;type:text;not null"`

	// AgentID and Model select how the session runs. Model is JSON because the
	// contract allows a provider, a model and a variant.
	AgentID string `gorm:"column:agent;type:text"`
	Model   string `gorm:"column:model;type:text"`

	// PrePlanModel is the JSON model reference to restore when a session leaves
	// the Plan agent; empty when the session is not planning.
	PrePlanModel string `gorm:"column:pre_plan_model;type:text"`

	// PrePlanTeam is the team name to restore when a session leaves the Plan
	// agent; empty when the session was not running on a team.
	PrePlanTeam string `gorm:"column:pre_plan_team;type:text"`

	// Team names the cadre team this session runs on, empty for a session on a
	// single model. The lead's model is also written into Model, so a turn reads
	// the same reference a hand-over left behind instead of resolving the team
	// again mid-request.
	Team string `gorm:"column:team;type:text"`

	// Permissions and Metadata are JSON documents.
	Permissions string `gorm:"column:permission;type:text"`
	Metadata    string `gorm:"column:metadata;type:text"`

	Cost         float64 `gorm:"column:cost;type:real;not null;default:0"`
	TokensInput  int64   `gorm:"column:tokens_input;not null;default:0"`
	TokensOutput int64   `gorm:"column:tokens_output;not null;default:0"`
	TokensReason int64   `gorm:"column:tokens_reasoning;not null;default:0"`
	TokensCacheR int64   `gorm:"column:tokens_cache_read;not null;default:0"`
	TokensCacheW int64   `gorm:"column:tokens_cache_write;not null;default:0"`

	TimeCreated  int64 `gorm:"column:time_created;index"`
	TimeUpdated  int64 `gorm:"column:time_updated;index"`
	TimeBusy     int64 `gorm:"column:time_busy"`
	TimeIdle     int64 `gorm:"column:time_idle"`
	TimeViewed   int64 `gorm:"column:time_viewed"`
	TimeArchived int64 `gorm:"column:time_archived;index"`

	// Outcome is the terminal state of the session's last finished turn
	// ("succeeded", "failed", "interrupted"), empty before any turn has settled.
	Outcome string `gorm:"column:outcome;type:text"`

	// LeafID is nil for legacy histories (use their tail); an empty string selects the root.
	LeafID *string `gorm:"column:leaf_id;type:text"`

	// RevertMessageID is the staged revert boundary: the message the transcript
	// would be cut back to if the reader confirms. It lives on the session
	// because a staged revert outlives the request that made it and has to be
	// visible to every client watching the session.
	RevertMessageID       string `gorm:"column:revert_message_id;type:text"`
	RevertSnapshotID      string `gorm:"column:revert_snapshot_id;type:text"`
	RevertRestoreSnapshot []byte `gorm:"column:revert_restore_snapshot;type:blob"`
	RevertFiles           string `gorm:"column:revert_files;type:text"`
	RevertFilesApplied    bool   `gorm:"column:revert_files_applied;default:false"`
}

// TableName keeps the table name the reference implementation uses.
func (SessionModel) TableName() string { return "session" }
