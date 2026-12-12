package model

// TurnSnapshot stores CAS manifest captures outside the message pagination path.
type TurnSnapshot struct {
	IdleID        string `gorm:"primaryKey"`
	SessionID     string `gorm:"not null;index"`
	UserMessageID string `gorm:"index"`
	Directory     string `gorm:"not null"`
	Before        []byte
	After         []byte
}
