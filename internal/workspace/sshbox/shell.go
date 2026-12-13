package sshbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	shellHistoryCapBytes = 256 * 1024
	defaultShellCols     = 120
	defaultShellRows     = 32
)

// ShellSession wraps an interactive PTY shell opened over a pooled SSH client.
type ShellSession struct {
	id        string
	hostID    string
	hostName  string
	title     string
	createdAt int64

	pc      *pooledConn
	session *ssh.Session
	stdin   io.WriteCloser

	mu           sync.Mutex
	cols         int
	rows         int
	cwd          string
	status       ShellStatus
	exitCode     int
	history      [][]byte
	historyBytes int
	nextSubID    int
	subs         map[int]chan ShellEvent
	closeOnce    sync.Once
}

// OpenShell starts a new interactive PTY shell session on hostID. Multiple
// shells may be opened concurrently on the same host (multiplexed over one TCP
// connection).
func (m *Manager) OpenShell(ctx context.Context, hostID string, cols, rows int) (*ShellSession, error) {
	if cols <= 0 {
		cols = defaultShellCols
	}
	if rows <= 0 {
		rows = defaultShellRows
	}
	pc, host, err := m.acquireConn(ctx, hostID)
	if err != nil {
		return nil, err
	}
	sshSess, err := pc.client.NewSession()
	if err != nil {
		// Retry once on stale connection.
		m.dropConn(hostID, pc)
		pc, host, err = m.acquireConn(ctx, hostID)
		if err != nil {
			return nil, err
		}
		sshSess, err = pc.client.NewSession()
		if err != nil {
			return nil, err
		}
	}

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sshSess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = sshSess.Close()
		return nil, fmt.Errorf("request pty: %w", err)
	}
	stdin, err := sshSess.StdinPipe()
	if err != nil {
		_ = sshSess.Close()
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := sshSess.StdoutPipe()
	if err != nil {
		_ = sshSess.Close()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := sshSess.StderrPipe()
	if err != nil {
		_ = sshSess.Close()
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}
	if err := sshSess.Shell(); err != nil {
		_ = sshSess.Close()
		return nil, fmt.Errorf("start remote shell: %w", err)
	}

	title := host.Name
	if title == "" {
		title = fmt.Sprintf("%s@%s", host.Username, host.Host)
	}
	s := &ShellSession{
		id:        newID("sshs_"),
		hostID:    hostID,
		hostName:  host.Name,
		title:     title,
		createdAt: time.Now().UnixMilli(),
		pc:        pc,
		session:   sshSess,
		stdin:     stdin,
		cols:      cols,
		rows:      rows,
		status:    ShellRunning,
		subs:      make(map[int]chan ShellEvent),
	}

	m.mu.Lock()
	m.shells[s.id] = s
	m.mu.Unlock()

	go s.pumpReader(stdout)
	go s.pumpReader(stderr)
	go s.waitExit()

	return s, nil
}

// ListShells returns snapshots of all currently tracked SSH shell tabs.
func (m *Manager) ListShells() []ShellSnapshot {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	out := make([]ShellSnapshot, 0, len(m.shells))
	for _, s := range m.shells {
		out = append(out, s.Snapshot())
	}
	m.mu.RUnlock()
	return out
}

// GetShell looks up an active shell session by ID.
func (m *Manager) GetShell(shellID string) (*ShellSession, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.RLock()
	s, ok := m.shells[shellID]
	m.mu.RUnlock()
	return s, ok
}

// CloseShell closes and removes one shell tab from the manager.
func (m *Manager) CloseShell(shellID string) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	s, ok := m.shells[shellID]
	if ok {
		delete(m.shells, shellID)
	}
	m.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	return s.Close()
}

// HostID returns the host ID associated with this shell session.
func (s *ShellSession) HostID() string {
	return s.hostID
}

// Snapshot returns a thread-safe point-in-time snapshot of the shell.
func (s *ShellSession) Snapshot() ShellSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ShellSnapshot{
		ID:        s.id,
		HostID:    s.hostID,
		HostName:  s.hostName,
		Title:     s.title,
		Cols:      s.cols,
		Rows:      s.rows,
		CWD:       s.cwd,
		Status:    s.status,
		ExitCode:  s.exitCode,
		CreatedAt: s.createdAt,
	}
}

// Write sends user keystrokes to the remote PTY stdin.
func (s *ShellSession) Write(data []byte) (int, error) {
	s.mu.Lock()
	if s.status != ShellRunning {
		s.mu.Unlock()
		return 0, ErrShellClosed
	}
	stdin := s.stdin
	s.mu.Unlock()
	s.pc.touch()
	return stdin.Write(data)
}

// Resize updates the remote PTY window size.
func (s *ShellSession) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s.mu.Lock()
	if s.status != ShellRunning {
		s.mu.Unlock()
		return ErrShellClosed
	}
	s.cols = cols
	s.rows = rows
	sess := s.session
	s.mu.Unlock()
	s.pc.touch()
	return sess.WindowChange(rows, cols)
}

// Subscribe returns buffered history chunks and a live event channel.
func (s *ShellSession) Subscribe() (history [][]byte, events <-chan ShellEvent, unsub func()) {
	ch := make(chan ShellEvent, 256)
	s.mu.Lock()
	history = make([][]byte, len(s.history))
	for i, chunk := range s.history {
		copied := make([]byte, len(chunk))
		copy(copied, chunk)
		history[i] = copied
	}
	subID := s.nextSubID
	s.nextSubID++
	s.subs[subID] = ch
	s.mu.Unlock()

	return history, ch, func() {
		s.mu.Lock()
		if existing, ok := s.subs[subID]; ok {
			delete(s.subs, subID)
			close(existing)
		}
		s.mu.Unlock()
	}
}

// Close terminates the remote SSH shell session.
func (s *ShellSession) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.mu.Lock()
		if s.status == ShellRunning {
			s.status = ShellClosed
		}
		s.mu.Unlock()
		if s.stdin != nil {
			_ = s.stdin.Close()
		}
		if s.session != nil {
			err = s.session.Close()
		}
	})
	return err
}

func (s *ShellSession) pumpReader(r io.Reader) {
	buf := make([]byte, 16*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			s.pc.touch()
			s.appendAndBroadcast(chunk)
			if cwd := extractOSC7CWD(chunk); cwd != "" {
				s.updateCWD(cwd)
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *ShellSession) waitExit() {
	err := s.session.Wait()
	code := 0
	if err != nil {
		var exitErr *ssh.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitStatus()
		} else {
			code = -1
		}
	}
	s.mu.Lock()
	if s.status == ShellRunning {
		s.status = ShellExited
	}
	s.exitCode = code
	subs := make([]chan ShellEvent, 0, len(s.subs))
	for _, ch := range s.subs {
		subs = append(subs, ch)
	}
	s.mu.Unlock()

	ev := ShellEvent{Kind: EventExit, ExitCode: code}
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *ShellSession) appendAndBroadcast(chunk []byte) {
	s.mu.Lock()
	s.history = append(s.history, chunk)
	s.historyBytes += len(chunk)
	for s.historyBytes > shellHistoryCapBytes && len(s.history) > 1 {
		s.historyBytes -= len(s.history[0])
		s.history = s.history[1:]
	}
	subs := make([]chan ShellEvent, 0, len(s.subs))
	for _, ch := range s.subs {
		subs = append(subs, ch)
	}
	s.mu.Unlock()

	ev := ShellEvent{Kind: EventData, Data: chunk}
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *ShellSession) updateCWD(cwd string) {
	s.mu.Lock()
	if s.cwd == cwd {
		s.mu.Unlock()
		return
	}
	s.cwd = cwd
	subs := make([]chan ShellEvent, 0, len(s.subs))
	for _, ch := range s.subs {
		subs = append(subs, ch)
	}
	s.mu.Unlock()

	ev := ShellEvent{Kind: EventCWD, CWD: cwd}
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// extractOSC7CWD scans a PTY output chunk for an OSC 7 working-directory
// escape sequence (`\x1b]7;file://host/path\x07` or `\x1b\\`).
func extractOSC7CWD(chunk []byte) string {
	idx := bytes.LastIndex(chunk, []byte("\x1b]7;"))
	if idx < 0 {
		return ""
	}
	tail := chunk[idx+4:]
	end := bytes.IndexByte(tail, '\x07')
	if st := bytes.Index(tail, []byte("\x1b\\")); st >= 0 && (end < 0 || st < end) {
		end = st
	}
	if end <= 0 {
		return ""
	}
	raw := string(tail[:end])
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	decoded, err := url.PathUnescape(u.Path)
	if err != nil {
		return u.Path
	}
	return strings.TrimSpace(decoded)
}
