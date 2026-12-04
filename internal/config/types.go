// Package config holds the settings the agent runtime reads: providers, models,
// the agent's own defaults, and the pieces of the loader they need.
//
// It is deliberately small. What a reader edits lives in ./data/config.yaml and
// is modelled by internal/agentconfig; this package is what the provider and
// model plumbing needs to do its work.
package config

// Config is the root configuration struct.
type Config struct {
	// Paths is where the loader found things; empty when a caller built the
	// struct by hand.
	Paths Paths `yaml:"-"`

	Providers []ProviderConfig `yaml:"providers"`
	Models    []ModelEntry     `yaml:"models"`
	Agent     Agent            `yaml:"agent"`

	Compaction Compaction `yaml:"compaction"`
	Logger     Logger     `yaml:"logger"`
}
