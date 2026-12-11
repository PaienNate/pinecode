package config

import (
	"path/filepath"
	"strings"
)

// CodexAuthPath returns the managed OAuth credential path for one Codex provider.
func CodexAuthPath(home, providerName string) string {
	return providerAuthFile(home, providerName, "codex-auth.json")
}

// NeuralDeepAuthPath returns the managed hub credential path for one neuraldeep provider.
func NeuralDeepAuthPath(home, providerName string) string {
	return providerAuthFile(home, providerName, "neuraldeep-auth.json")
}

// OpenCodeAuthPath returns the managed credential path for one opencode provider.
func OpenCodeAuthPath(home, providerName string) string {
	return providerAuthFile(home, providerName, "opencode-auth.json")
}

// DevinAuthPath returns the managed session-token path for one devin provider.
func DevinAuthPath(home, providerName string) string {
	return providerAuthFile(home, providerName, "devin-auth.json")
}

// ProviderAuthPath resolves the managed credential path for a provider by its type.
func ProviderAuthPath(home, providerName, providerType string) string {
	switch strings.TrimSpace(providerType) {
	case "codex":
		return CodexAuthPath(home, providerName)
	case "neuraldeep":
		return NeuralDeepAuthPath(home, providerName)
	case "opencode":
		return OpenCodeAuthPath(home, providerName)
	case "devin":
		return DevinAuthPath(home, providerName)
	default:
		return ""
	}
}

func providerAuthFile(home, providerName, leaf string) string {
	home = strings.TrimSpace(home)
	providerName = strings.TrimSpace(providerName)
	if home == "" || !validProviderName.MatchString(providerName) {
		return ""
	}
	return filepath.Join(home, "providers", providerName, leaf)
}

// ProviderConfigAuthPath selects a managed credential without relying on a Kimi row name.
func ProviderConfigAuthPath(home string, p ProviderConfig) string {
	if p.Type == "kimi" {
		return KimiIdentityDir(home, p.KimiIdentity)
	}
	return ProviderAuthPath(home, p.Name, p.Type)
}
