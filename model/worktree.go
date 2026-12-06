package model

type ManagedWorktree struct {
	Directory string `gorm:"primaryKey"`
	ProjectID string `gorm:"not null;index"`
	Token     string `gorm:"not null"`
}
