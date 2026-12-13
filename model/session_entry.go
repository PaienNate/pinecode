package model

// SessionEntryModel is one line of a session's append-only log.
//
// The shape follows pi's session format: entries carry an id, a parent id and a
// sequence, so a session is a tree that can also be read linearly. Splitting the
// log into rows instead of a JSONL file keeps the same semantics while making
// "the messages of one session, in order" an indexed read.
type SessionEntryModel struct {
	ID string `gorm:"column:id;type:text;primaryKey"`

	SessionID string `gorm:"column:session_id;type:text;not null;uniqueIndex:idx_session_entry_seq;index:idx_session_entry_session_type,priority:1"`
	// ParentID links an entry to the one it follows; empty means the root.
	ParentID string `gorm:"column:parent_id;type:text"`
	// Seq orders entries within a session without depending on timestamps.
	Seq int64 `gorm:"column:seq;not null;uniqueIndex:idx_session_entry_seq"`

	// Type is the entry kind: message, model_change, compaction, custom, ...
	Type string `gorm:"column:type;type:text;not null;index;index:idx_session_entry_session_type,priority:2"`

	Created int64 `gorm:"column:created;not null"`
	// Data is the entry payload as JSON, so an unknown entry type survives a
	// round trip instead of being dropped.
	Data string `gorm:"column:data;type:text"`
}

// TableName keeps the table name the session service uses.
func (SessionEntryModel) TableName() string { return "session_entry" }
