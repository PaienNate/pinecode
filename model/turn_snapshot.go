package model

// TurnSnapshot stores bounded file captures outside the message pagination path.
type TurnSnapshot struct {
	IdleID    string `gorm:"primaryKey"`
	SessionID string `gorm:"not null;index"`
	Directory string `gorm:"not null"`
	Before    []byte
	After     []byte
}
