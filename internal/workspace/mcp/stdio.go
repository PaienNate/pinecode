package mcp

import (
	"os"
	"os/exec"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"auth/internal/host/platform"
)

// stderrTailBytes is how much of a server's stderr is kept.
//
// A server that fails to start says why on stderr, and that sentence is the only
// useful thing it produces. The tail is bounded because a server that logs in a
// loop must not grow this process.
const stderrTailBytes = 1024

// stdioServer is one running server process.
//
// The SDK's CommandTransport already shuts a child down politely — close stdin,
// wait, SIGTERM, SIGKILL — but it signals the child alone. The child is put in
// its own process group here, so stopping it can reach whatever it spawned: an
// IDE's MCP server starts a whole JVM tree, and killing only the launcher leaves
// that tree running for the rest of the session.
type stdioServer struct {
	cmd       *exec.Cmd
	stderr    *tailBuffer
	closeJob  func()
	transport *sdk.CommandTransport
	once      sync.Once
}

// startStdio prepares the process and its transport, without starting it: the
// SDK's transport starts the command when it connects, which is where a start
// failure is reported with the server's own stderr.
func startStdio(declaration Declaration, dir string) (*stdioServer, error) {
	cmd := exec.Command(declaration.Command, declaration.Args...)

	// The workspace is the session's directory: an editor's MCP server needs it
	// to resolve relative paths, and it is what "the project" means to a reader.
	cmd.Dir = dir

	// The declared environment, on top of ours. A server inherits the process
	// environment because that is what an operator's own shell would give it,
	// and a declaration can override whatever it needs.
	cmd.Env = append(os.Environ(), declaration.EnvList()...)

	// A child that keeps its stderr open must not keep Wait from returning.
	cmd.WaitDelay = stdioTerminateGrace

	tail := &tailBuffer{limit: stderrTailBytes}
	cmd.Stderr = tail

	platform.DetachProcessGroup(cmd)

	return &stdioServer{
		cmd:      cmd,
		stderr:   tail,
		closeJob: func() {},
		transport: &sdk.CommandTransport{
			Command: cmd,
			// Shorter than the SDK's five seconds: a server that ignores a
			// closed stdin for five seconds per session would make every
			// teardown feel like a hang.
			TerminateDuration: stdioTerminateGrace,
		},
	}, nil
}

// attachJob binds a Windows job object after the transport has started cmd.
func (s *stdioServer) attachJob() {
	if s == nil || s.cmd == nil || s.cmd.Process == nil {
		return
	}
	if closeJob, err := platform.KillTreeOnClose(s.cmd); err == nil && closeJob != nil {
		s.closeJob = closeJob
	}
}

// stop ends the process and everything it started.
//
// It runs after the session is closed, and it is deliberately unconditional: the
// SDK's polite shutdown has already been attempted by then, so what is left is
// the process group it cannot see. Safe to call twice.
func (s *stdioServer) stop() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		// The whole group, so a launcher that spawned a runtime does not leave
		// it behind. An already-exited group is not an error.
		_ = platform.TerminateProcessGroup(s.cmd, stdioTerminateGrace)
		s.closeJob()
	})
}

// stderrText is what the server wrote to stderr, for an error message.
func (s *stdioServer) stderrText() string {
	if s == nil {
		return ""
	}
	return s.stderr.String()
}

// tailBuffer keeps the last limit bytes written to it.
//
// It is an io.Writer so it can be handed to exec.Cmd directly.
type tailBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

// Write keeps the newest bytes and reports the whole length, so the writer
// never sees a short write.
func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.buf = append(t.buf, p...)
	if len(t.buf) > t.limit {
		// Copy rather than reslice, so the discarded bytes are actually freed.
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.limit:]...)
	}
	return len(p), nil
}

// String returns the tail as text.
func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
