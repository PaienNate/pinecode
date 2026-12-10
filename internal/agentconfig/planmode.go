package agentconfig

// PlanMode is the YAML plan_mode section.
type PlanMode struct {
	// Enabled makes new sessions start read-only until a plan is approved.
	Enabled bool `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	// Yolo arms a prewalk hand-off together with plan mode, so an approved plan
	// is implemented by the cheaper model rather than the planner. It needs a
	// prewalk target; without one it is plain plan mode.
	Yolo bool `yaml:"yolo" json:"yolo" mapstructure:"yolo"`
	// Autosave copies approved plans into the workspace (default .pinecode/plans).
	Autosave bool `yaml:"autosave" json:"autosave" mapstructure:"autosave"`
	// AutosaveDir overrides the directory where approved plans are saved
	// (~, absolute, or cwd-relative). Empty uses <cwd>/.pinecode/plans.
	AutosaveDir string `yaml:"autosave_dir" json:"autosave_dir" mapstructure:"autosave_dir"`
}
