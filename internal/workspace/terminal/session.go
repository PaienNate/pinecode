// Package terminal provides cross-platform pure-Go PTY interactive terminal
// sessions backed by github.com/charmbracelet/x/xpty (creack/pty on Unix,
// ConPTY on Windows).
package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/text/encoding/simplifiedchinese"

	"auth/internal/host/platform"
)

// Status describes the lifecycle stage of an interactive PTY terminal.
type Status string

const (
	StatusStarting Status = "starting"
	StatusRunning  Status = "running"
	StatusExited   Status = "exited"
	StatusClosed   Status = "closed"

	DefaultCols            = 120
	DefaultRows            = 32
	DefaultScrollbackBytes = 512 * 1024
	subscriberChannelCap   = 64
	terminateGrace         = 2 * time.Second
)

// EventKind identifies a stream event broadcast to attached terminal clients.
type EventKind string

const (
	EventData  EventKind = "data"
	EventTitle EventKind = "title"
	EventExit  EventKind = "exit"
)

// Event is pushed to WebSocket subscribers attached to a Session.
type Event struct {
	Kind     EventKind
	Data     []byte
	Title    string
	ExitCode int
	Err      error
}

// Snapshot is an immutable API-safe view of a terminal Session.
type Snapshot struct {
	ID         string
	Directory  string
	CurrentCWD string
	Title      string
	Shell      string
	ShellPath  string
	Status     Status
	Cols       int
	Rows       int
	PID        int
	ExitCode   int
	CreatedAt  time.Time
	LastActive time.Time
	EndedAt    time.Time
}

// StartOptions configures a new interactive PTY Session.
type StartOptions struct {
	ID              string
	Directory       string
	Title           string
	Shell           platform.Shell
	Env             []string
	Cols            int
	Rows            int
	ScrollbackBytes int
	OnUpdate        func(Snapshot)
}

type subscriber struct {
	ch chan Event
}

// Session manages one live PTY shell process, its rolling scrollback buffer,
// and its active subscribers.
type Session struct {
	id              string
	directory       string
	shellName       string
	shellPath       string
	shellKind       platform.ShellKind
	scrollbackLimit int
	onUpdate        func(Snapshot)

	mu                 sync.Mutex
	title              string
	currentCWD         string
	status             Status
	cols               int
	rows               int
	pid                int
	exitCode           int
	createdAt          time.Time
	lastActive         time.Time
	endedAt            time.Time
	pty                xpty.Pty
	cmd                *exec.Cmd
	cancel             context.CancelFunc
	integrationCleanup func()
	closed             bool

	scrollMu       sync.Mutex
	scrollback     [][]byte
	scrollbackSize int

	subMu sync.RWMutex
	subs  map[*subscriber]struct{}

	done chan struct{}
}

// NewSession constructs a Session ready to be started.
func NewSession(opt StartOptions) *Session {
	cols := opt.Cols
	if cols <= 0 {
		cols = DefaultCols
	}
	rows := opt.Rows
	if rows <= 0 {
		rows = DefaultRows
	}
	limit := opt.ScrollbackBytes
	if limit <= 0 {
		limit = DefaultScrollbackBytes
	}
	shellName := filepath.Base(strings.TrimSpace(opt.Shell.Path))
	if shellName == "" || shellName == "." {
		shellName = string(opt.Shell.Kind)
	}
	title := strings.TrimSpace(opt.Title)
	if title == "" {
		title = shellName
		if title == "" {
			title = "Terminal"
		}
	}
	now := time.Now()
	return &Session{
		id:              opt.ID,
		directory:       opt.Directory,
		shellName:       shellName,
		shellPath:       opt.Shell.Path,
		shellKind:       opt.Shell.Kind,
		scrollbackLimit: limit,
		onUpdate:        opt.OnUpdate,
		title:           title,
		currentCWD:      opt.Directory,
		status:          StatusStarting,
		cols:            cols,
		rows:            rows,
		createdAt:       now,
		lastActive:      now,
		subs:            make(map[*subscriber]struct{}),
		done:            make(chan struct{}),
	}
}

// Start spawns the interactive shell inside a cross-platform PTY.
func (s *Session) Start(ctx context.Context, resolved platform.Shell, extraEnv []string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	cols, rows := s.cols, s.rows
	s.mu.Unlock()

	ptyDev, err := xpty.NewPty(cols, rows)
	if err != nil {
		return fmt.Errorf("create pty: %w", err)
	}

	baseEnv := os.Environ()
	exe, argv, integEnv, integCleanup := prepareShellIntegration(resolved, baseEnv)
	sessionCtx, cancel := context.WithCancel(ctx)
	cmd := exec.Command(exe, argv...) // #nosec G204 -- controlled interactive shell resolved via platform.ResolveShell
	if strings.TrimSpace(s.directory) != "" {
		cmd.Dir = s.directory
	}
	configurePTYCommand(cmd)

	env := make([]string, 0, len(baseEnv)+len(extraEnv)+len(integEnv)+3)
	env = append(env, baseEnv...)
	env = append(env, extraEnv...)
	env = append(env, integEnv...)
	env = ensureTerminalEnv(env)
	cmd.Env = platform.ApplyShellEnv(env, resolved)

	if err := ptyDev.Start(cmd); err != nil {
		if integCleanup != nil {
			integCleanup()
		}
		cancel()
		_ = ptyDev.Close()
		s.mu.Lock()
		s.status = StatusClosed
		s.endedAt = time.Now()
		s.closed = true
		s.mu.Unlock()
		close(s.done)
		return fmt.Errorf("start pty shell: %w", err)
	}

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}

	s.mu.Lock()
	s.pty = ptyDev
	s.cmd = cmd
	s.cancel = cancel
	s.integrationCleanup = integCleanup
	s.pid = pid
	s.status = StatusRunning
	s.lastActive = time.Now()
	snap := s.snapshotLocked()
	s.mu.Unlock()

	s.emitUpdate(snap)

	go s.readLoop(ptyDev)
	go s.waitLoop(sessionCtx, cmd, ptyDev)
	return nil
}

func interactiveShellArgv(sh platform.Shell) (string, []string) {
	switch sh.Kind {
	case platform.ShellBusyBox:
		return sh.Path, []string{"sh"}
	case platform.ShellPowerShell:
		return sh.Path, []string{"-NoLogo"}
	default:
		return sh.Path, nil
	}
}

func ensureTerminalEnv(env []string) []string {
	hasTerm := false
	hasColorTerm := false
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "TERM":
			hasTerm = true
		case "COLORTERM":
			hasColorTerm = true
		}
	}
	if !hasTerm {
		env = append(env, "TERM=xterm-256color")
	}
	if !hasColorTerm {
		env = append(env, "COLORTERM=truecolor")
	}
	return env
}

func (s *Session) readLoop(ptyDev xpty.Pty) {
	buf := make([]byte, 32*1024)
	for {
		n, err := ptyDev.Read(buf)
		if n > 0 {
			chunk := normalizeTerminalBytes(buf[:n])
			s.touch()
			if cwd, ok := parseOSCWorkingDir(chunk); ok {
				s.updateCurrentCWD(cwd)
			}
			s.appendScrollback(chunk)
			s.broadcast(Event{Kind: EventData, Data: chunk})
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) waitLoop(ctx context.Context, cmd *exec.Cmd, ptyDev xpty.Pty) {
	defer close(s.done)

	err := xpty.WaitProcess(ctx, cmd)
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	_ = ptyDev.Close()

	now := time.Now()
	s.mu.Lock()
	s.exitCode = exitCode
	if s.status != StatusClosed {
		s.status = StatusExited
	}
	if s.endedAt.IsZero() {
		s.endedAt = now
	}
	s.closed = true
	cancel := s.cancel
	integCleanup := s.integrationCleanup
	s.integrationCleanup = nil
	snap := s.snapshotLocked()
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if integCleanup != nil {
		integCleanup()
	}

	s.broadcast(Event{Kind: EventExit, ExitCode: exitCode, Err: err})
	s.closeSubscribers()
	s.emitUpdate(snap)
}

// Subscribe returns a snapshot copy of the buffered scrollback history, a live
// event channel, and an unsubscribe function.
func (s *Session) Subscribe() (history [][]byte, events <-chan Event, unsub func()) {
	sub := &subscriber{ch: make(chan Event, subscriberChannelCap)}

	s.subMu.Lock()
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if !closed {
		s.subs[sub] = struct{}{}
	} else {
		close(sub.ch)
	}
	s.subMu.Unlock()

	history = s.Scrollback()
	var once sync.Once
	unsub = func() {
		once.Do(func() {
			s.subMu.Lock()
			if _, ok := s.subs[sub]; ok {
				delete(s.subs, sub)
				close(sub.ch)
			}
			s.subMu.Unlock()
		})
	}
	return history, sub.ch, unsub
}

// Write sends raw terminal input bytes to the PTY.
func (s *Session) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	ptyDev := s.pty
	closed := s.closed
	s.mu.Unlock()
	if closed || ptyDev == nil {
		return 0, ErrSessionClosed
	}
	s.touch()
	return ptyDev.Write(data)
}

// Resize updates the PTY dimensions, nudging same-size Unix terminals so
// reconnecting shells repaint cleanly.
func (s *Session) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	if cols > 500 {
		cols = 500
	}
	if rows > 200 {
		rows = 200
	}

	s.mu.Lock()
	ptyDev := s.pty
	closed := s.closed
	curCols, curRows := s.cols, s.rows
	s.cols, s.rows = cols, rows
	s.lastActive = time.Now()
	s.mu.Unlock()

	if closed || ptyDev == nil {
		return nil
	}
	return resizePTY(ptyDev, runtime.GOOS, curCols, curRows, cols, rows)
}

// Rename updates the human-readable terminal title and notifies subscribers.
func (s *Session) Rename(title string) Snapshot {
	title = strings.TrimSpace(title)
	s.mu.Lock()
	if title != "" {
		s.title = title
	}
	snap := s.snapshotLocked()
	s.mu.Unlock()

	if title != "" {
		s.broadcast(Event{Kind: EventTitle, Title: title})
		s.emitUpdate(snap)
	}
	return snap
}

// Close terminates the PTY process group and waits briefly for cleanup.
func (s *Session) Close() error {
	s.mu.Lock()
	alreadyClosed := s.closed
	s.closed = true
	s.status = StatusClosed
	if s.endedAt.IsZero() {
		s.endedAt = time.Now()
	}
	cmd := s.cmd
	ptyDev := s.pty
	cancel := s.cancel
	s.mu.Unlock()

	if alreadyClosed {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	// Close the PTY master first so interactive shells (bash/zsh) receive SIGHUP
	// and EOF immediately instead of ignoring SIGTERM and stalling for terminateGrace.
	if ptyDev != nil {
		_ = ptyDev.Close()
	}
	exited := false
	select {
	case <-s.done:
		exited = true
	case <-time.After(150 * time.Millisecond):
	}
	if !exited && cmd != nil {
		_ = platform.TerminateProcessGroup(cmd, terminateGrace)
	}
	if !exited {
		select {
		case <-s.done:
		case <-time.After(terminateGrace + time.Second):
		}
	}
	return nil
}

// Done returns a channel closed once the underlying process has exited.
func (s *Session) Done() <-chan struct{} {
	return s.done
}

// Snapshot returns an immutable copy of the session metadata.
func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// Scrollback returns a copy of retained output chunks for replay on attach.
func (s *Session) Scrollback() [][]byte {
	s.scrollMu.Lock()
	defer s.scrollMu.Unlock()
	out := make([][]byte, len(s.scrollback))
	for i, chunk := range s.scrollback {
		cp := make([]byte, len(chunk))
		copy(cp, chunk)
		out[i] = cp
	}
	return out
}

func (s *Session) snapshotLocked() Snapshot {
	cwd := s.currentCWD
	if cwd == "" {
		cwd = s.directory
	}
	return Snapshot{
		ID:         s.id,
		Directory:  s.directory,
		CurrentCWD: cwd,
		Title:      s.title,
		Shell:      s.shellName,
		ShellPath:  s.shellPath,
		Status:     s.status,
		Cols:       s.cols,
		Rows:       s.rows,
		PID:        s.pid,
		ExitCode:   s.exitCode,
		CreatedAt:  s.createdAt,
		LastActive: s.lastActive,
		EndedAt:    s.endedAt,
	}
}

func (s *Session) updateCurrentCWD(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	s.mu.Lock()
	if s.currentCWD == cwd {
		s.mu.Unlock()
		return
	}
	s.currentCWD = cwd
	snap := s.snapshotLocked()
	s.mu.Unlock()
	s.emitUpdate(snap)
}

func (s *Session) touch() {
	s.mu.Lock()
	s.lastActive = time.Now()
	s.mu.Unlock()
}

func (s *Session) appendScrollback(chunk []byte) {
	if len(chunk) == 0 || s.scrollbackLimit <= 0 {
		return
	}
	cp := make([]byte, len(chunk))
	copy(cp, chunk)

	s.scrollMu.Lock()
	s.scrollback = append(s.scrollback, cp)
	s.scrollbackSize += len(cp)
	for s.scrollbackSize > s.scrollbackLimit && len(s.scrollback) > 0 {
		s.scrollbackSize -= len(s.scrollback[0])
		s.scrollback = s.scrollback[1:]
	}
	s.scrollMu.Unlock()
}

func (s *Session) broadcast(ev Event) {
	s.subMu.RLock()
	for sub := range s.subs {
		select {
		case sub.ch <- ev:
		default:
			// Drop oldest chunk for slow subscribers rather than stalling PTY reads.
			select {
			case <-sub.ch:
			default:
			}
			select {
			case sub.ch <- ev:
			default:
			}
		}
	}
	s.subMu.RUnlock()
}

func (s *Session) closeSubscribers() {
	s.subMu.Lock()
	for sub := range s.subs {
		delete(s.subs, sub)
		close(sub.ch)
	}
	s.subMu.Unlock()
}

func (s *Session) emitUpdate(snap Snapshot) {
	if s.onUpdate != nil {
		s.onUpdate(snap)
	}
}

// normalizeTerminalBytes returns a fresh copy of p. On Windows, if raw console
// output is not valid UTF-8 (e.g. GBK cmd.exe), it decodes GB18030 to UTF-8.
func normalizeTerminalBytes(p []byte) []byte {
	cp := make([]byte, len(p))
	copy(cp, p)
	if runtime.GOOS == "windows" && !utf8.Valid(cp) {
		if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(cp); err == nil {
			return decoded
		}
	}
	return cp
}
