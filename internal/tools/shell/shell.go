// Package shell exposes command execution as a tool.
//
// Only the foreground case is ported: a turn waits for the command it ran and
// reads its output. Detached jobs and their reaping belong to a job manager this
// server does not have yet, and a half-ported version of it would leak processes
// nobody can list or stop.
package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"auth/internal/tooling"
)

// defaultTimeout bounds a command that named none, so a hung process cannot hold
// a turn open forever.
const defaultTimeout = 2 * time.Minute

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

	output, err := cmd.CombinedOutput()
	text := string(output)
	if runCtx.Err() == context.DeadlineExceeded {
		return text, fmt.Errorf("command timed out after %s", timeout)
	}
	if err != nil {
		// The exit status is part of the answer: the model needs to know the
		// command failed, and it can read the output to see why.
		if text == "" {
			return "", fmt.Errorf("%s", err.Error())
		}
		return text, fmt.Errorf("command failed: %w", err)
	}
	if strings.TrimSpace(text) == "" {
		return "(no output)", nil
	}

	return text, nil
}
