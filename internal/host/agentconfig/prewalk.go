package agentconfig

import "strings"

// Prewalk is the YAML prewalk section: a one-shot hand-off from the session's
// model to a cheaper one, at the moment planning is done and implementation
// starts. The context is inherited, so the cheap model does not re-derive what
// the expensive one already found.
//
// It is off by default. The reference implementation ships it off for the same
// reason: a hand-off is a bet that the remaining work is bounded, and a wrong
// hand-off costs more than a missed one.
type Prewalk struct {
	// Enabled arms a hand-off on every new session. Resuming a session does not
	// re-arm it: the log already says whether it was spent.
	Enabled bool `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	// From is the planning model for `/prewalk restart` and `auto: escalate`.
	// Empty falls back to the deployment's default model.
	From string `yaml:"from" json:"from" mapstructure:"from"`
	// Into is the hand-off target, a models[].model entry. Empty means unarmed,
	// so enabling without naming a target is not an error.
	Into string `yaml:"into" json:"into" mapstructure:"into"`
	// Auto decides per task whether to arm: off, suggest, on or escalate.
	// Suggest reports the decision and changes nothing, which is how a
	// deployment calibrates before turning it on.
	Auto string `yaml:"auto" json:"auto" mapstructure:"auto"`
	// AutoTarget is the hand-off target for auto-prewalk. Empty falls back to
	// Into; "@initial" returns to the model an escalate task started on.
	AutoTarget string `yaml:"auto_target" json:"auto_target" mapstructure:"auto_target"`
	// EscalateTimeoutMs bounds the judge wait before prompt setup under
	// escalate mode, in milliseconds.
	EscalateTimeoutMs int `yaml:"escalate_timeout_ms" json:"escalate_timeout_ms" mapstructure:"escalate_timeout_ms"`
	// Threshold is the probability a `prewalk` verdict needs under Auto. It is
	// only meaningful for a native judge, whose probabilities are calibrated; a
	// prompted judge has to be calibrated by hand through suggest.
	Threshold float64 `yaml:"threshold" json:"threshold" mapstructure:"threshold"`
	// JudgeTimeout bounds the whole judgment, in seconds.
	JudgeTimeout int `yaml:"judge_timeout" json:"judge_timeout" mapstructure:"judge_timeout"`
	// JudgeURL is the judgment backend's API root, without the route: the client
	// appends /v1/systemone. A judge is not a chat provider, so it names its own
	// host rather than borrowing a providers[] row.
	JudgeURL string `yaml:"judge_url" json:"judge_url" mapstructure:"judge_url"`
	// JudgeKey is the backend's bearer credential.
	JudgeKey string `yaml:"judge_key" json:"judge_key" mapstructure:"judge_key"`
	// JudgeModel is the wire model id the backend needs, when it needs one.
	JudgeModel string `yaml:"judge_model" json:"judge_model" mapstructure:"judge_model"`
}

// The Auto values. Anything else reads as off.
const (
	PrewalkAutoOff      = "off"
	PrewalkAutoSuggest  = "suggest"
	PrewalkAutoOn       = "on"
	PrewalkAutoEscalate = "escalate"

	// PrewalkInitialTarget returns an escalated task to the model and thinking
	// level it started on.
	PrewalkInitialTarget = "@initial"
)

// Defaults for the auto path.
const (
	// DefaultPrewalkThreshold comes from the reference implementation's judge
	// calibration. It is a starting point, not a measurement: run suggest first.
	DefaultPrewalkThreshold = 0.70
	// DefaultPrewalkJudgeTimeout is the whole judgment's budget, in seconds.
	DefaultPrewalkJudgeTimeout = 4
	// DefaultPrewalkEscalateTimeoutMs bounds the pre-setup judge wait in
	// escalate mode, in milliseconds.
	DefaultPrewalkEscalateTimeoutMs = 1000
)

// Defaults fills the auto path's unset values, so the rest of the code reads a
// number rather than deciding what a zero meant.
func (p Prewalk) Defaults() Prewalk {
	switch strings.TrimSpace(p.Auto) {
	case PrewalkAutoSuggest, PrewalkAutoOn, PrewalkAutoEscalate:
		p.Auto = strings.TrimSpace(p.Auto)
	default:
		p.Auto = PrewalkAutoOff
	}
	if p.Threshold <= 0 || p.Threshold > 1 {
		p.Threshold = DefaultPrewalkThreshold
	}
	if p.JudgeTimeout <= 0 {
		p.JudgeTimeout = DefaultPrewalkJudgeTimeout
	}
	if p.EscalateTimeoutMs <= 0 {
		p.EscalateTimeoutMs = DefaultPrewalkEscalateTimeoutMs
	}
	return p
}

// Arms reports whether the configured setting arms a new session. A target is
// required: arming with nowhere to go would only inject steering.
func (p Prewalk) Arms() bool {
	return p.Enabled && strings.TrimSpace(p.Into) != ""
}

// Classifies reports whether a new task should be judged.
func (p Prewalk) Classifies() bool {
	return p.Auto == PrewalkAutoSuggest || p.Auto == PrewalkAutoOn || p.Auto == PrewalkAutoEscalate
}

// EffectiveAutoTarget returns the target selector used by auto-prewalk.
func (p Prewalk) EffectiveAutoTarget() string {
	if target := strings.TrimSpace(p.AutoTarget); target != "" {
		return target
	}
	return strings.TrimSpace(p.Into)
}
