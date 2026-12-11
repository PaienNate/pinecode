package llm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// OpenCode Go / Console sign-in.
//
// Account sign-in uses Console's device flow. Service accounts may still use
// API keys. Both credentials use the same proxy-aware inference transport.

// opencodeAuthFile stores either a service account key or account tokens.
// Account metadata is used for organization headers and credential status.
// It names no gateway: as in the OpenCode client, the login belongs to the
// account and serves the Go and the Console gateway alike, and the row's
// api_base decides where a request goes (a file an earlier build wrote with
// "api_base" in it reads the same).
type opencodeAuthFile struct {
	APIKey       string `json:"api_key,omitempty"`
	ObtainedAt   string `json:"obtained_at"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresAt    int64  `json:"expires_at,omitempty"`
	OrgID        string `json:"org_id,omitempty"`
	OrgName      string `json:"org_name,omitempty"`
	Email        string `json:"email,omitempty"`
}

// opencodeAuthMu serializes credential file access process-wide, mirroring
// neuralDeepAuthMu.
var opencodeAuthMu sync.Mutex

// SaveOpenCodeAuth writes the credential file atomically: a temp file in the
// destination directory gets 0600 before content, then replaces the target via
// rename, so a crash never leaves a truncated credential and the key never
// exists on disk with looser permissions.
func SaveOpenCodeAuth(path, apiKey string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("opencode auth: credential path is empty")
	}
	if strings.TrimSpace(apiKey) == "" {
		return errors.New("opencode auth: refusing to store an empty key")
	}
	data, err := json.MarshalIndent(opencodeAuthFile{ //nolint:gosec // G117: this writes the credential file itself, private (0600)
		APIKey:     apiKey,
		ObtainedAt: time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	refresh := opencodeRefreshLock(path)
	refresh.Lock()
	defer refresh.Unlock()
	opencodeAuthMu.Lock()
	defer opencodeAuthMu.Unlock()
	return writePrivateFileAtomic(path, data)
}

func loadOpenCodeAuth(path string) (*opencodeAuthFile, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	opencodeAuthMu.Lock()
	defer opencodeAuthMu.Unlock()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f opencodeAuthFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("opencode auth: parse %s: %w", path, err)
	}
	return &f, nil
}

// LoadOpenCodeKey returns the stored key, or "" when no login exists.
func LoadOpenCodeKey(path string) (string, error) {
	f, err := loadOpenCodeAuth(path)
	if err != nil || f == nil {
		return "", err
	}
	return strings.TrimSpace(f.APIKey), nil
}

// RemoveOpenCodeAuth deletes the credential file; a missing file is fine.
func RemoveOpenCodeAuth(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("opencode auth: credential path is empty")
	}
	refresh := opencodeRefreshLock(path)
	refresh.Lock()
	defer refresh.Unlock()
	opencodeAuthMu.Lock()
	defer opencodeAuthMu.Unlock()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// OpenCodeAuthStatus reports the stored login without exposing the key.
type OpenCodeAuthStatus struct {
	Connected    bool
	Masked       string
	Account      bool
	Organization string
}

// InspectOpenCodeAuth reads the credential file into a display-safe status.
func InspectOpenCodeAuth(path string) (OpenCodeAuthStatus, error) {
	f, err := loadOpenCodeAuth(path)
	if err != nil {
		return OpenCodeAuthStatus{}, err
	}
	if f == nil || (strings.TrimSpace(f.APIKey) == "" && strings.TrimSpace(f.RefreshToken) == "") {
		return OpenCodeAuthStatus{}, nil
	}
	return OpenCodeAuthStatus{
		Connected:    true,
		Masked:       maskOpenCodeKey(f.APIKey),
		Account:      f.RefreshToken != "",
		Organization: f.OrgName,
	}, nil
}

// maskOpenCodeKey renders a short prefix and the last four characters without
// revealing the key. Short keys get the fixed mask only: with a window this
// wide a short key would leak most of its entropy.
func maskOpenCodeKey(key string) string {
	key = strings.TrimSpace(key)
	if len(key) < 20 {
		return "…"
	}
	return key[:5] + "…" + key[len(key)-4:]
}

var opencodeSecretRe = regexp.MustCompile(`(?i)opencode[_-]?[A-Za-z0-9_-]+`)

// RedactOpenCodeSecrets masks anything that looks like an OpenCode key in a
// message that may be logged or shown, so a pasted key never lands in a log.
func RedactOpenCodeSecrets(s string) string {
	return opencodeSecretRe.ReplaceAllString(s, "opencode-…")
}
