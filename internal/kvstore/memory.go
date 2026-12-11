package kvstore

import (
	"strconv"
	"sync"
	"time"
)

type memItem struct {
	data      []byte
	expiresAt time.Time // zero means no expiration
}

// MemoryStore is a thread-safe in-memory Store used for unit tests or when no
// persistent store is wired.
type MemoryStore struct {
	mu    sync.Mutex
	items map[string]memItem
	now   func() time.Time
}

// NewMemoryStore creates an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		items: make(map[string]memItem),
		now:   time.Now,
	}
}

func (m *MemoryStore) isExpired(item memItem, now time.Time) bool {
	return !item.expiresAt.IsZero() && !now.Before(item.expiresAt)
}

func (m *MemoryStore) Get(key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	item, ok := m.items[key]
	if !ok {
		return nil, false, nil
	}
	if m.isExpired(item, now) {
		delete(m.items, key)
		return nil, false, nil
	}
	return append([]byte(nil), item.data...), true, nil
}

func (m *MemoryStore) Set(key string, value []byte, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var exp time.Time
	if ttl > 0 {
		exp = m.now().Add(ttl)
	}
	m.items[key] = memItem{
		data:      append([]byte(nil), value...),
		expiresAt: exp,
	}
	return nil
}

func (m *MemoryStore) SetNX(key string, value []byte, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if existing, ok := m.items[key]; ok && !m.isExpired(existing, now) {
		return false, nil
	}
	var exp time.Time
	if ttl > 0 {
		exp = now.Add(ttl)
	}
	m.items[key] = memItem{
		data:      append([]byte(nil), value...),
		expiresAt: exp,
	}
	return true, nil
}

func (m *MemoryStore) Incr(key string, delta int, ttl time.Duration) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	cur := 0
	var exp time.Time
	if existing, ok := m.items[key]; ok && !m.isExpired(existing, now) {
		parsed, err := strconv.Atoi(string(existing.data))
		if err != nil {
			return 0, err
		}
		cur = parsed
		exp = existing.expiresAt
	}
	next := cur + delta
	if ttl > 0 {
		exp = now.Add(ttl)
	}
	m.items[key] = memItem{
		data:      []byte(strconv.Itoa(next)),
		expiresAt: exp,
	}
	return next, nil
}

func (m *MemoryStore) GetInt(key string) (int, bool, error) {
	raw, ok, err := m.Get(key)
	if err != nil || !ok {
		return 0, false, err
	}
	v, err := strconv.Atoi(string(raw))
	if err != nil {
		return 0, false, err
	}
	return v, true, nil
}

func (m *MemoryStore) Del(keys ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		delete(m.items, k)
	}
	return nil
}
