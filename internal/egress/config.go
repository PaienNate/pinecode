// Package egress provides an opt-in, pure-Go loopback HTTP/CONNECT and SOCKS5
// egress policy proxy with live per-domain approval hooks and a zero-exposure
// credential broker.
//
// Child shells receive harmless opaque placeholders (PINE_BROKER_*) in their
// environment instead of real secrets. When outbound HTTP traffic passes
// through the loopback proxy, placeholders are replaced with real credentials
// only after verifying the destination host, HTTP method, and URL path.
package egress

import (
	"crypto/rand"
	"encoding/hex"
	"path"
	"strings"
)

// Decision is the outcome of evaluating a destination domain against policy.
type Decision string

const (
	DecisionAllow Decision = "allow"
	DecisionAsk   Decision = "ask"
	DecisionDeny  Decision = "deny"
)

// DomainRule assigns an egress policy decision to a domain pattern
// (exact match like "api.github.com" or wildcard like "*.github.com" or "*").
type DomainRule struct {
	Pattern string   `json:"pattern" mapstructure:"pattern" yaml:"pattern"`
	Effect  Decision `json:"effect"  mapstructure:"effect"  yaml:"effect"`
}

// CredentialRule binds a protected secret to an env var placeholder and the
// narrow destination scope where the proxy is allowed to substitute it.
type CredentialRule struct {
	Name           string   `json:"name"                     mapstructure:"name"           yaml:"name"`
	EnvName        string   `json:"envName"                  mapstructure:"envName"        yaml:"envName"`
	Secret         string   `json:"secret,omitempty"         mapstructure:"secret"         yaml:"secret,omitempty"`
	AllowedHosts   []string `json:"allowedHosts"             mapstructure:"allowedHosts"   yaml:"allowedHosts"`
	AllowedMethods []string `json:"allowedMethods,omitempty" mapstructure:"allowedMethods" yaml:"allowedMethods,omitempty"`
	AllowedPaths   []string `json:"allowedPaths,omitempty"   mapstructure:"allowedPaths"   yaml:"allowedPaths,omitempty"`
}

// Config configures the optional loopback egress proxy and credential broker.
// Disabled by default so first-run networking is never unexpectedly blocked.
type Config struct {
	Enabled       bool             `json:"enabled"       mapstructure:"enabled"       yaml:"enabled"`
	DefaultPolicy Decision         `json:"defaultPolicy" mapstructure:"defaultPolicy" yaml:"defaultPolicy"`
	DomainRules   []DomainRule     `json:"domainRules"   mapstructure:"domainRules"   yaml:"domainRules"`
	Credentials   []CredentialRule `json:"credentials"   mapstructure:"credentials"   yaml:"credentials"`
}

// DefaultConfig returns the safe disabled-by-default egress configuration.
func DefaultConfig() Config {
	return Config{
		Enabled:       false,
		DefaultPolicy: DecisionAllow,
	}
}

func normalizeDecision(d Decision, fallback Decision) Decision {
	switch strings.ToLower(strings.TrimSpace(string(d))) {
	case string(DecisionAllow):
		return DecisionAllow
	case string(DecisionAsk):
		return DecisionAsk
	case string(DecisionDeny):
		return DecisionDeny
	default:
		return fallback
	}
}

// EvaluateDomain returns the policy decision for host using last-match-wins
// semantics over cfg.DomainRules, falling back to cfg.DefaultPolicy.
func EvaluateDomain(cfg Config, host string) Decision {
	normalizedHost := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	fallback := normalizeDecision(cfg.DefaultPolicy, DecisionAllow)
	if normalizedHost == "" {
		return fallback
	}
	for i := len(cfg.DomainRules) - 1; i >= 0; i-- {
		rule := cfg.DomainRules[i]
		if matchHostPattern(normalizedHost, rule.Pattern) {
			return normalizeDecision(rule.Effect, fallback)
		}
	}
	return fallback
}

func matchHostPattern(host, pattern string) bool {
	p := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(pattern, ".")))
	if p == "" {
		return false
	}
	if p == "*" {
		return true
	}
	if strings.HasPrefix(p, "*.") {
		suffix := p[1:] // ".example.com"
		bare := p[2:]   // "example.com"
		return host == bare || strings.HasSuffix(host, suffix)
	}
	if strings.ContainsAny(p, "*?") {
		ok, err := path.Match(p, host)
		return err == nil && ok
	}
	return host == p
}

func newBrokerPlaceholder(envName string) string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	cleaned := sanitizeEnvToken(envName)
	return "PINE_BROKER_" + cleaned + "_" + hex.EncodeToString(raw[:])
}

func sanitizeEnvToken(name string) string {
	upper := strings.ToUpper(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range upper {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return "SECRET"
	}
	return res
}
