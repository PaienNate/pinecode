package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/xpty"

	"auth/internal/host/platform"
)

const (
	defaultPTYCols = 120
	defaultPTYRows = 32
)

// PTYRunner executes shell commands inside a real cross-platform pseudo-terminal
// (creack/pty on Unix, ConPTY on Windows) and returns an InteractiveHandle.
type PTYRunner struct{}

// Start spawns spec.Command attached to a PTY whose output streams into out.
func (PTYRunner) Start(ctx context.Context, spec RunSpec, out io.Writer) (ProcessHandle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved := spec.Shell
	if strings.TrimSpace(resolved.Path) == "" {
		resolved = platform.ResolveShell("")
	}
	cols := spec.Cols
	if cols <= 0 {
		cols = defaultPTYCols
	}
	rows := spec.Rows
	if rows <= 0 {
		rows = defaultPTYRows
	}

	ptyDev, err := xpty.NewPty(cols, rows)
	if err != nil {
		return nil, fmt.Errorf("create pty: %w", err)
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
	cmd.Env = platform.ApplyShellEnv(ensurePTYEnv(baseEnv), resolved)
	configurePTYCommand(cmd)

	if err := ptyDev.Start(cmd); err != nil {
		_ = ptyDev.Close()
		return nil, fmt.Errorf("start pty command: %w", err)
	}

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 32*1024)
		var dec utf8FallbackDecoder
		for {
			n, readErr := ptyDev.Read(buf)
			if n > 0 && out != nil {
				chunk := buf[:n]
				if runtime.GOOS == "windows" {
					chunk = dec.Decode(chunk)
				}
				if len(chunk) > 0 {
					_, _ = out.Write(chunk)
				}
			}
			if readErr != nil {
				if runtime.GOOS == "windows" && out != nil {
					if rest := dec.Flush(); len(rest) > 0 {
						_, _ = out.Write(rest)
					}
				}
				return
			}
		}
	}()

	return &ptyHandle{
		cmd:      cmd,
		pty:      ptyDev,
		pid:      pid,
		readDone: readDone,
	}, nil
}

type ptyHandle struct {
	cmd      *exec.Cmd
	pty      xpty.Pty
	pid      int
	readDone chan struct{}

	waitOnce sync.Once
	exitCode int
	waitErr  error

	ioMu   sync.Mutex
	termMu sync.Mutex
	closed bool
}

func (h *ptyHandle) PID() int {
	return h.pid
}

func (h *ptyHandle) Wait() (int, error) {
	h.waitOnce.Do(func() {
		err := xpty.WaitProcess(context.Background(), h.cmd)
		_ = h.Close()
		select {
		case <-h.readDone:
		case <-time.After(500 * time.Millisecond):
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

func (h *ptyHandle) Terminate(grace time.Duration) error {
	h.termMu.Lock()
	defer h.termMu.Unlock()

	err := platform.TerminateProcessGroup(h.cmd, grace)
	_ = h.Close()
	return err
}

func (h *ptyHandle) Close() error {
	h.ioMu.Lock()
	if h.closed {
		h.ioMu.Unlock()
		return nil
	}
	h.closed = true
	ptyDev := h.pty
	h.ioMu.Unlock()
	if ptyDev != nil {
		return ptyDev.Close()
	}
	return nil
}

func (h *ptyHandle) WriteInput(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	h.ioMu.Lock()
	defer h.ioMu.Unlock()
	if h.closed || h.pty == nil {
		return ErrJobNotRunning
	}
	_, err := h.pty.Write(data)
	return err
}

func (h *ptyHandle) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	if cols > 500 {
		cols = 500
	}
	if rows > 200 {
		rows = 200
	}
	h.ioMu.Lock()
	defer h.ioMu.Unlock()
	if h.closed || h.pty == nil {
		return ErrJobNotRunning
	}
	return h.pty.Resize(cols, rows)
}

func ensurePTYEnv(env []string) []string {
	hasTerm := false
	hasColorTerm := false
	hasPythonUnbuf := false
	hasLocale := false
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "TERM":
			hasTerm = true
		case "COLORTERM":
			hasColorTerm = true
		case "PYTHONUNBUFFERED":
			hasPythonUnbuf = true
		case "LANG", "LC_ALL":
			hasLocale = true
		}
	}
	out := make([]string, len(env), len(env)+4)
	copy(out, env)
	if !hasTerm {
		out = append(out, "TERM=xterm-256color")
	}
	if !hasColorTerm {
		out = append(out, "COLORTERM=truecolor")
	}
	if !hasPythonUnbuf {
		out = append(out, "PYTHONUNBUFFERED=1")
	}
	if !hasLocale {
		out = append(out, "LANG=C.UTF-8")
	}
	return out
}
