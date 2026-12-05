package model

// PromptOverrideModel holds only user changes; deleting one restores the shipped default.
type PromptOverrideModel struct {
	Key    string `gorm:"primaryKey;size:32"`
	Source string `gorm:"type:text;not null"`
}
