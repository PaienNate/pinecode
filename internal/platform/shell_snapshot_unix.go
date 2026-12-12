//go:build !windows

package platform

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const snapshotCaptureTimeout = 5 * time.Second

// ShellSnapshotManager captures and caches a scrubbed login-shell environment
// snapshot once per session on Unix hosts so fast non-login shell invocations
// still inherit user PATH/toolchain exports (nvm, pyenv, cargo, go, direnv).
type ShellSnapshotManager struct {
	mu      sync.Mutex
	paths   map[string]string
	warming map[string]bool
}

// NewShellSnapshotManager creates an empty session snapshot manager.
func NewShellSnapshotManager() *ShellSnapshotManager {
	return &ShellSnapshotManager{
		paths:   make(map[string]string),
		warming: make(map[string]bool),
	}
}

// Warm asynchronously captures the login shell environment for sessionID if not
// already captured or in progress.
func (m *ShellSnapshotManager) Warm(ctx context.Context, sessionID, configuredShell, cwd string) {
	if m == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	shellBin := resolvePosixLoginShell(configuredShell)
	if shellBin == "" {
		return
	}

	m.mu.Lock()
	if _, ok := m.paths[sessionID]; ok || m.warming[sessionID] {
		m.mu.Unlock()
		return
	}
	m.warming[sessionID] = true
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.warming, sessionID)
			m.mu.Unlock()
		}()

		captureCtx, cancel := context.WithTimeout(ctx, snapshotCaptureTimeout)
		defer cancel()

		cmd := exec.CommandContext(captureCtx, shellBin, "-lc", "export -p") // #nosec G204 -- shell binary is resolved from user config or standard POSIX login shells
		if cwd != "" {
			cmd.Dir = cwd
		}
		cmd.Env = ScrubDangerousLoaderEnv(os.Environ())
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		if err := cmd.Run(); err != nil {
			return
		}
		scrubbed := scrubExportScript(stdout.String())
		if scrubbed == "" {
			return
		}

		safeID := sanitizeSnapshotID(sessionID)
		filePath := filepath.Join(os.TempDir(), "pinecode-shsnap-"+safeID+".sh")
		if err := os.WriteFile(filePath, []byte(scrubbed), 0o600); err != nil {
			return
		}

		m.mu.Lock()
		m.paths[sessionID] = filePath
		m.mu.Unlock()
	}()
}

// Path returns the ready snapshot script path for sessionID, or empty string if
// not yet available.
func (m *ShellSnapshotManager) Path(sessionID string) string {
	if m == nil || sessionID == "" {
		return ""
	}
	m.mu.Lock()
	p := m.paths[sessionID]
	m.mu.Unlock()
	if p == "" {
		return ""
	}
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// Cleanup deletes the snapshot file associated with sessionID.
func (m *ShellSnapshotManager) Cleanup(sessionID string) {
	if m == nil || sessionID == "" {
		return
	}
	m.mu.Lock()
	p := m.paths[sessionID]
	delete(m.paths, sessionID)
	delete(m.warming, sessionID)
	m.mu.Unlock()
	if p != "" {
		_ = os.Remove(p)
	}
}

// Close removes all cached snapshot files.
func (m *ShellSnapshotManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	all := make([]string, 0, len(m.paths))
	for _, p := range m.paths {
		all = append(all, p)
	}
	clear(m.paths)
	clear(m.warming)
	m.mu.Unlock()
	for _, p := range all {
		_ = os.Remove(p)
	}
}

func resolvePosixLoginShell(configured string) string {
	candidates := []string{strings.TrimSpace(configured), strings.TrimSpace(os.Getenv("SHELL")), "/bin/bash", "/bin/zsh", "/bin/sh"}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		base := strings.ToLower(filepath.Base(c))
		switch base {
		case "bash", "zsh", "sh", "dash", "ash":
			if p, err := exec.LookPath(c); err == nil {
				return p
			}
		}
	}
	return ""
}

var snapshotBlockedVars = map[string]bool{
	"_":                   true,
	"PWD":                 true,
	"OLDPWD":              true,
	"SHLVL":               true,
	"UID":                 true,
	"EUID":                true,
	"PPID":                true,
	"BASHOPTS":            true,
	"SHELLOPTS":           true,
	"PIPESTATUS":          true,
	"FUNCNAME":            true,
	"RANDOM":              true,
	"SECONDS":             true,
	"LINENO":              true,
	"GROUPS":              true,
	"HOSTNAME":            true,
	"HOSTTYPE":            true,
	"OSTYPE":              true,
	"MACHTYPE":            true,
	"EPOCHSECONDS":        true,
	"EPOCHREALTIME":       true,
	"BASH_VERSION":        true,
	"BASH_VERSINFO":       true,
	"ZSH_VERSION":         true,
	"IFS":                 true,
	"HTTP_PROXY":          true,
	"HTTPS_PROXY":         true,
	"ALL_PROXY":           true,
	"NO_PROXY":            true,
	"GIT_TERMINAL_PROMPT": true,
}

var snapshotSecretSubstrings = []string{
	"API_KEY", "APIKEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD",
	"CREDENTIAL", "PRIVATE_KEY", "SESSION_KEY", "ACCESS_KEY",
}

func scrubExportScript(raw string) string {
	var b strings.Builder
	scanner := bufio.NewScanner(strings.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "export ") && !strings.HasPrefix(line, "declare -x ") {
			continue
		}
		rest := strings.TrimPrefix(line, "export ")
		rest = strings.TrimPrefix(rest, "declare -x ")
		if strings.HasPrefix(rest, "-") {
			// Skip `declare -rx ...` or flags like `-n`.
			continue
		}
		name, _, hasEq := strings.Cut(rest, "=")
		name = strings.TrimSpace(name)
		if !hasEq || !isValidShellVarName(name) {
			continue
		}
		upper := strings.ToUpper(name)
		if snapshotBlockedVars[upper] || isDangerousLoaderVar(upper) {
			continue
		}
		if hasSecretMarker(upper) {
			continue
		}
		b.WriteString("export ")
		b.WriteString(rest)
		b.WriteByte('\n')
	}
	return b.String()
}

func isDangerousLoaderVar(upper string) bool {
	return strings.HasPrefix(upper, "LD_") ||
		strings.HasPrefix(upper, "DYLD_") ||
		upper == "BASH_ENV" ||
		upper == "ENV" ||
		upper == "ZDOTDIR" ||
		upper == "NODE_OPTIONS" ||
		upper == "PYTHONPATH" ||
		upper == "PYTHONSTARTUP"
}

func hasSecretMarker(upper string) bool {
	for _, marker := range snapshotSecretSubstrings {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

func isValidShellVarName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if i == 0 && (r >= '0' && r <= '9') {
			return false
		}
		isAlpha := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if !isAlpha && !isDigit && r != '_' {
			return false
		}
	}
	return true
}

func sanitizeSnapshotID(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "session"
	}
	return b.String()
}
