package agentconfig

// PlanMode is the YAML plan_mode section.
type PlanMode struct {
	// Enabled starts new sessions on the Plan agent. Existing sessions switch
	// between Plan and Build through the agent picker or `/plan`.
	Enabled bool `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	// Model is the model the Plan agent uses, as "provider/model" with an
	// optional "#variant" suffix. Empty keeps the session's current model.
	Model string `yaml:"model" json:"model" mapstructure:"model"`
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
