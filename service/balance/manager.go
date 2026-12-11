package balance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"auth/model"
	"auth/service/provider"
)

type Snapshot struct {
	State         string
	Reading       Reading
	LastSuccessAt *time.Time
	LastAttemptAt *time.Time
	NextRefreshAt *time.Time
	Error         string
}
type cached struct {
	identity [32]byte
	value    Snapshot
	done     chan struct{}
}
type Manager struct {
	mu      sync.Mutex
	entries map[string]*cached
	slots   chan struct{}
	now     func() time.Time
	query   func(context.Context, model.ProviderModel, provider.BalanceConfig) (Reading, error)
}

func NewManager() *Manager {
	c := newClient()
	return &Manager{entries: map[string]*cached{}, slots: make(chan struct{}, 4), now: time.Now, query: c.query}
}
func identity(row model.ProviderModel) [32]byte {
	data, _ := json.Marshal([]string{row.BalanceConfig, row.APIKey, row.APIKeyCommand, row.BalanceToken, row.ACPConfig, row.Proxy})
	return sha256.Sum256(data)
}
func initial(row model.ProviderModel) (Snapshot, provider.BalanceConfig) {
	cfg, err := provider.Balance(row)
	s := Snapshot{State: "unqueried", Reading: Reading{Entries: []Entry{}}}
	if err != nil {
		s.State = "error"
		s.Error = "invalid_config"
	} else if cfg.Adapter == "off" {
		s.State = "off"
	} else if !row.Enabled {
		s.State = "disabled"
	}
	return s, cfg
}
func copySnapshot(s Snapshot, now time.Time) Snapshot {
	s.Reading.Entries = append([]Entry{}, s.Reading.Entries...)
	s.Reading.Warnings = append([]string{}, s.Reading.Warnings...)
	if s.Error != "" && s.LastSuccessAt != nil && now.Sub(*s.LastSuccessAt) > 10*time.Minute {
		s.State = "error"
		s.Reading = Reading{Entries: []Entry{}}
	}
	return s
}
func (m *Manager) Snapshot(row model.ProviderModel) Snapshot {
	init, _ := initial(row)
	if init.State != "unqueried" {
		return init
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[row.ID]
	if e == nil || e.identity != identity(row) {
		return init
	}
	return copySnapshot(e.value, m.now())
}
func (m *Manager) Invalidate(id string) { m.mu.Lock(); delete(m.entries, id); m.mu.Unlock() }
func (m *Manager) Refresh(ctx context.Context, row model.ProviderModel) Snapshot {
	init, cfg := initial(row)
	if init.State != "unqueried" {
		return init
	}
	hash := identity(row)
	m.mu.Lock()
	e := m.entries[row.ID]
	if e == nil || e.identity != hash {
		e = &cached{identity: hash, value: init}
		m.entries[row.ID] = e
	}
	if e.done == nil && e.value.NextRefreshAt != nil && m.now().Before(*e.value.NextRefreshAt) {
		s := copySnapshot(e.value, m.now())
		m.mu.Unlock()
		return s
	}
	if e.done == nil {
		e.done = make(chan struct{})
		go m.fetch(row, cfg, e) //nolint:gosec // the refresh outlives the request that scheduled it by design
	}
	done := e.done
	m.mu.Unlock()
	select {
	case <-done:
		return m.Snapshot(row)
	case <-ctx.Done():
		return m.Snapshot(row)
	}
}
func (m *Manager) fetch(row model.ProviderModel, cfg provider.BalanceConfig, e *cached) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var reading Reading
	var err error
	select {
	case m.slots <- struct{}{}:
		reading, err = m.query(ctx, row, cfg)
		<-m.slots
	case <-ctx.Done():
		err = failure("unavailable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	defer func() { close(e.done); e.done = nil }()
	if m.entries[row.ID] != e {
		return
	}
	now := m.now()
	next := now.Add(15 * time.Second)
	e.value.LastAttemptAt = &now
	e.value.NextRefreshAt = &next
	if err == nil {
		e.value.State = "ready"
		e.value.Reading = reading
		e.value.LastSuccessAt = &now
		e.value.Error = ""
		return
	}
	code := "unavailable"
	var q *QueryError
	if errors.As(err, &q) {
		code = q.Code
		if q.RetryAfter > 0 {
			next = now.Add(q.RetryAfter)
		}
	}
	e.value.Error = code
	e.value.State = "error"
	if code == "unauthorized" || code == "invalid_config" || code == "invalid_response" || code == "no_windows" {
		e.value.Reading = Reading{Entries: []Entry{}}
		e.value.LastSuccessAt = nil
	} else if e.value.LastSuccessAt != nil && now.Sub(*e.value.LastSuccessAt) <= 10*time.Minute {
		e.value.State = "stale"
	} else {
		e.value.Reading = Reading{Entries: []Entry{}}
	}
}
