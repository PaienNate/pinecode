package terminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"auth/internal/host/platform"
)

const (
	DefaultMaxSessions     = 24
	DefaultIdleTimeout     = 12 * time.Hour
	DefaultExitedRetention = 5 * time.Minute
	DefaultReapInterval    = 30 * time.Second
)

// Sentinel errors returned by Manager and Session operations.
var (
	ErrNotFound         = errors.New("terminal session not found")
	ErrSessionClosed    = errors.New("terminal session is closed")
	ErrCapacityExceeded = errors.New("terminal session capacity exceeded")
	ErrManagerClosed    = errors.New("terminal manager is shutting down")
)

// ManagerConfig configures a terminal Manager.
type ManagerConfig struct {
	MaxSessions     int
	IdleTimeout     time.Duration
	ExitedRetention time.Duration
	ReapInterval    time.Duration
	ScrollbackBytes int
	DefaultShell    func() string
	OnChange        func(Snapshot)
}

// CreateParams describes inputs for Manager.Create.
type CreateParams struct {
	Directory string
	Title     string
	Shell     string
	Cols      int
	Rows      int
	Env       []string
}

// Manager owns interactive PTY terminal sessions across projects and worktrees.
type Manager struct {
	cfg ManagerConfig

	mu       sync.Mutex
	closed   bool
	baseCtx  context.Context
	sessions map[string]*Session
}

// NewManager creates a terminal Manager with safe defaults.
func NewManager(cfg ManagerConfig) *Manager {
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = DefaultMaxSessions
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	if cfg.ExitedRetention <= 0 {
		cfg.ExitedRetention = DefaultExitedRetention
	}
	if cfg.ReapInterval <= 0 {
		cfg.ReapInterval = DefaultReapInterval
	}
	if cfg.ScrollbackBytes <= 0 {
		cfg.ScrollbackBytes = DefaultScrollbackBytes
	}
	return &Manager{
		cfg:      cfg,
		baseCtx:  context.Background(),
		sessions: make(map[string]*Session),
	}
}

// Serve runs the periodic idle/exited terminal reaper until ctx is cancelled,
// then shuts down every active PTY cleanly. It satisfies suture.Service.
func (m *Manager) Serve(ctx context.Context) error {
	m.mu.Lock()
	m.baseCtx = ctx
	m.mu.Unlock()

	ticker := time.NewTicker(m.cfg.ReapInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			m.Shutdown()
			return ctx.Err()
		case now := <-ticker.C:
			m.Reap(now)
		}
	}
}

// Shutdown closes all managed PTY terminal sessions.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closed = true
	all := make([]*Session, 0, len(m.sessions))
	for _, sess := range m.sessions {
		all = append(all, sess)
	}
	m.sessions = make(map[string]*Session)
	m.mu.Unlock()

	for _, sess := range all {
		_ = sess.Close()
	}
}

// Create spawns a new interactive PTY session in params.Directory.
func (m *Manager) Create(ctx context.Context, params CreateParams) (*Session, error) {
	dir := strings.TrimSpace(params.Directory)
	if dir == "" {
		return nil, errors.New("directory is required")
	}
	dir = filepath.Clean(dir)

	shellSpec := strings.TrimSpace(params.Shell)
	if shellSpec == "" && m.cfg.DefaultShell != nil {
		shellSpec = strings.TrimSpace(m.cfg.DefaultShell())
	}
	resolved := platform.ResolveShell(shellSpec)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrManagerClosed
	}
	running := 0
	for _, s := range m.sessions {
		if s.Snapshot().Status == StatusRunning {
			running++
		}
	}
	if running >= m.cfg.MaxSessions {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: max %d running terminals", ErrCapacityExceeded, m.cfg.MaxSessions)
	}
	baseCtx := m.baseCtx
	m.mu.Unlock()

	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	id := newTerminalID()
	sess := NewSession(StartOptions{
		ID:              id,
		Directory:       dir,
		Title:           params.Title,
		Shell:           resolved,
		Env:             params.Env,
		Cols:            params.Cols,
		Rows:            params.Rows,
		ScrollbackBytes: m.cfg.ScrollbackBytes,
		OnUpdate:        m.cfg.OnChange,
	})

	if err := sess.Start(baseCtx, resolved, params.Env); err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = sess.Close()
		return nil, ErrManagerClosed
	}
	m.sessions[id] = sess
	m.mu.Unlock()

	return sess, nil
}

// Get returns a terminal Session by ID.
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[id]
	return sess, ok
}

// List returns snapshots of managed terminals. If directory is non-empty, only
// terminals matching directory are returned (case-insensitive on Windows).
func (m *Manager) List(directory string) []Snapshot {
	directory = strings.TrimSpace(directory)
	if directory != "" {
		directory = filepath.Clean(directory)
	}

	m.mu.Lock()
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.mu.Unlock()

	out := make([]Snapshot, 0, len(all))
	for _, s := range all {
		snap := s.Snapshot()
		if directory != "" && !sameDir(snap.Directory, directory) {
			continue
		}
		out = append(out, snap)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// Rename updates a terminal's title.
func (m *Manager) Rename(id, title string) (Snapshot, error) {
	sess, ok := m.Get(id)
	if !ok {
		return Snapshot{}, ErrNotFound
	}
	return sess.Rename(title), nil
}

// Delete closes and removes a terminal session.
func (m *Manager) Delete(id string) (Snapshot, error) {
	m.mu.Lock()
	sess, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if !ok {
		return Snapshot{}, ErrNotFound
	}
	_ = sess.Close()
	snap := sess.Snapshot()
	if m.cfg.OnChange != nil {
		m.cfg.OnChange(snap)
	}
	return snap, nil
}

// Reap closes idle terminals and removes expired exited terminals.
func (m *Manager) Reap(now time.Time) int {
	m.mu.Lock()
	var toClose []*Session
	reaped := 0
	for id, sess := range m.sessions {
		snap := sess.Snapshot()
		switch snap.Status {
		case StatusRunning:
			if m.cfg.IdleTimeout > 0 && now.Sub(snap.LastActive) >= m.cfg.IdleTimeout {
				delete(m.sessions, id)
				toClose = append(toClose, sess)
				reaped++
			}
		case StatusExited, StatusClosed:
			if !snap.EndedAt.IsZero() && now.Sub(snap.EndedAt) >= m.cfg.ExitedRetention {
				delete(m.sessions, id)
				reaped++
			}
		case StatusStarting:
		}
	}
	m.mu.Unlock()

	for _, sess := range toClose {
		_ = sess.Close()
		if m.cfg.OnChange != nil {
			m.cfg.OnChange(sess.Snapshot())
		}
	}
	return reaped
}

func sameDir(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func newTerminalID() string {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("term_%d", time.Now().UnixNano())
	}
	return "term_" + hex.EncodeToString(raw[:])
}
