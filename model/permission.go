package model

// PermissionSavedModel is one approval the reader made permanent.
//
// A saved row is always an allow: denials come from configuration, which the
// operator controls, never from a click that could be mistaken for consent. The
// row is scoped to the project it was approved in, so approving a command in one
// repository does not approve it everywhere.
type PermissionSavedModel struct {
	ID string `gorm:"column:id;type:text;primaryKey"`

	ProjectID string `gorm:"column:project_id;type:text;not null;index"`

	// Action is what was approved, such as "edit" or "shell".
	Action string `gorm:"column:action;type:text;not null"`
	// Resource is the pattern the approval covers; "*" covers the whole action.
	Resource string `gorm:"column:resource;type:text;not null"`

	TimeCreated int64 `gorm:"column:time_created;not null"`
}

// TableName keeps the table name the reference implementation uses.
func (PermissionSavedModel) TableName() string { return "permission_saved" }
