// Package shell exposes command execution and background job management tools.
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"auth/internal/host/platform"
	"auth/internal/workspace/jobs"
	"auth/internal/workspace/tooling"
)

// defaultTimeout bounds a command that named none in standalone foreground mode,
// so a hung process cannot hold a turn open forever. maxTimeout caps
// caller-provided timeout_ms / wait_ms so a model cannot stall a turn for hours
// or overflow time.Duration.
const (
	defaultTimeout        = 2 * time.Minute
	maxTimeout            = 10 * time.Minute
	maxTimeoutMS          = int(maxTimeout / time.Millisecond)
	progressFlushInterval = 150 * time.Millisecond
	maxProgressBytes      = 64 * 1024
	maxShellOutputBytes   = 4 * 1024 * 1024
)

type arguments struct {
	Command    string `json:"command"`
	Timeout    int    `json:"timeout_ms"`
	Background bool   `json:"background"`
	WaitMS     *int   `json:"wait_ms"`
	PTY        bool   `json:"pty"`
	Cols       int    `json:"cols"`
	Rows       int    `json:"rows"`
}

// ShellTool runs one command in the session's working directory.
func ShellTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "shell",
			Description: "Run a shell command in the session's working directory and return its combined output. " +
				"Use it for builds, tests, git, dev servers, and anything else the file tools cannot express. " +
				"State does not persist between calls: each call starts a new shell. " +
				"Commands that run longer than the foreground wait window (default 60s), or when background=true, " +
				"are automatically promoted to background jobs without interrupting them; inspect, send input to (when pty=true), or stop them with the job tool.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "The command to run, as a shell would read it.",
					},
					"timeout_ms": map[string]any{
						"type":        "integer",
						"description": "Optional hard kill timeout in milliseconds (max 600000). Omit for long-running background commands.",
					},
					"background": map[string]any{
						"type":        "boolean",
						"description": "Start the command immediately in the background and return its job_id without waiting. Use for dev servers, watchers, or long builds.",
					},
					"wait_ms": map[string]any{
						"type":        "integer",
						"description": "How long to wait in the foreground before auto-promoting to a background job, in milliseconds. Defaults to 60000; pass 0 to background immediately.",
					},
					"pty": map[string]any{
						"type":        "boolean",
						"description": "Run the command inside a real pseudo-terminal (PTY). Use for interactive CLIs, REPLs, prompts, or tools requiring a TTY. Combine with background=true and the job tool's input/resize actions for interactive workflows.",
					},
					"cols": map[string]any{
						"type":        "integer",
						"description": "Initial PTY width in columns (only used when pty=true, default 120).",
					},
					"rows": map[string]any{
						"type":        "integer",
						"description": "Initial PTY height in rows (only used when pty=true, default 32).",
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

func sanitizedShellEnv(extra ...string) []string {
	base := platform.ScrubDangerousLoaderEnv(os.Environ())
	overrideKeys := make(map[string]bool, len(extra))
	for _, entry := range extra {
		if name, _, ok := strings.Cut(entry, "="); ok && name != "" {
			overrideKeys[strings.ToUpper(name)] = true
		}
	}
	out := make([]string, 0, len(base)+len(extra)+1)
	hasGitPrompt := false
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		if overrideKeys[upper] {
			continue
		}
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
	out = append(out, extra...)
	if !hasGitPrompt && !overrideKeys["GIT_TERMINAL_PROMPT"] {
		out = append(out, "GIT_TERMINAL_PROMPT=0")
	}
	return out
}

func execute(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	var args arguments
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("parse args: %w", err)
	}
	if strings.TrimSpace(args.Command) == "" {
		return "", errors.New("command is required")
	}
	if err := interceptShellCommand(args.Command, env); err != nil {
		return "", err
	}

	// The shell comes from the agent's configuration; otherwise use the host's
	// detected shell so Windows cmd/PowerShell and Unix sh/bash all work.
	configuredShell := ""
	if env != nil {
		configuredShell = env.Shell
	}
	resolvedShell := platform.ResolveShell(configuredShell)

	if env != nil && env.Jobs != nil {
		return executeManaged(ctx, args, env, resolvedShell)
	}
	return executeStandalone(ctx, args, env, resolvedShell)
}

func executeManaged(ctx context.Context, args arguments, env *tooling.Env, resolvedShell platform.Shell) (string, error) {
	waitWindow := jobs.DefaultForegroundWait
	if args.Background {
		waitWindow = 0
	} else if args.WaitMS != nil {
		ms := *args.WaitMS
		if ms < 0 {
			ms = 0
		}
		if ms > maxTimeoutMS {
			ms = maxTimeoutMS
		}
		waitWindow = time.Duration(ms) * time.Millisecond
	}

	var hardTimeout time.Duration
	if args.Timeout > 0 {
		ms := args.Timeout
		if ms > maxTimeoutMS {
			ms = maxTimeoutMS
		}
		hardTimeout = time.Duration(ms) * time.Millisecond
		// If the caller explicitly asked for a short hard timeout without
		// requesting backgrounding, let the hard timeout fire in the foreground
		// instead of silently promoting to background first.
		if !args.Background && args.WaitMS == nil && hardTimeout < waitWindow {
			waitWindow = hardTimeout + 500*time.Millisecond
		}
	}

	var steerCh <-chan struct{}
	if env.SteerNotify != nil {
		steerCh = env.SteerNotify()
	}

	var onProgress func(string)
	if env.OnProgress != nil {
		onProgress = func(snapshot string) {
			env.EmitProgress(map[string]any{
				"command": args.Command,
				"output":  snapshot,
				"status":  "running",
			})
		}
	}

	execCommand := wrapCommandWithSnapshot(args.Command, env, resolvedShell)

	res, err := env.Jobs.RunOrBackground(ctx, jobs.RunOptions{
		SessionID:      env.SessionID,
		Shell:          resolvedShell,
		Command:        execCommand,
		CWD:            env.CWD,
		Env:            sanitizedShellEnv(env.ExtraShellEnv...),
		ForegroundWait: waitWindow,
		HardTimeout:    hardTimeout,
		Background:     args.Background,
		PTY:            args.PTY,
		Cols:           args.Cols,
		Rows:           args.Rows,
		SteerCh:        steerCh,
		OnProgress:     onProgress,
	})
	env.SetDetail("command", args.Command)
	if args.PTY {
		env.SetDetail("pty", true)
	}

	if err != nil {
		if res.Interrupted {
			env.SetDetail("interrupted", true)
			env.SetDetail("notice", "command cancelled")
			env.SetDetail("status", "killed")
			return res.Output, errors.New("command cancelled")
		}
		env.SetDetail("status", "failed")
		return res.Output, fmt.Errorf("command failed: %w", err)
	}

	if res.Backgrounded {
		env.SetDetail("jobID", res.Job.ID)
		env.SetDetail("shellID", res.Job.ID)
		env.SetDetail("background", true)
		env.SetDetail("backgroundReason", res.BackgroundReason)
		env.SetDetail("status", "running")
		return formatBackgroundNotice(res), nil
	}

	text := res.Output
	if res.Truncated {
		text += "\n\n[output truncated at 4 MiB limit]"
	}

	if res.TimedOut {
		env.SetDetail("status", "timeout")
		env.SetDetail("timeout", true)
		msg := fmt.Sprintf("[command timed out after %s]", hardTimeout)
		if strings.TrimSpace(text) == "" {
			return msg, nil
		}
		return strings.TrimRight(text, "\n") + "\n\n" + msg, nil
	}

	if res.Job.Status == jobs.StatusError {
		code := res.Job.ExitCode
		env.SetDetail("status", "completed")
		env.SetDetail("exit", code)
		if strings.TrimSpace(text) == "" {
			return fmt.Sprintf("(no output; exited with code %d)", code), nil
		}
		return strings.TrimRight(text, "\n") + fmt.Sprintf("\n\n[exited with code %d]", code), nil
	}

	env.SetDetail("status", "completed")
	env.SetDetail("exit", 0)
	if strings.TrimSpace(text) == "" {
		return "(no output)", nil
	}
	return text, nil
}

func formatBackgroundNotice(res jobs.RunResult) string {
	var b strings.Builder
	switch res.BackgroundReason {
	case "steer":
		fmt.Fprintf(&b, "Command moved to background because a new user message arrived (job_id: %s).\n", res.Job.ID)
	case "timeout":
		fmt.Fprintf(&b, "Command is still running after foreground wait window and was moved to background (job_id: %s).\n", res.Job.ID)
	default:
		fmt.Fprintf(&b, "Command started in background (job_id: %s).\n", res.Job.ID)
	}
	if res.Job.PTY {
		b.WriteString("PTY mode is enabled. Do not tight-loop polling; you will be notified automatically when it finishes, or use the `job` tool (`output`, `input`, `resize`, `stop`, `list`) to interact with or stop it.")
	} else {
		b.WriteString("Do not tight-loop polling; you will be notified automatically when it finishes, or use the `job` tool (`output`, `stop`, `list`) when you need to inspect or stop it.")
	}
	if trimmed := strings.TrimSpace(res.Output); trimmed != "" {
		b.WriteString("\n\nPartial output so far:\n")
		b.WriteString(strings.TrimRight(res.Output, "\n"))
	}
	return b.String()
}

func executeStandalone(ctx context.Context, args arguments, env *tooling.Env, resolvedShell platform.Shell) (string, error) {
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

	execCommand := wrapCommandWithSnapshot(args.Command, env, resolvedShell)
	executable, cmdArgs := resolvedShell.Command(execCommand)
	cmd := exec.CommandContext(runCtx, executable, cmdArgs...) // #nosec G204 -- controlled shell command execution through resolved host/portable shell
	var extraEnv []string
	if env != nil {
		if strings.TrimSpace(env.CWD) != "" {
			cmd.Dir = env.CWD
		}
		extraEnv = env.ExtraShellEnv
	}
	cmd.Env = platform.ApplyShellEnv(sanitizedShellEnv(extraEnv...), resolvedShell)
	// A command started by a turn dies with the turn (including its child
	// process group) rather than outliving it.
	platform.DetachProcessGroup(cmd)
	cmd.Cancel = func() error {
		return platform.TerminateProcessGroup(cmd, 2*time.Second)
	}
	cmd.WaitDelay = 2 * time.Second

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

func wrapCommandWithSnapshot(command string, env *tooling.Env, resolvedShell platform.Shell) string {
	if env == nil || strings.TrimSpace(env.ShellSnapshotPath) == "" {
		return command
	}
	switch resolvedShell.Kind {
	case platform.ShellBash, platform.ShellZsh, platform.ShellSh:
	default:
		return command
	}
	quoted := "'" + strings.ReplaceAll(env.ShellSnapshotPath, "'", `'\''`) + "'"
	return ". " + quoted + " 2>/dev/null || true; " + command
}
