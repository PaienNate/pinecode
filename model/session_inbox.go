package model

// SessionInboxModel is one prompt waiting for its turn.
//
// The composer shows these as rows that have not been answered yet, and the
// reader can re-order, re-deliver or drop them, so an inbox item needs an id the
// client can name, a stable order, and a status that survives a reload. It is
// the queue the frontend manages; pi's own steering queue is only the pipe the
// item is handed to.
type SessionInboxModel struct {
	RowID uint64 `gorm:"column:row_id;primary_key;autoIncrement"`

	// ID is the inbox id the client names. It is also the transcript id the
	// message takes once delivered, so the row the reader saw keeps its identity.
	ID string `gorm:"column:id;type:text;not null;index"`

	SessionID string `gorm:"column:session_id;type:text;not null;index:idx_session_inbox_pending"`

	// Type is the item kind: user, synthetic, compaction, move.
	Type string `gorm:"column:type;type:text;not null"`
	// Delivery is how the item reaches the turn: steer or queue.
	Delivery string `gorm:"column:delivery;type:text;not null"`
	// Status is pending, delivered or cancelled.
	Status string `gorm:"column:status;type:text;not null;index:idx_session_inbox_pending"`

	Created int64 `gorm:"column:created;not null"`
	// Payload is the item body as JSON, which is what the client renders while
	// the item waits and what the turn is given when it is delivered.
	Payload string `gorm:"column:payload;type:text"`
}

// TableName keeps the table name the inbox service uses.
func (SessionInboxModel) TableName() string { return "session_inbox" }

// The states an inbox item moves through.
const (
	SessionInboxPending   = "pending"
	SessionInboxDelivered = "delivered"
	SessionInboxCancelled = "cancelled"
)
