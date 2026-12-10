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
	"os/exec"
	"strings"
	"sync"
	"time"

	"auth/internal/tooling"
)

// defaultTimeout bounds a command that named none, so a hung process cannot hold
// a turn open forever.
const (
	defaultTimeout        = 2 * time.Minute
	progressFlushInterval = 150 * time.Millisecond
	maxProgressBytes      = 64 * 1024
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
	mu      sync.Mutex
	buf     bytes.Buffer
	command string
	env     *tooling.Env
	last    time.Time
}

func (w *streamingBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	now := time.Now()
	var snapshot string
	if w.env != nil && w.env.OnProgress != nil && (w.last.IsZero() || now.Sub(w.last) >= progressFlushInterval) {
		w.last = now
		raw := w.buf.Bytes()
		if len(raw) > maxProgressBytes {
			raw = raw[len(raw)-maxProgressBytes:]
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
	return n, err
}

func (w *streamingBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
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
		timeout = time.Duration(args.Timeout) * time.Millisecond
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// The shell comes from the agent's configuration; `sh` is the fallback when a
	// caller did not name one.
	interpreter := "sh"
	if env != nil && strings.TrimSpace(env.Shell) != "" {
		interpreter = strings.TrimSpace(env.Shell)
	}

	cmd := exec.CommandContext(runCtx, interpreter, "-c", args.Command)
	if env != nil && strings.TrimSpace(env.CWD) != "" {
		cmd.Dir = env.CWD
	}
	// A command started by a turn dies with the turn rather than outliving it.
	cmd.WaitDelay = 2 * time.Second
	tooling.AdaptCommand(cmd)

	outBuf := &streamingBuffer{command: args.Command, env: env}
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf

	err := cmd.Run()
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
