package memorytool

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"auth/internal/core/memory"
)

type stubMemoryStore struct {
	mu    sync.RWMutex
	items map[string]memory.Item
}

func newStubMemoryStore() *stubMemoryStore {
	return &stubMemoryStore{items: map[string]memory.Item{}}
}

func (s *stubMemoryStore) ListItems(_ context.Context, f memory.ListFilter) ([]memory.Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]memory.Item, 0, len(s.items))
	for _, it := range s.items {
		if f.Tier != "" && it.Tier != f.Tier {
			continue
		}
		if f.ProjectID != "" && it.Scope == memory.ScopeProject && it.ProjectID != f.ProjectID {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

func (s *stubMemoryStore) GetItem(_ context.Context, id string) (*memory.Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	it, ok := s.items[id]
	if !ok {
		return nil, nil
	}
	cp := it
	return &cp, nil
}

func (s *stubMemoryStore) UpsertItem(_ context.Context, it memory.Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[it.ID] = it
	return nil
}

func (s *stubMemoryStore) DeleteItem(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
	return nil
}

func (s *stubMemoryStore) RecordHit(_ context.Context, id string, recalledAt int64, strength float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it, ok := s.items[id]; ok {
		it.RecallCount++
		it.LastRecalledAt = recalledAt
		it.Strength = strength
		s.items[id] = it
	}
	return nil
}

func (s *stubMemoryStore) ListProposals(_ context.Context, _ string, _ int) ([]memory.Proposal, error) {
	return nil, nil
}
func (s *stubMemoryStore) GetProposal(_ context.Context, _ string) (*memory.Proposal, error) {
	return nil, nil
}
func (s *stubMemoryStore) UpsertProposal(_ context.Context, _ memory.Proposal) error { return nil }
func (s *stubMemoryStore) ListRuns(_ context.Context, _ int) ([]memory.Run, error)   { return nil, nil }
func (s *stubMemoryStore) UpsertRun(_ context.Context, _ memory.Run) error           { return nil }
func (s *stubMemoryStore) LastSuccessfulRun(_ context.Context) (*memory.Run, error)  { return nil, nil }
func (s *stubMemoryStore) LastCursorAt(_ context.Context) (int64, error)             { return 0, nil }
func (s *stubMemoryStore) RecoverInterruptedRuns(_ context.Context, _ string, _ int64) (int64, error) {
	return 0, nil
}

func TestMCPServerLoopbackLifecycleAndChineseTools(t *testing.T) {
	t.Parallel()

	mgr := memory.NewManager(newStubMemoryStore(), memory.DefaultConfig)
	srv := NewMCPServer(mgr)
	if err := srv.Start(); err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	defer func() {
		cancel()
		select {
		case serveErr := <-done:
			if serveErr != nil && !strings.Contains(serveErr.Error(), "context canceled") {
				t.Errorf("mcp server exited with error: %v", serveErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("mcp server did not shut down in time")
		}
	}()

	endpoint, headers, ok := srv.Endpoint("proj_demo")
	if !ok || !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatalf("unexpected endpoint: ok=%v url=%q", ok, endpoint)
	}

	// 1. Unauthorized call must be rejected.
	unauthResp, err := http.Post(endpoint, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil {
		t.Fatalf("unauth post: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthorized, got %d", unauthResp.StatusCode)
	}

	callRPC := func(payload string) (int, http.Header, map[string]any) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatalf("new req: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do req: %v", err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, resp.Header, out
	}

	// 2. initialize
	code, hdr, initRes := callRPC(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if code != http.StatusOK || hdr.Get("Mcp-Session-Id") == "" {
		t.Fatalf("initialize failed: code=%d sid=%q body=%v", code, hdr.Get("Mcp-Session-Id"), initRes)
	}

	// 3. notification returns 202
	notifCode, _, _ := callRPC(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if notifCode != http.StatusAccepted {
		t.Fatalf("expected 202 for notification, got %d", notifCode)
	}

	// 4. tools/list returns 5 memory tools
	_, _, listRes := callRPC(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := listRes["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 5 {
		t.Fatalf("expected 5 memory MCP tools, got %d", len(tools))
	}

	// 5. tools/call memory_note (pinned Chinese project preference)
	_, _, noteRes := callRPC(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_note","arguments":{"title":"AGY 记忆联通","content":"在 agy ACP 会话里也统一使用中文回复并保持密钥脱敏。","scope":"project","kind":"preference","pin":true,"importance":0.9}}}`)
	noteContent := noteRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(noteContent, "已记录记忆") {
		t.Fatalf("unexpected memory_note result: %s", noteContent)
	}

	// 6. tools/call memory_search with 2-char Chinese query ("脱敏")
	_, _, searchRes := callRPC(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"脱敏"}}}`)
	searchText := searchRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(searchText, "AGY 记忆联通") {
		t.Fatalf("expected 2-char Chinese search hit, got: %s", searchText)
	}

	// 7. tools/call memory_core returns the pinned Core prompt block
	_, _, coreRes := callRPC(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"memory_core","arguments":{}}}`)
	coreText := coreRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(coreText, "<memory>") || !strings.Contains(coreText, "AGY 记忆联通") {
		t.Fatalf("expected core memory block, got: %s", coreText)
	}
}
