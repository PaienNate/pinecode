package redisbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

type memStore struct {
	mu    sync.Mutex
	items map[string]Connection
}

func newMemStore() *memStore {
	return &memStore{items: make(map[string]Connection)}
}

func (s *memStore) ListConnections(_ context.Context) ([]Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Connection, 0, len(s.items))
	for _, c := range s.items {
		out = append(out, c)
	}
	return out, nil
}

func (s *memStore) GetConnection(_ context.Context, id string) (Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.items[id]
	if !ok {
		return Connection{}, ErrNotFound
	}
	return c, nil
}

func (s *memStore) SaveConnection(_ context.Context, c Connection) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[c.ID] = c
	return nil
}

func (s *memStore) DeleteConnection(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return ErrNotFound
	}
	delete(s.items, id)
	return nil
}

func TestManagerCRUDAndHotSwapUI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var syncedSecrets []string

	mgr, err := NewManager(
		newMemStore(),
		WithPrefix("/redisui"),
		WithSecretSync(func(secrets []string) {
			syncedSecrets = append([]string(nil), secrets...)
		}),
	)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	created, err := mgr.Create(ctx, Connection{
		Name:     "Local Cache",
		Addr:     "127.0.0.1:6379",
		Password: "super-secret-password",
		DB:       2,
		AIPolicy: AIPolicyReadOnly,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !created.HasPassword || created.DB != 2 || created.AIPolicy != AIPolicyReadOnly {
		t.Fatalf("unexpected created view: %+v", created)
	}
	if len(syncedSecrets) != 1 || syncedSecrets[0] != "super-secret-password" {
		t.Fatalf("expected secret sync, got %v", syncedSecrets)
	}

	// Verify embedded redisui HTTP API immediately reflects the new connection.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/redisui/api/connections", nil)
	mgr.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /redisui/api/connections status=%d body=%s", rec.Code, rec.Body.String())
	}
	var uiConns []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uiConns); err != nil {
		t.Fatalf("unmarshal ui connections: %v", err)
	}
	if len(uiConns) != 1 || uiConns[0].ID != created.ID || uiConns[0].Name != "Local Cache" {
		t.Fatalf("unexpected ui connections: %+v", uiConns)
	}

	// Resolve by case-insensitive name.
	resolved, err := mgr.Resolve(ctx, "local cache")
	if err != nil || resolved.ID != created.ID {
		t.Fatalf("Resolve by name failed: conn=%+v err=%v", resolved, err)
	}

	// Delete removes from both store and hot-swapped UI handler.
	if err := mgr.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(syncedSecrets) != 0 {
		t.Fatalf("expected secrets cleared after delete, got %v", syncedSecrets)
	}
	rec2 := httptest.NewRecorder()
	mgr.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/redisui/api/connections", nil))
	if err := json.Unmarshal(rec2.Body.Bytes(), &uiConns); err != nil {
		t.Fatalf("unmarshal after delete: %v", err)
	}
	if len(uiConns) != 0 {
		t.Fatalf("expected 0 ui connections after delete, got %+v", uiConns)
	}
}
