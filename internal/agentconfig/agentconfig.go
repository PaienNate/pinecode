// Package agentconfig is the agent half of the server's configuration.
//
// It lives in the same ./data/config.yaml as the web server's own settings, under
// one `agent:` section. Keeping the two apart means adding a `gateway:` or
// `plugins:` block later cannot collide with an agent key, and every key here is
// something the UI may show and change.
package agentconfig

import (
	"os"
	"path/filepath"
	"strings"

	"auth/internal/permission"
)

// Config is the `agent:` section.
type Config struct {
	// Shell selects the shell the shell tool runs commands with.
	Shell Shell `yaml:"shell" json:"shell"`

	// Model is the selection a new session starts with.
	Model Model `yaml:"model" json:"model"`

	// Permissions are the operator's rules. They are evaluated before anything
	// the reader approved, so a deny here cannot be clicked away.
	Permissions []Rule `yaml:"permissions" json:"permissions"`

	// Agents describes extra agents by name.
	Agents map[string]Agent `yaml:"agents" json:"agents"`

	// Skills and Instructions are extra roots, beyond the bundled and home ones.
	Skills       []string `yaml:"skills" json:"skills"`
	Instructions []string `yaml:"instructions" json:"instructions"`

	// Providers describes providers by name. Credentials do not belong here:
	// they live where the provider's login put them.
	Providers map[string]Provider `yaml:"providers" json:"providers"`

	Compaction   Compaction   `yaml:"compaction" json:"compaction"`
	Experimental Experimental `yaml:"experimental" json:"experimental"`
}

// Shell selects the shell a command runs in.
type Shell struct {
	// Command is the shell binary; empty uses the host default.
	Command string `yaml:"command" json:"command"`
}

// Model is a provider and model reference.
type Model struct {
	ProviderID string `yaml:"providerID" json:"providerID"`
	ID         string `yaml:"id" json:"id"`
	Variant    string `yaml:"variant,omitempty" json:"variant,omitempty"`
}

// Rule is one permission rule as written in the file.
type Rule struct {
	Action   string `yaml:"action" json:"action"`
	Resource string `yaml:"resource" json:"resource"`
	Effect   string `yaml:"effect" json:"effect"`
}

// Agent describes one agent.
type Agent struct {
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Model       string `yaml:"model,omitempty" json:"model,omitempty"`
	Prompt      string `yaml:"prompt,omitempty" json:"prompt,omitempty"`
}

// Provider describes one provider.
type Provider struct {
	Type    string `yaml:"type,omitempty" json:"type,omitempty"`
	BaseURL string `yaml:"baseURL,omitempty" json:"baseURL,omitempty"`
}

// Compaction bounds how much history a turn replays.
type Compaction struct {
	Auto  *bool `yaml:"auto,omitempty" json:"auto,omitempty"`
	Limit int   `yaml:"limit,omitempty" json:"limit,omitempty"`
}

// Experimental holds settings that are still settling.
type Experimental struct {
	// PermissionMode is ask, accept_edits or bypass. It replaces the separate
	// permission-mode.json file, which said the same thing beside the config.
	PermissionMode string `yaml:"permissionMode,omitempty" json:"permissionMode,omitempty"`

	// Unattended refuses a call that would ask instead of waiting for an answer
	// nobody is there to give.
	Unattended *bool `yaml:"unattended,omitempty" json:"unattended,omitempty"`
}

// Default is the configuration a fresh install starts from.
//
// Only what changes behaviour is set; an empty value means "the built-in
// behaviour", which keeps this file from pinning a default that later improves.
func Default() Config {
	automatic := true

	return Config{
		Compaction: Compaction{Auto: &automatic},
	}
}

// Ruleset converts the file's rules into the engine's vocabulary.
//
// An unknown effect is dropped rather than guessed: a typo must not silently
// allow an action the operator meant to deny.
func (c Config) Ruleset() permission.Ruleset {
	if len(c.Permissions) == 0 {
		return nil
	}

	out := make(permission.Ruleset, 0, len(c.Permissions))
	for _, rule := range c.Permissions {
		var effect permission.Effect
		switch strings.ToLower(strings.TrimSpace(rule.Effect)) {
		case "allow":
			effect = permission.Allow
		case "deny":
			effect = permission.Deny
		case "ask":
			effect = permission.Ask
		default:
			continue
		}
		if strings.TrimSpace(rule.Action) == "" {
			continue
		}

		resource := strings.TrimSpace(rule.Resource)
		if resource == "" {
			resource = "*"
		}

		out = append(out, permission.Rule{
			Action:   strings.TrimSpace(rule.Action),
			Resource: resource,
			Effect:   effect,
		})
	}

	return out
}

// PermissionMode returns the operator's mode, or ask.
func (c Config) PermissionMode() string {
	switch strings.ToLower(strings.TrimSpace(c.Experimental.PermissionMode)) {
	case "ask", "accept_edits", "bypass":
		return strings.ToLower(strings.TrimSpace(c.Experimental.PermissionMode))
	}

	return "ask"
}

// Home is the agent's state directory: sessions, skills, logs.
//
// PINECODE_HOME wins; CODDY_HOME is still read so an install that predates the
// rename keeps its sessions, and both fall back to ~/.pinecode.
func Home() string {
	for _, name := range []string{"PINECODE_HOME", "CODDY_HOME"} {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}

	if userHome, err := os.UserHomeDir(); err == nil {
		return filepath.Join(userHome, ".pinecode")
	}

	return ".pinecode"
}

// SkillRoots names the extra places a session looks for skills, after the
// bundled set and before the ones the config lists.
func (c Config) SkillRoots(cwd string) []string {
	roots := make([]string, 0, len(c.Skills)+2)
	roots = append(roots, filepath.Join(Home(), "skills"))
	if strings.TrimSpace(cwd) != "" {
		roots = append(roots, filepath.Join(cwd, ".pinecode", "skills"))
	}
	for _, extra := range c.Skills {
		if trimmed := strings.TrimSpace(extra); trimmed != "" {
			roots = append(roots, trimmed)
		}
	}

	return roots
}
