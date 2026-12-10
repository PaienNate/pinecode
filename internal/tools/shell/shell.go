// Package shell exposes command execution as a tool.
//
// Only the foreground case is ported: a turn waits for the command it ran and
// reads its output. Detached jobs and their reaping belong to a job manager this
// server does not have yet, and a half-ported version of it would leak processes
// nobody can list or stop.
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"auth/internal/platform"
	"auth/internal/tooling"
)

// defaultTimeout bounds a command that named none, so a hung process cannot hold
// a turn open forever. maxTimeout caps caller-provided timeout_ms so a model
// cannot stall a turn for hours or overflow time.Duration.
const (
	defaultTimeout        = 2 * time.Minute
	maxTimeout            = 10 * time.Minute
	maxTimeoutMS          = int(maxTimeout / time.Millisecond)
	progressFlushInterval = 150 * time.Millisecond
	maxProgressBytes      = 64 * 1024
	maxShellOutputBytes   = 4 * 1024 * 1024
)

type arguments struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout_ms"`
}

// ShellTool runs one command in the session's working directory.
func ShellTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "shell",
			Description: "Run a shell command in the session's working directory and return its combined output. " +
				"Use it for builds, tests, git and anything else the file tools cannot express. " +
				"State does not persist between calls: each call starts a new shell.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "The command to run, as a shell would read it.",
					},
					"timeout_ms": map[string]any{
						"type":        "integer",
						"description": "How long the command may run, in milliseconds. Defaults to two minutes.",
					},
				},
				"required": []any{"command"},
			},
		},
		RequiresPermission: true,
		Execute:            execute,
	}
}

type streamingBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	command   string
	env       *tooling.Env
	last      time.Time
	truncated bool
	closed    bool
}

func (w *streamingBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	total := len(p)
	remaining := maxShellOutputBytes - w.buf.Len()
	if remaining > 0 {
		if len(p) <= remaining {
			_, _ = w.buf.Write(p)
		} else {
			cut := remaining
			for cut > 0 && remaining-cut < utf8.UTFMax && !utf8.RuneStart(p[cut]) {
				cut--
			}
			_, _ = w.buf.Write(p[:cut])
			w.truncated = true
		}
	} else if len(p) > 0 {
		w.truncated = true
	}
	now := time.Now()
	var snapshot string
	if !w.closed && w.env != nil && w.env.OnProgress != nil && (w.last.IsZero() || now.Sub(w.last) >= progressFlushInterval) {
		w.last = now
		raw := w.buf.Bytes()
		if len(raw) > maxProgressBytes {
			start := len(raw) - maxProgressBytes
			for start < len(raw) && start-(len(raw)-maxProgressBytes) < utf8.UTFMax && !utf8.RuneStart(raw[start]) {
				start++
			}
			raw = raw[start:]
		}
		snapshot = string(raw)
	}
	w.mu.Unlock()

	if snapshot != "" {
		w.env.EmitProgress(map[string]any{
			"command": w.command,
			"output":  snapshot,
			"status":  "running",
		})
	}
	return total, nil
}

func (w *streamingBuffer) Close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

func (w *streamingBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.truncated {
		return w.buf.String()
	}
	return w.buf.String() + "\n\n[output truncated at 4 MiB limit]"
}

var shellSecretMarkers = []string{
	"API_KEY", "APIKEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD",
	"CREDENTIAL", "PRIVATE_KEY", "SESSION_KEY", "ACCESS_KEY",
}

func sanitizedShellEnv() []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+1)
	hasGitPrompt := false
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		secret := false
		for _, marker := range shellSecretMarkers {
			if strings.Contains(upper, marker) {
				secret = true
				break
			}
		}
		if secret {
			continue
		}
		if upper == "GIT_TERMINAL_PROMPT" {
			hasGitPrompt = true
		}
		out = append(out, entry)
	}
	if !hasGitPrompt {
		out = append(out, "GIT_TERMINAL_PROMPT=0")
	}
	return out
}

func shellCommand(configuredShell, command string) (string, []string) {
	if trimmed := strings.TrimSpace(configuredShell); trimmed != "" {
		base := strings.ToLower(strings.TrimSuffix(filepath.Base(trimmed), ".exe"))
		switch base {
		case "cmd":
			return trimmed, []string{"/c", command}
		case "pwsh", "powershell":
			return platform.Shell{Kind: platform.ShellKind(base), Path: trimmed}.Command(command)
		default:
			return trimmed, []string{"-c", command}
		}
	}
	return platform.CurrentShell().Command(command)
}

func execute(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	var args arguments
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("parse args: %w", err)
	}
	if strings.TrimSpace(args.Command) == "" {
		return "", errors.New("command is required")
	}

	timeout := defaultTimeout
	if args.Timeout > 0 {
		ms := args.Timeout
		if ms > maxTimeoutMS {
			ms = maxTimeoutMS
		}
		timeout = time.Duration(ms) * time.Millisecond
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// The shell comes from the agent's configuration; otherwise use the host's
	// detected shell so Windows cmd/PowerShell and Unix sh/bash all work.
	configuredShell := ""
	if env != nil {
		configuredShell = env.Shell
	}
	executable, cmdArgs := shellCommand(configuredShell, args.Command)
	cmd := exec.CommandContext(runCtx, executable, cmdArgs...)
	if env != nil && strings.TrimSpace(env.CWD) != "" {
		cmd.Dir = env.CWD
	}
	cmd.Env = sanitizedShellEnv()
	// A command started by a turn dies with the turn (including its child
	// process group) rather than outliving it.
	platform.DetachProcessGroup(cmd)
	cmd.Cancel = func() error {
		return platform.TerminateProcessGroup(cmd, 2*time.Second)
	}
	cmd.WaitDelay = 2 * time.Second
	tooling.AdaptCommand(cmd)

	outBuf := &streamingBuffer{command: args.Command, env: env}
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf

	err := cmd.Run()
	outBuf.Close()
	text := outBuf.String()
	env.SetDetail("command", args.Command)

	// User-cancelled run: report interrupted + notice so the UI splits output
	// from the cancellation notice cleanly instead of showing a generic failure.
	if ctx.Err() != nil {
		env.SetDetail("interrupted", true)
		env.SetDetail("notice", "command cancelled")
		env.SetDetail("status", "killed")
		return text, errors.New("command cancelled")
	}

	// Timeout: keep completed shell card with terminal output and timeout flag.
	if runCtx.Err() == context.DeadlineExceeded {
		env.SetDetail("status", "timeout")
		env.SetDetail("timeout", true)
		msg := fmt.Sprintf("[command timed out after %s]", timeout)
		if strings.TrimSpace(text) == "" {
			return msg, nil
		}
		return strings.TrimRight(text, "\n") + "\n\n" + msg, nil
	}

	// Non-zero exit: keep completed shell card with exit status metadata so the
	// UI renders full terminal output + exit code instead of replacing it with an ErrorCard.
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code := exitErr.ExitCode()
			env.SetDetail("status", "completed")
			env.SetDetail("exit", code)
			if strings.TrimSpace(text) == "" {
				return fmt.Sprintf("(no output; exited with code %d)", code), nil
			}
			return strings.TrimRight(text, "\n") + fmt.Sprintf("\n\n[exited with code %d]", code), nil
		}
		env.SetDetail("status", "failed")
		if text == "" {
			return "", fmt.Errorf("%s", err.Error())
		}
		return text, fmt.Errorf("command failed: %w", err)
	}

	env.SetDetail("status", "completed")
	env.SetDetail("exit", 0)
	if strings.TrimSpace(text) == "" {
		return "(no output)", nil
	}

	return text, nil
}
