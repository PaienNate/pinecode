package model

// TerminalRestoreModel persists active interactive terminal tabs and their
// latest OSC-633 working directory so tabs can be restored across server restarts.
type TerminalRestoreModel struct {
	ID         string `gorm:"column:id;type:text;primaryKey"`
	Directory  string `gorm:"column:directory;type:text;not null;index"`
	CurrentCWD string `gorm:"column:current_cwd;type:text;not null"`
	Title      string `gorm:"column:title;type:text;not null"`
	Shell      string `gorm:"column:shell;type:text;not null"`
	Cols       int    `gorm:"column:cols;not null;default:120"`
	Rows       int    `gorm:"column:rows;not null;default:32"`
	UpdatedAt  int64  `gorm:"column:updated_at;not null;index;autoUpdateTime:false"`
}

func (TerminalRestoreModel) TableName() string {
	return "terminal_restore_sessions"
}
