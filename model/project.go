package model

import "time"

// ProjectModel is one directory the user has opened, as the web UI's left
// sidebar lists them.
//
// The columns mirror the reference implementation (opencode's `project` table)
// so the same rows answer the same contract: `worktree` is the canonical path a
// project resolves to (a git repository root when there is one), and the id is
// derived from it rather than generated, so the same directory is always the
// same project.
type ProjectModel struct {
	ID string `gorm:"column:id;type:text;primaryKey"`

	// Worktree is the canonical absolute path: the repository root when the
	// directory lives in a checkout, otherwise the directory itself.
	Worktree string `gorm:"column:worktree;type:text;not null;index"`

	// Vcs names the version control system, empty when there is none.
	Vcs string `gorm:"column:vcs;type:text"`

	Name string `gorm:"column:name;type:text"`

	IconURL         string `gorm:"column:icon_url;type:text"`
	IconURLOverride string `gorm:"column:icon_url_override;type:text"`
	IconColor       string `gorm:"column:icon_color;type:text"`

	TimeCreated     int64 `gorm:"column:time_created"`
	TimeUpdated     int64 `gorm:"column:time_updated"`
	TimeInitialized int64 `gorm:"column:time_initialized"`
	// TimeActive orders the sidebar: the most recently used project comes first.
	TimeActive   int64 `gorm:"column:time_active;index"`
	TimeArchived int64 `gorm:"column:time_archived;index"`

	// Sandboxes and Commands are JSON documents stored as text, so the schema
	// stays portable across the SQLite builds the reference supports.
	Sandboxes string `gorm:"column:sandboxes;type:text;not null;default:'[]'"`
	Commands  string `gorm:"column:commands;type:text"`
}

// TableName keeps the table name the contract and the reference implementation
// use, so a database written by either side stays readable.
func (ProjectModel) TableName() string { return "project" }

// CurrentTimeMillis is the unit every timestamp in the contract uses.
func CurrentTimeMillis() int64 { return time.Now().UnixMilli() }
