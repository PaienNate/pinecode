package balance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"auth/internal/host/kvstore"
	"auth/model"
	"auth/service/provider"
)

const (
	balanceCachePrefix = "balance:"
	balanceCacheTTL    = 10 * time.Minute
)

type persistedBalance struct {
	Identity string   `json:"identity"`
	Value    Snapshot `json:"value"`
}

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
	kv      kvstore.Store
	slots   chan struct{}
	now     func() time.Time
	query   func(context.Context, model.ProviderModel, provider.BalanceConfig) (Reading, error)
}

func NewManager() *Manager {
	c := newClient()
	return &Manager{entries: map[string]*cached{}, slots: make(chan struct{}, 4), now: time.Now, query: c.query}
}

// SetCacheStore attaches a persistent KV/TTL store so balance readings survive
// restarts and avoid redundant upstream balance probes.
func (m *Manager) SetCacheStore(store kvstore.Store) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.kv = store
	m.mu.Unlock()
}

func (m *Manager) loadPersisted(id string, hash [32]byte) (*cached, bool) {
	m.mu.Lock()
	store := m.kv
	m.mu.Unlock()
	if store == nil {
		return nil, false
	}
	raw, ok, err := store.Get(balanceCachePrefix + id)
	if err != nil || !ok {
		return nil, false
	}
	var saved persistedBalance
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, false
	}
	if saved.Identity != hex.EncodeToString(hash[:]) {
		return nil, false
	}
	return &cached{identity: hash, value: saved.Value}, true
}

func (m *Manager) savePersisted(id string, hash [32]byte, value Snapshot, ttl time.Duration) {
	m.mu.Lock()
	store := m.kv
	m.mu.Unlock()
	if store == nil {
		return
	}
	if ttl < balanceCacheTTL {
		ttl = balanceCacheTTL
	}
	raw, err := json.Marshal(persistedBalance{
		Identity: hex.EncodeToString(hash[:]),
		Value:    value,
	})
	if err != nil {
		return
	}
	_ = store.Set(balanceCachePrefix+id, raw, ttl)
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
	hash := identity(row)
	m.mu.Lock()
	e := m.entries[row.ID]
	if e != nil && e.identity == hash {
		s := copySnapshot(e.value, m.now())
		m.mu.Unlock()
		return s
	}
	m.mu.Unlock()

	if hydrated, ok := m.loadPersisted(row.ID, hash); ok {
		m.mu.Lock()
		if cur := m.entries[row.ID]; cur == nil || cur.identity != hash {
			m.entries[row.ID] = hydrated
			e = hydrated
		} else {
			e = cur
		}
		s := copySnapshot(e.value, m.now())
		m.mu.Unlock()
		return s
	}
	return init
}

func (m *Manager) Invalidate(id string) {
	m.mu.Lock()
	delete(m.entries, id)
	store := m.kv
	m.mu.Unlock()
	if store != nil {
		_ = store.Del(balanceCachePrefix + id)
	}
}

func (m *Manager) Refresh(ctx context.Context, row model.ProviderModel) Snapshot {
	init, cfg := initial(row)
	if init.State != "unqueried" {
		return init
	}
	hash := identity(row)
	m.mu.Lock()
	e := m.entries[row.ID]
	needHydrate := e == nil || e.identity != hash
	m.mu.Unlock()

	if needHydrate {
		if hydrated, ok := m.loadPersisted(row.ID, hash); ok {
			m.mu.Lock()
			if cur := m.entries[row.ID]; cur == nil || cur.identity != hash {
				m.entries[row.ID] = hydrated
			}
			m.mu.Unlock()
		}
	}

	m.mu.Lock()
	e = m.entries[row.ID]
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
	if m.entries[row.ID] != e {
		done := e.done
		e.done = nil
		m.mu.Unlock()
		close(done)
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
		snap := copySnapshot(e.value, now)
		hash := e.identity
		done := e.done
		m.mu.Unlock()
		m.savePersisted(row.ID, hash, snap, next.Sub(now))
		m.mu.Lock()
		if e.done == done {
			e.done = nil
		}
		m.mu.Unlock()
		close(done)
		return
	}
	code := "unavailable"
	var q *QueryError
	if errors.As(err, &q) {
		code = q.Code
		if q.RetryAfter > 0 {
			next = now.Add(q.RetryAfter)
			e.value.NextRefreshAt = &next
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
	snap := copySnapshot(e.value, now)
	hash := e.identity
	done := e.done
	m.mu.Unlock()
	m.savePersisted(row.ID, hash, snap, next.Sub(now))
	m.mu.Lock()
	if e.done == done {
		e.done = nil
	}
	m.mu.Unlock()
	close(done)
}
