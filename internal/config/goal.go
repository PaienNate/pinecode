package config

type Goal struct {
	Model        string `yaml:"model" json:"model"`
	MaxRounds    int    `yaml:"max_blocks" json:"max_blocks" mapstructure:"max_blocks"`
	MaxStalls    int    `yaml:"max_stalls" json:"max_stalls" mapstructure:"max_stalls"`
	DigestBudget int    `yaml:"digest_budget" json:"digest_budget" mapstructure:"digest_budget"`
	JudgeTimeout int    `yaml:"judge_timeout" json:"judge_timeout" mapstructure:"judge_timeout"`
	TokenBudget  int64  `yaml:"token_budget" json:"token_budget" mapstructure:"token_budget"`
	Verify       bool   `yaml:"verify" json:"verify"`
}

func (g Goal) Defaults() Goal {
	if g.MaxRounds <= 0 {
		g.MaxRounds = 8
	}
	if g.MaxStalls <= 0 {
		g.MaxStalls = 3
	}
	if g.DigestBudget <= 0 {
		g.DigestBudget = 24000
	}
	if g.JudgeTimeout <= 0 {
		g.JudgeTimeout = 90
	}
	return g
}
