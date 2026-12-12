// Package jobs manages asynchronous shell execution, bounded output buffers,
// foreground-to-background promotion, and cross-platform process-tree cleanup.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"auth/internal/platform"
)

// TODO(pty): Future custom PTY support hooks in cleanly at ProcessRunner /
// ProcessHandle below. Register a PTYRunner (backed by ConPTY on Windows,
// ptmx on Unix, or a custom PTY backend) and dispatch on RunSpec.PTY without
// modifying Manager, auto-background promotion, inbox wakeup, or UI listing.

// RunSpec describes one command execution request passed to a ProcessRunner.
type RunSpec struct {
	Shell   platform.Shell
	Command string
	CWD     string
	Env     []string
	// PTY bool // TODO(pty): enable when a custom PTY runner is wired in.
}

// ProcessHandle represents a started child process group.
//
// TODO(pty): When interactive PTY sessions are added, define an optional
// extension interface (e.g. InteractiveHandle with WriteInput([]byte) error
// and Resize(cols, rows int) error) and type-assert on ProcessHandle rather
// than polluting the pure-pipe implementation.
type ProcessHandle interface {
	PID() int
	Wait() (exitCode int, err error)
	Terminate(grace time.Duration) error
	Close() error
}

// ProcessRunner starts a child process group whose combined output streams
// into out.
type ProcessRunner interface {
	Start(ctx context.Context, spec RunSpec, out io.Writer) (ProcessHandle, error)
}

// PipeRunner executes commands via standard stdout/stderr pipes using the host
// or portable shell detected by internal/platform.
type PipeRunner struct{}

// Start spawns the command in its own process group (and Windows job object on
// Windows) so Terminate reaches all grandchildren. The provided ctx is used
// only for startup checks; process termination is controlled explicitly through
// ProcessHandle.Terminate so a backgrounded job can outlive a turn context.
func (PipeRunner) Start(ctx context.Context, spec RunSpec, out io.Writer) (ProcessHandle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved := spec.Shell
	if strings.TrimSpace(resolved.Path) == "" {
		resolved = platform.ResolveShell("")
	}
	executable, args := resolved.Command(spec.Command)
	cmd := exec.Command(executable, args...) // #nosec G204 -- controlled shell command execution through resolved host/portable shell
	if strings.TrimSpace(spec.CWD) != "" {
		cmd.Dir = spec.CWD
	}
	baseEnv := spec.Env
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	cmd.Env = platform.ApplyShellEnv(ensurePipeEnv(baseEnv), resolved)
	cmd.Stdout = out
	cmd.Stderr = out
	platform.DetachProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start shell command: %w", err)
	}
	closeTree, _ := platform.KillTreeOnClose(cmd)

	return &pipeHandle{
		cmd:       cmd,
		pid:       cmd.Process.Pid,
		closeTree: closeTree,
	}, nil
}

type pipeHandle struct {
	cmd       *exec.Cmd
	pid       int
	closeTree func()

	waitOnce sync.Once
	exitCode int
	waitErr  error

	termMu sync.Mutex
}

func (h *pipeHandle) PID() int {
	return h.pid
}

func (h *pipeHandle) Wait() (int, error) {
	h.waitOnce.Do(func() {
		err := h.cmd.Wait()
		if h.closeTree != nil {
			h.closeTree()
		}
		if err == nil {
			h.exitCode = 0
			return
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			h.exitCode = exitErr.ExitCode()
			h.waitErr = err
			return
		}
		h.exitCode = -1
		h.waitErr = err
	})
	return h.exitCode, h.waitErr
}

func (h *pipeHandle) Terminate(grace time.Duration) error {
	h.termMu.Lock()
	defer h.termMu.Unlock()

	err := platform.TerminateProcessGroup(h.cmd, grace)
	if h.closeTree != nil {
		h.closeTree()
	}
	return err
}

func (h *pipeHandle) Close() error {
	if h.closeTree != nil {
		h.closeTree()
	}
	return nil
}

// ensurePipeEnv injects non-interactive/unbuffered defaults so Python, Git, and
// similar CLI tools flush promptly over pipes instead of buffering or hanging
// for a TTY prompt.
func ensurePipeEnv(env []string) []string {
	hasPythonUnbuf := false
	hasGitPrompt := false
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "PYTHONUNBUFFERED":
			hasPythonUnbuf = true
		case "GIT_TERMINAL_PROMPT":
			hasGitPrompt = true
		}
	}
	if hasPythonUnbuf && hasGitPrompt {
		return env
	}
	out := make([]string, len(env), len(env)+2)
	copy(out, env)
	if !hasPythonUnbuf {
		out = append(out, "PYTHONUNBUFFERED=1")
	}
	if !hasGitPrompt {
		out = append(out, "GIT_TERMINAL_PROMPT=0")
	}
	return out
}
