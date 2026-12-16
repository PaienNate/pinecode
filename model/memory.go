package model

// MemoryItemModel persists one structured memory record in SQLite (`memories`).
type MemoryItemModel struct {
	ID              string  `gorm:"primaryKey;size:64"`
	Scope           string  `gorm:"index;size:32;not null"`
	ProjectID       string  `gorm:"index;size:128"`
	Tier            string  `gorm:"index;size:32;not null"`
	Kind            string  `gorm:"index;size:32;not null"`
	Status          string  `gorm:"index;size:32;not null"`
	Veracity        string  `gorm:"size:32;not null"`
	DegradeTier     int     `gorm:"not null;default:1"`
	Pinned          bool    `gorm:"index;not null;default:false"`
	Title           string  `gorm:"type:text;not null"`
	Content         string  `gorm:"type:text;not null"`
	TagsJSON        string  `gorm:"type:text"`
	Importance      float64 `gorm:"not null;default:0.7"`
	Strength        float64 `gorm:"not null;default:1.0"`
	RecallCount     int     `gorm:"not null;default:0"`
	LastRecalledAt  int64   `gorm:"index"`
	SourceSessionID string  `gorm:"size:128"`
	SupersededBy    string  `gorm:"size:64"`
	ArchiveReason   string  `gorm:"type:text"`
	EmbeddingModel  string  `gorm:"size:128"`
	EmbeddingDim    int     `gorm:"not null;default:0"`
	EmbeddingBlob   []byte  `gorm:"type:blob"`
	SearchTokens    string  `gorm:"type:text"`
	CreatedAt       int64   `gorm:"index;not null;autoCreateTime:false"`
	UpdatedAt       int64   `gorm:"index;not null;autoUpdateTime:false"`
	DegradedAt      int64
}

// TableName overrides the GORM table name.
func (MemoryItemModel) TableName() string { return "memories" }

// MemoryProposalModel persists reviewable Dream consolidation proposals.
type MemoryProposalModel struct {
	ID              string  `gorm:"primaryKey;size:64"`
	RunID           string  `gorm:"index;size:64"`
	Action          string  `gorm:"size:32;not null"`
	TargetID        string  `gorm:"size:64"`
	SecondaryID     string  `gorm:"size:64"`
	Scope           string  `gorm:"size:32;not null"`
	ProjectID       string  `gorm:"size:128"`
	Kind            string  `gorm:"size:32;not null"`
	Title           string  `gorm:"type:text;not null"`
	Content         string  `gorm:"type:text;not null"`
	TagsJSON        string  `gorm:"type:text"`
	Importance      float64 `gorm:"not null;default:0.7"`
	Reason          string  `gorm:"type:text"`
	SourceSessionID string  `gorm:"size:128"`
	Status          string  `gorm:"index;size:32;not null"`
	CreatedAt       int64   `gorm:"index;not null;autoCreateTime:false"`
	ResolvedAt      int64
}

// TableName overrides the GORM table name.
func (MemoryProposalModel) TableName() string { return "memory_proposals" }

// MemoryRunModel persists Dream consolidation run audit logs.
type MemoryRunModel struct {
	ID              string `gorm:"primaryKey;size:64"`
	Trigger         string `gorm:"size:32;not null"`
	Status          string `gorm:"index;size:32;not null"`
	Phase           string `gorm:"size:32"`
	SessionsScanned int    `gorm:"not null;default:0"`
	CreatedCount    int    `gorm:"not null;default:0"`
	PromotedCount   int    `gorm:"not null;default:0"`
	DegradedCount   int    `gorm:"not null;default:0"`
	ShadowedCount   int    `gorm:"not null;default:0"`
	ProposalsCount  int    `gorm:"not null;default:0"`
	Summary         string `gorm:"type:text"`
	Error           string `gorm:"type:text"`
	StartedAt       int64  `gorm:"index;not null"`
	FinishedAt      int64
	DurationMs      int64
	CursorAt        int64 `gorm:"not null;default:0"`
}

// TableName overrides the GORM table name.
func (MemoryRunModel) TableName() string { return "memory_runs" }
