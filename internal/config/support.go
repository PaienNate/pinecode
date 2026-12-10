package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Permission modes. They are plain strings because they travel through the
// contract, the config file and the environment, and a caller may hand us one
// from any of those.
const (
	// PermModeAsk asks for approval before each shell command and each file write.
	PermModeAsk = "ask"
	// PermModeAcceptEdits approves file writes but still asks for shell commands.
	PermModeAcceptEdits = "accept_edits"
	// PermModeBypass skips every prompt; use only where the reader trusts the
	// commands a turn may run.
	PermModeBypass = "bypass"
)

// expandHome replaces a leading ~ with the user's home directory.
func expandHome(path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}

	return filepath.Join(home, path[1:])
}

// AtomicWriteFile replaces a file in one step: a reader sees either the old
// content or the new one, never a half-written file.
func AtomicWriteFile(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	base := filepath.Base(path)

	temp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer func() { _ = os.Remove(tempPath) }()

	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tempPath, perm); err != nil {
		return err
	}

	return os.Rename(tempPath, path)
}

// applyDefaults fills what a config file may leave out.
//
// The settings a reader edits live in ./data/config.yaml and are modelled by
// internal/agentconfig, so the only defaults left here are the ones the provider
// plumbing reads.
func applyDefaults(cfg *Config) {
	if cfg == nil {
		return
	}
	if cfg.Compaction.ThresholdPercent == 0 {
		cfg.Compaction.ThresholdPercent = CompactionDefaultThresholdPercent
	}
}

// validateSubconfigs checks the parts of the config this package models.
//
// Provider rows carry their own validation when they are resolved; an empty
// providers list is a valid configuration, not an error.
func validateSubconfigs(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	if len(cfg.Providers) > 0 || len(cfg.Models) > 0 || strings.TrimSpace(cfg.Agent.Model) != "" {
		if err := cfg.ValidateModelsProvidersAndAgent(); err != nil {
			return err
		}
	}
	return nil
}

// parseValidateYAMLBytes turns expanded YAML into the config this package
// models.
func parseValidateYAMLBytes(expanded string, paths Paths) (*Config, error) {
	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, err
	}
	cfg.Paths = paths
	applyDefaults(&cfg)

	if err := validateSubconfigs(&cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// The names the UCI writer keeps beside the config file.
const (
	backupFileName     = "config.yaml.bak"
	prevFileName       = "config.yaml.prev"
	credentialFileMode = fs.FileMode(0o600)
)

// BackupPath is where the last good config is kept.
func BackupPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), backupFileName)
}

// PrevConfigPath is the pre-commit snapshot of the config file.
func PrevConfigPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), prevFileName)
}

// WriteBackup keeps a copy of the config a caller is about to replace.
func WriteBackup(configPath string, data []byte) error {
	if strings.TrimSpace(configPath) == "" {
		return errors.New("config path is empty")
	}

	return AtomicWriteFile(BackupPath(configPath), data, credentialFileMode)
}

// AtomicWriteConfigYAML writes the config file in one step, owner-only.
func AtomicWriteConfigYAML(configPath string, yamlBytes []byte) error {
	if strings.TrimSpace(configPath) == "" {
		return errors.New("config path is empty")
	}

	return AtomicWriteFile(configPath, yamlBytes, credentialFileMode)
}

// LoadWithPaths reads the config file at paths.
//
// It is what the UCI writer calls after a commit, so the caller gets the config
// the file now describes rather than the one it held before.
func LoadWithPaths(paths Paths) (*Config, error) {
	raw, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		return nil, err
	}

	return parseValidateYAMLBytes(expandConfigBody(string(raw), paths), paths)
}

// SchemaURL is the hosted JSON Schema for config.yaml.
const SchemaURL = "https://coddy.dev/config.schema.json"

// schemaModelineMarker is the directive a YAML language server looks for in a
// comment.
const schemaModelineMarker = "yaml-language-server:"

// SchemaModeline is the comment a written config starts with, so an editor knows
// which schema describes the file.
func SchemaModeline() string {
	return "# " + schemaModelineMarker + " $schema=" + SchemaURL
}

// ensureSchemaModeline puts the schema comment in front of a written file.
func ensureSchemaModeline(yamlBytes []byte) []byte {
	if hasSchemaModeline(yamlBytes) {
		return yamlBytes
	}

	out := make([]byte, 0, len(yamlBytes)+len(SchemaModeline())+1)
	out = append(out, SchemaModeline()...)
	out = append(out, '\n')

	return append(out, yamlBytes...)
}

// hasSchemaModeline reports whether the file already carries the directive.
func hasSchemaModeline(yamlBytes []byte) bool {
	for _, line := range strings.Split(string(yamlBytes), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.Contains(trimmed, schemaModelineMarker) {
			return true
		}
	}

	return false
}
