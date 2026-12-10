package llm

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"auth/internal/platform"
)

const (
	acpMaxLiveTerminals           = 16
	acpMaxUnreleasedTerminals     = 64
	acpMaxRetainedTerminals       = 32
	acpMaxRetainedOutputBytes     = 16 << 20 // 16 MiB total across terminals
	acpDefaultTerminalOutputLimit = 4 << 20  // 4 MiB default per terminal
	acpMaxTerminalOutputLimit     = 8 << 20  // 8 MiB hard cap per terminal
	acpTerminalKillGrace          = 3 * time.Second
)

// acpTerminalBuffer is a head-truncating byte buffer that complies with ACP
// terminal outputByteLimit semantics (trims oldest bytes on overflow and aligns
// reads to a UTF-8 character boundary).
type acpTerminalBuffer struct {
	mu        sync.Mutex
	buf       []byte
	limit     int
	truncated bool
}

func newACPTerminalBuffer(limit int) *acpTerminalBuffer {
	if limit <= 0 {
		limit = acpDefaultTerminalOutputLimit
	}
	if limit > acpMaxTerminalOutputLimit {
		limit = acpMaxTerminalOutputLimit
	}
	return &acpTerminalBuffer{limit: limit}
}

func (b *acpTerminalBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) >= b.limit {
		b.buf = append(b.buf[:0], p[len(p)-b.limit:]...)
		b.truncated = true
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.limit; over > 0 {
		copy(b.buf, b.buf[over:])
		b.buf = b.buf[:b.limit]
		b.truncated = true
	}
	return len(p), nil
}

func (b *acpTerminalBuffer) trimStart(n int) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 || len(b.buf) == 0 {
		return 0
	}
	if n >= len(b.buf) {
		dropped := len(b.buf)
		b.buf = nil
		b.truncated = true
		return dropped
	}
	copy(b.buf, b.buf[n:])
	b.buf = b.buf[:len(b.buf)-n]
	b.truncated = true
	return n
}

func (b *acpTerminalBuffer) size() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.buf)
}

func (b *acpTerminalBuffer) snapshot() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data := b.buf
	if b.truncated {
		// Advance past any leading UTF-8 continuation bytes (10xxxxxx).
		start := 0
		for start < len(data) && (data[start]&0xC0) == 0x80 {
			start++
		}
		data = data[start:]
	}
	return string(data), b.truncated
}

type acpManagedTerminal struct {
	id         string
	sessionID  string
	cmd        *exec.Cmd
	closeJob   func()
	buf        *acpTerminalBuffer
	exitDone   chan struct{}
	mu         sync.Mutex
	exitStatus *acpTerminalExitStatus
	released   bool
	releasedAt int64
}

func (t *acpManagedTerminal) isExited() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exitStatus != nil
}

func (t *acpManagedTerminal) status() *acpTerminalExitStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exitStatus == nil {
		return nil
	}
	cp := *t.exitStatus
	return &cp
}

func (t *acpManagedTerminal) terminate() {
	if t.cmd != nil && t.cmd.Process != nil {
		_ = platform.TerminateProcessGroup(t.cmd, acpTerminalKillGrace)
	}
	if t.closeJob != nil {
		t.closeJob()
	}
}

// acpClientTerminals manages ACP client-side terminals (`terminal/*`).
type acpClientTerminals struct {
	mu        sync.Mutex
	terminals map[string]*acpManagedTerminal
	order     []string
	nextSeq   atomic.Uint64
}

func newACPClientTerminals() *acpClientTerminals {
	return &acpClientTerminals{
		terminals: map[string]*acpManagedTerminal{},
	}
}

func (m *acpClientTerminals) create(
	req acpCreateTerminalRequest,
	defaultCWD string,
	baseEnv []string,
) (acpCreateTerminalResponse, *acpsdk.RequestError) {
	command := strings.TrimSpace(req.Command)
	if command == "" {
		return acpCreateTerminalResponse{}, acpsdk.NewInvalidParams(map[string]any{"error": "command is required"})
	}
	if strings.TrimSpace(req.SessionID) == "" {
		return acpCreateTerminalResponse{}, acpsdk.NewInvalidParams(map[string]any{"error": "sessionId is required"})
	}

	m.mu.Lock()
	liveCount, unreleasedCount := 0, 0
	for _, t := range m.terminals {
		t.mu.Lock()
		rel := t.released
		exited := t.exitStatus != nil
		t.mu.Unlock()
		if !rel {
			unreleasedCount++
			if !exited {
				liveCount++
			}
		}
	}
	m.mu.Unlock()

	if unreleasedCount >= acpMaxUnreleasedTerminals {
		return acpCreateTerminalResponse{}, acpsdk.NewInternalError(map[string]any{
			"error": fmt.Sprintf("ACP terminal/create exceeded the limit of %d unreleased terminals", acpMaxUnreleasedTerminals),
		})
	}
	if liveCount >= acpMaxLiveTerminals {
		return acpCreateTerminalResponse{}, acpsdk.NewInternalError(map[string]any{
			"error": fmt.Sprintf("ACP terminal/create exceeded the limit of %d concurrent terminals", acpMaxLiveTerminals),
		})
	}

	cwd := strings.TrimSpace(defaultCWD)
	if req.CWD != nil && strings.TrimSpace(*req.CWD) != "" {
		cwd = strings.TrimSpace(*req.CWD)
	}
	overrides := make(map[string]string, len(req.Env))
	for _, ev := range req.Env {
		if ev.Name != "" {
			overrides[ev.Name] = ev.Value
		}
	}
	cmd := exec.Command(command, req.Args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	if len(baseEnv) > 0 || len(overrides) > 0 {
		cmd.Env = mergeEnv(baseEnv, overrides, nil)
	}
	platform.DetachProcessGroup(cmd)
	platform.AdaptCommand(cmd)

	limit := acpDefaultTerminalOutputLimit
	if req.OutputByteLimit != nil && *req.OutputByteLimit > 0 {
		limit = *req.OutputByteLimit
	}
	buf := newACPTerminalBuffer(limit)
	cmd.Stdout = buf
	cmd.Stderr = buf
	cmd.WaitDelay = acpTerminalKillGrace

	if err := cmd.Start(); err != nil {
		return acpCreateTerminalResponse{}, acpsdk.NewInternalError(map[string]any{
			"error": fmt.Sprintf("could not start terminal command %q: %v", command, err),
		})
	}
	closeJob, _ := platform.KillTreeOnClose(cmd)

	id := "pine-term-" + strconv.FormatUint(m.nextSeq.Add(1), 10)
	term := &acpManagedTerminal{
		id:        id,
		sessionID: req.SessionID,
		cmd:       cmd,
		closeJob:  closeJob,
		buf:       buf,
		exitDone:  make(chan struct{}),
	}

	m.mu.Lock()
	m.terminals[id] = term
	m.order = append(m.order, id)
	m.mu.Unlock()

	go func() {
		err := cmd.Wait()
		status := acpExitStatusFromError(err)
		term.mu.Lock()
		term.exitStatus = &status
		term.mu.Unlock()
		if term.closeJob != nil {
			term.closeJob()
		}
		close(term.exitDone)
		m.enforceMemoryBudget()
	}()

	return acpCreateTerminalResponse{TerminalID: id}, nil
}

func acpExitStatusFromError(err error) acpTerminalExitStatus {
	if err == nil {
		code := 0
		return acpTerminalExitStatus{ExitCode: &code}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			sig := ws.Signal().String()
			return acpTerminalExitStatus{Signal: &sig}
		}
		code := exitErr.ExitCode()
		return acpTerminalExitStatus{ExitCode: &code}
	}
	code := 1
	return acpTerminalExitStatus{ExitCode: &code}
}

func (m *acpClientTerminals) require(sessionID, terminalID, op string) (*acpManagedTerminal, *acpsdk.RequestError) {
	m.mu.Lock()
	term := m.terminals[terminalID]
	m.mu.Unlock()
	if term == nil || (sessionID != "" && term.sessionID != sessionID) {
		return nil, acpsdk.NewInvalidParams(map[string]any{
			"error": fmt.Sprintf("ACP %s received unknown terminal ID %q", op, terminalID),
		})
	}
	term.mu.Lock()
	rel := term.released
	term.mu.Unlock()
	if rel {
		return nil, acpsdk.NewInvalidParams(map[string]any{
			"error": fmt.Sprintf("ACP %s received released terminal ID %q", op, terminalID),
		})
	}
	return term, nil
}

func (m *acpClientTerminals) output(req acpTerminalRequest) (acpTerminalOutputResponse, *acpsdk.RequestError) {
	term, reqErr := m.require(req.SessionID, req.TerminalID, "terminal/output")
	if reqErr != nil {
		return acpTerminalOutputResponse{}, reqErr
	}
	out, truncated := term.buf.snapshot()
	return acpTerminalOutputResponse{
		Output:     out,
		Truncated:  truncated,
		ExitStatus: term.status(),
	}, nil
}

func (m *acpClientTerminals) waitForExit(ctx context.Context, req acpTerminalRequest) (acpTerminalExitStatus, *acpsdk.RequestError) {
	term, reqErr := m.require(req.SessionID, req.TerminalID, "terminal/wait_for_exit")
	if reqErr != nil {
		return acpTerminalExitStatus{}, reqErr
	}
	select {
	case <-term.exitDone:
		if st := term.status(); st != nil {
			return *st, nil
		}
		code := 0
		return acpTerminalExitStatus{ExitCode: &code}, nil
	case <-ctx.Done():
		return acpTerminalExitStatus{}, acpsdk.NewInternalError(map[string]any{"error": ctx.Err().Error()})
	}
}

func (m *acpClientTerminals) kill(req acpTerminalRequest) (acpEmptyResponse, *acpsdk.RequestError) {
	term, reqErr := m.require(req.SessionID, req.TerminalID, "terminal/kill")
	if reqErr != nil {
		return acpEmptyResponse{}, reqErr
	}
	if !term.isExited() {
		term.terminate()
	}
	return acpEmptyResponse{}, nil
}

func (m *acpClientTerminals) release(req acpTerminalRequest) (acpEmptyResponse, *acpsdk.RequestError) {
	term, reqErr := m.require(req.SessionID, req.TerminalID, "terminal/release")
	if reqErr != nil {
		return acpEmptyResponse{}, reqErr
	}
	term.mu.Lock()
	term.released = true
	term.releasedAt = time.Now().UnixNano()
	exited := term.exitStatus != nil
	term.mu.Unlock()
	if !exited {
		term.terminate()
	}
	m.pruneReleased()
	return acpEmptyResponse{}, nil
}

// readSnapshot returns buffered output for a terminal (even after release) so
// tool_call content blocks of type "terminal" can render their output.
func (m *acpClientTerminals) readSnapshot(sessionID, terminalID string) (string, bool) {
	m.mu.Lock()
	term := m.terminals[terminalID]
	m.mu.Unlock()
	if term == nil || (sessionID != "" && term.sessionID != sessionID) {
		return "", false
	}
	out, _ := term.buf.snapshot()
	return out, true
}

func (m *acpClientTerminals) releaseSession(sessionID string) {
	if sessionID == "" {
		return
	}
	m.mu.Lock()
	var victim []*acpManagedTerminal
	for id, t := range m.terminals {
		if t.sessionID == sessionID {
			victim = append(victim, t)
			delete(m.terminals, id)
		}
	}
	m.mu.Unlock()
	for _, t := range victim {
		if !t.isExited() {
			t.terminate()
		}
	}
}

func (m *acpClientTerminals) disposeAll() {
	m.mu.Lock()
	all := make([]*acpManagedTerminal, 0, len(m.terminals))
	for _, t := range m.terminals {
		all = append(all, t)
	}
	m.terminals = map[string]*acpManagedTerminal{}
	m.order = nil
	m.mu.Unlock()
	for _, t := range all {
		if !t.isExited() {
			t.terminate()
		}
	}
}

func (m *acpClientTerminals) enforceMemoryBudget() {
	m.mu.Lock()
	total := 0
	ordered := make([]*acpManagedTerminal, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.terminals[id]; ok {
			ordered = append(ordered, t)
			total += t.buf.size()
		}
	}
	m.mu.Unlock()
	excess := total - acpMaxRetainedOutputBytes
	if excess <= 0 {
		return
	}
	for _, t := range ordered {
		dropped := t.buf.trimStart(excess)
		excess -= dropped
		if excess <= 0 {
			return
		}
	}
}

func (m *acpClientTerminals) pruneReleased() {
	m.mu.Lock()
	defer m.mu.Unlock()
	var released []*acpManagedTerminal
	retainedBytes := 0
	for _, id := range m.order {
		t, ok := m.terminals[id]
		if !ok {
			continue
		}
		t.mu.Lock()
		rel := t.released
		t.mu.Unlock()
		if rel {
			released = append(released, t)
			retainedBytes += t.buf.size()
		}
	}
	for len(released) > acpMaxRetainedTerminals || retainedBytes > acpMaxRetainedOutputBytes {
		oldest := released[0]
		released = released[1:]
		retainedBytes -= oldest.buf.size()
		delete(m.terminals, oldest.id)
	}
	// Compact order slice.
	kept := m.order[:0]
	for _, id := range m.order {
		if _, ok := m.terminals[id]; ok {
			kept = append(kept, id)
		}
	}
	m.order = kept
}
