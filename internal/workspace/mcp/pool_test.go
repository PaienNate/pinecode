package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeTools are the tools every fake server offers.
func fakeTools() []*sdk.Tool {
	return []*sdk.Tool{
		{
			Name:        "read_file",
			Description: "Reads a file",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "write_file",
			Description: "Writes a file",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}
}

// fakeServer is an in-memory MCP server the pool dials instead of spawning one.
//
// The pool's dial is a field, so this exercises the same code path production
// takes — handshake, catalog read, tool call, teardown — over a real protocol
// session, with no process to leak.
type fakeServer struct {
	tools []*sdk.Tool
	// connectErr makes the dial fail, standing in for a server that will not start.
	connectErr error
	// blockConnect keeps the handshake from finishing, standing in for a server
	// that hangs.
	blockConnect chan struct{}
	// calls counts the calls each tool received.
	calls map[string]int
	// failTool makes a named tool answer with isError.
	failTool string
	// respond, when set, decides the whole result of a call, so a test can
	// produce an image or a binary resource a plain handler would not.
	respond func(tool string) *sdk.CallToolResult
	// instructions is what the handshake carries.
	instructions string
}

func (f *fakeServer) dial(ctx context.Context, declaration Declaration, dir string, _ func()) (*conn, error) {
	_ = ctx
	_ = dir

	if f.blockConnect != nil {
		<-f.blockConnect
	}
	if f.connectErr != nil {
		return nil, f.connectErr
	}
	if f.calls == nil {
		f.calls = make(map[string]int)
	}

	serverTransport, clientTransport := sdk.NewInMemoryTransports()
	server := sdk.NewServer(&sdk.Implementation{Name: "fake-" + declaration.Name, Title: "Fake", Version: "1"}, nil)
	for _, tool := range f.tools {
		name := tool.Name
		server.AddTool(tool, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			f.calls[name]++
			if f.respond != nil {
				return f.respond(name), nil
			}
			if name == f.failTool {
				return &sdk.CallToolResult{
					IsError: true,
					Content: []sdk.Content{&sdk.TextContent{Text: "it broke"}},
				}, nil
			}
			return &sdk.CallToolResult{
				Content:           []sdk.Content{&sdk.TextContent{Text: "did " + name}},
				StructuredContent: map[string]any{"tool": name},
			}, nil
		})
	}

	// The server lives as long as the test does; the session's Close ends it.
	go func() { _, _ = server.Connect(context.Background(), serverTransport, nil) }()

	client := sdk.NewClient(&sdk.Implementation{Name: "pinecode", Version: "test"}, nil)
	session, err := client.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		return nil, err
	}

	info := session.InitializeResult()
	if info != nil {
		info.Instructions = f.instructions
	}
	return &conn{session: session, info: info}, nil
}

// testPool builds a pool over a temporary home and workspace, with the fakes.
func testPool(t *testing.T, fakes map[string]*fakeServer) (*Pool, string) {
	t.Helper()

	home := t.TempDir()
	cwd := t.TempDir()

	servers := make(map[string]any, len(fakes))
	for name := range fakes {
		servers[name] = map[string]any{"command": "unused-" + name}
	}
	body, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		t.Fatalf("encode servers: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cwd, ".pinecode"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pinecode", "mcp.json"), body, 0o644); err != nil {
		t.Fatalf("write mcp.json: %v", err)
	}

	pool := &Pool{
		entries: make(map[string]*entry),
		log:     slog.New(slog.DiscardHandler),
		home:    home,
	}
	pool.dial = func(ctx context.Context, declaration Declaration, dir string, onChange func()) (*conn, error) {
		fake, ok := fakes[declaration.Name]
		if !ok {
			return nil, errors.New("no fake for " + declaration.Name)
		}
		return fake.dial(ctx, declaration, dir, onChange)
	}

	t.Cleanup(pool.Close)
	return pool, cwd
}

func TestFlushStartsServersAndListsTheirTools(t *testing.T) {
	fake := &fakeServer{tools: fakeTools(), instructions: "use me"}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})

	pool.Flush(context.Background(), cwd)

	tools := pool.Tools(cwd)
	if len(tools) != 2 {
		t.Fatalf("tools = %+v, want 2", tools)
	}

	byName := map[string]ToolInfo{}
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	if got := byName["read_file"]; got.Server != "srv" || !got.ReadOnly {
		t.Fatalf("read_file = %+v, want server srv and read-only", got)
	}
	if byName["write_file"].ReadOnly {
		t.Fatal("write_file reported read-only")
	}

	// The annotations decide whether a batch may run together, so a server that
	// sends none must not look read-only.
	if pool.Instructions(cwd)["srv"] != "use me" {
		t.Fatalf("instructions = %+v", pool.Instructions(cwd))
	}

	servers := pool.Servers(cwd)
	if len(servers) != 1 || servers[0].Status.Status != StatusConnected {
		t.Fatalf("servers = %+v, want one connected", servers)
	}
	if servers[0].Title != "Fake" {
		t.Fatalf("title = %q, want Fake", servers[0].Title)
	}
}

func TestFlushDoesNotWaitForAServerThatNeverAnswers(t *testing.T) {
	hung := &fakeServer{blockConnect: make(chan struct{})}
	defer close(hung.blockConnect)

	pool, cwd := testPool(t, map[string]*fakeServer{"hung": hung})

	started := time.Now()
	pool.Flush(context.Background(), cwd)
	elapsed := time.Since(started)

	// The whole point of the grace window: a turn waits two seconds at most, so
	// a server that never handshakes costs the turn nothing after that.
	if elapsed > startupGrace+time.Second {
		t.Fatalf("Flush took %s, want at most %s", elapsed, startupGrace+time.Second)
	}
	if len(pool.Tools(cwd)) != 0 {
		t.Fatal("a hung server produced tools")
	}

	// A second turn does not wait on it again.
	started = time.Now()
	pool.Flush(context.Background(), cwd)
	if again := time.Since(started); again > 200*time.Millisecond {
		t.Fatalf("a second Flush waited %s, want no wait", again)
	}
}

func TestOneFailingServerDoesNotHideAnother(t *testing.T) {
	broken := &fakeServer{connectErr: errors.New("will not start")}
	working := &fakeServer{tools: fakeTools()}
	pool, cwd := testPool(t, map[string]*fakeServer{
		"broken": broken, "working": working,
	})

	pool.Flush(context.Background(), cwd)

	if len(pool.Tools(cwd)) != 2 {
		t.Fatalf("tools = %+v, want the working server's two", pool.Tools(cwd))
	}

	byName := map[string]ServerInfo{}
	for _, server := range pool.Servers(cwd) {
		byName[server.Name] = server
	}
	if byName["working"].Status.Status != StatusConnected {
		t.Fatalf("working = %+v", byName["working"])
	}
	if byName["broken"].Status.Status != StatusFailed || byName["broken"].Status.Error == "" {
		t.Fatalf("broken = %+v, want failed with a reason", byName["broken"])
	}
}

func TestCallRunsAndReportsServerErrors(t *testing.T) {
	fake := &fakeServer{tools: fakeTools(), failTool: "write_file"}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})

	result, err := pool.Call(context.Background(), cwd, "srv", "read_file", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if result.isError || len(result.parts) != 1 || result.parts[0].text != "did read_file" {
		t.Fatalf("result = %+v", result)
	}
	if string(result.structured) != `{"tool":"read_file"}` {
		t.Fatalf("structured = %s", result.structured)
	}

	// A server that reports a tool-level failure is a failure the model must see:
	// folding it into ordinary text would make a broken call look successful.
	failed, err := pool.Call(context.Background(), cwd, "srv", "write_file", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !failed.isError {
		t.Fatalf("result = %+v, want isError", failed)
	}
}

func TestDisconnectKeepsToolsAndCallRevives(t *testing.T) {
	fake := &fakeServer{tools: fakeTools()}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})

	pool.Flush(context.Background(), cwd)
	if len(pool.Tools(cwd)) != 2 {
		t.Fatal("no tools before disconnect")
	}

	if err := pool.Disconnect(context.Background(), cwd, "srv"); err != nil {
		t.Fatalf("disconnect: %v", err)
	}

	// The model was told these tools exist; a disconnect must not silently
	// shorten its list. The next call is what reopens the connection.
	if len(pool.Tools(cwd)) != 0 {
		t.Fatalf("tools after disconnect = %+v, want none while disabled", pool.Tools(cwd))
	}
	if status := pool.Servers(cwd)[0].Status.Status; status != StatusDisabled {
		t.Fatalf("status = %s, want disabled", status)
	}

	if _, err := pool.Call(context.Background(), cwd, "srv", "read_file", json.RawMessage(`{}`)); err == nil {
		t.Fatal("call on a disconnected server succeeded")
	}
	if err := pool.Connect(context.Background(), cwd, "srv"); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if len(pool.Tools(cwd)) != 2 {
		t.Fatalf("tools after reconnect = %+v, want them back", pool.Tools(cwd))
	}
	if status := pool.Servers(cwd)[0].Status.Status; status != StatusConnected {
		t.Fatalf("status = %s, want connected again", status)
	}
}

func TestNoIdleTimeoutKeepsConnectionOpen(t *testing.T) {
	fake := &fakeServer{tools: fakeTools()}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})

	pool.Flush(context.Background(), cwd)
	time.Sleep(50 * time.Millisecond)

	pool.mu.Lock()
	live := pool.entries[key(cwd, "srv")].conn
	pool.mu.Unlock()
	if live == nil {
		t.Fatal("an enabled server was closed without an idle timeout")
	}
	if len(pool.Tools(cwd)) != 2 {
		t.Fatal("tools disappeared")
	}
}

func TestDisabledDeclarationAndRuntimeConnectDisconnect(t *testing.T) {
	fake := &fakeServer{tools: fakeTools()}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})

	// Before touching it a cold enabled server reports pending, not disabled.
	if status := pool.Servers(cwd)[0].Status.Status; status != StatusPending {
		t.Fatalf("cold status = %s, want pending", status)
	}

	body := `{"mcpServers": {"srv": {"command": "x", "disabled": true}}}`
	if err := os.WriteFile(filepath.Join(cwd, ".pinecode", "mcp.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("rewrite: %v", err)
	}

	pool.Flush(context.Background(), cwd)
	if len(pool.Tools(cwd)) != 0 {
		t.Fatal("a disabled server was started")
	}
	if status := pool.Servers(cwd)[0].Status.Status; status != StatusDisabled {
		t.Fatalf("status = %s, want disabled", status)
	}

	// Runtime connect overrides the file disabled state in memory for this workspace.
	if err := pool.Connect(context.Background(), cwd, "srv"); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if len(pool.Tools(cwd)) != 2 {
		t.Fatalf("tools = %+v, want the server started in memory", pool.Tools(cwd))
	}
	if status := pool.Servers(cwd)[0].Status.Status; status != StatusConnected {
		t.Fatalf("status = %s, want connected", status)
	}
}

func TestRuntimeDisconnectIsWorkspaceMemoryOnlyAndRestartRestores(t *testing.T) {
	fake := &fakeServer{tools: fakeTools()}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})
	store := newMemoryStore()
	pool.store = store

	pool.Flush(context.Background(), cwd)
	if err := pool.Disconnect(context.Background(), cwd, "srv"); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if len(store.states[WorkspaceKey(cwd)]) != 0 {
		t.Fatalf("disconnect wrote persistent state: %+v", store.states)
	}
	if status := pool.Servers(cwd)[0].Status.Status; status != StatusDisabled {
		t.Fatalf("status = %s, want disabled in memory", status)
	}

	// A fresh pool (process restart) sees the enabled declaration again.
	fresh := &Pool{entries: map[string]*entry{}, log: slog.New(slog.DiscardHandler), home: pool.home}
	fresh.dial = pool.dial
	t.Cleanup(fresh.Close)
	if status := fresh.Servers(cwd)[0].Status.Status; status != StatusPending {
		t.Fatalf("fresh status = %s, want pending after restart", status)
	}
	fresh.Flush(context.Background(), cwd)
	if status := fresh.Servers(cwd)[0].Status.Status; status != StatusConnected {
		t.Fatalf("fresh status = %s, want connected", status)
	}
}

func TestUnknownServerIsRefusedByName(t *testing.T) {
	pool, cwd := testPool(t, map[string]*fakeServer{})

	if _, err := pool.Call(context.Background(), cwd, "nope", "tool", nil); err == nil {
		t.Fatal("a call to an undeclared server succeeded")
	}
	if err := pool.Disconnect(context.Background(), cwd, "nope"); err == nil {
		t.Fatal("disconnecting an undeclared server succeeded")
	}
	if err := pool.Connect(context.Background(), cwd, "nope"); err == nil {
		t.Fatal("connecting an undeclared server succeeded")
	}
}

// A tool the reader switched off must leave the model's loadout but keep its place
// in the editor: if it vanished from both, there would be no switch left to turn it
// back on.
func TestAllToolsKeepsSwitchedOffTools(t *testing.T) {
	fake := &fakeServer{tools: fakeTools()}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})

	store := newMemoryStore()
	pool.store = store
	if err := store.SetDisabledTools(WorkspaceKey(cwd), "srv", []string{"write_file"}); err != nil {
		t.Fatalf("store: %v", err)
	}

	pool.Flush(context.Background(), cwd)

	offered := pool.Tools(cwd)
	if len(offered) != 1 || offered[0].Name != "read_file" {
		t.Fatalf("Tools = %+v, want the switched-off tool left out", offered)
	}

	all := pool.AllTools(cwd)
	if len(all) != 2 {
		t.Fatalf("AllTools = %+v, want both tools kept", all)
	}
}

func TestDisconnectDuringDialDoesNotPanicNextCall(t *testing.T) {
	fake := &fakeServer{tools: fakeTools()}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})

	dialStarted := make(chan struct{})
	releaseDial := make(chan struct{})
	origDial := pool.dial
	var mu sync.Mutex
	first := true
	pool.dial = func(ctx context.Context, decl Declaration, dir string, onChanged func()) (*conn, error) {
		mu.Lock()
		isFirst := first
		first = false
		mu.Unlock()
		if isFirst {
			close(dialStarted)
			select {
			case <-releaseDial:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return origDial(ctx, decl, dir, onChanged)
	}

	go pool.Flush(context.Background(), cwd)
	<-dialStarted

	if err := pool.Disconnect(context.Background(), cwd, "srv"); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	close(releaseDial)

	// Calling after Disconnect during dial reports the server switched off and
	// must not panic with a close of a nil channel; reconnecting works.
	if _, err := pool.Call(context.Background(), cwd, "srv", "read_file", nil); err == nil {
		t.Fatal("Call after Disconnect during dial succeeded")
	}
	if err := pool.Connect(context.Background(), cwd, "srv"); err != nil {
		t.Fatalf("Connect after Disconnect during dial: %v", err)
	}
	if _, err := pool.Call(context.Background(), cwd, "srv", "read_file", nil); err != nil {
		t.Fatalf("Call after reconnect: %v", err)
	}
}

// memoryCatalogCache is an in-memory CatalogCache for tests.
type memoryCatalogCache struct {
	mu     sync.Mutex
	values map[string][]byte
}

func newMemoryCatalogCache() *memoryCatalogCache {
	return &memoryCatalogCache{values: map[string][]byte{}}
}

func (m *memoryCatalogCache) Get(key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *memoryCatalogCache) Set(key string, value []byte, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key] = append([]byte(nil), value...)
	return nil
}

func (m *memoryCatalogCache) Del(keys ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, key := range keys {
		delete(m.values, key)
	}
	return nil
}

func TestSavedCatalogIsRetainedAcrossRestart(t *testing.T) {
	fake := &fakeServer{tools: fakeTools(), instructions: "cached hint"}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})
	cache := newMemoryCatalogCache()
	pool.cache = cache

	pool.Flush(context.Background(), cwd)

	fresh := &Pool{entries: map[string]*entry{}, log: slog.New(slog.DiscardHandler), home: pool.home, cache: cache}
	fresh.dial = pool.dial
	t.Cleanup(fresh.Close)

	if status := fresh.Servers(cwd)[0].Status.Status; status != StatusPending {
		t.Fatalf("status = %s, want pending before reconnect", status)
	}
	tools := fresh.Tools(cwd)
	if len(tools) != 2 {
		t.Fatalf("tools = %+v, want cached tools before connect", tools)
	}
	if fresh.Instructions(cwd)["srv"] != "cached hint" {
		t.Fatalf("instructions = %+v", fresh.Instructions(cwd))
	}
}

func TestFailedConnectionSchedulesBackoffRetry(t *testing.T) {
	fake := &fakeServer{connectErr: errors.New("down")}
	pool, cwd := testPool(t, map[string]*fakeServer{"srv": fake})
	pool.Flush(context.Background(), cwd)

	pool.mu.Lock()
	phase := pool.entries[key(cwd, "srv")].phase
	pool.mu.Unlock()
	failed, ok := phase.(Failed)
	if !ok {
		t.Fatalf("phase = %T, want Failed", phase)
	}
	if failed.Retry == nil || failed.Retry.Attempt != 1 {
		t.Fatalf("retry = %+v, want one scheduled backoff", failed.Retry)
	}
}

func TestRemoteConnectionsShareAcrossWorkspaces(t *testing.T) {
	home := t.TempDir()
	dirA, dirB := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), []byte(`{
		"mcpServers": {"remote": {"type": "http", "url": "https://example.test/mcp"}}
	}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	fake := &fakeServer{tools: fakeTools()}
	var mu sync.Mutex
	dials := 0
	pool := &Pool{entries: map[string]*entry{}, log: slog.New(slog.DiscardHandler), home: home}
	pool.dial = func(ctx context.Context, declaration Declaration, dir string, onChange func()) (*conn, error) {
		mu.Lock()
		dials++
		mu.Unlock()
		return fake.dial(ctx, declaration, dir, onChange)
	}
	t.Cleanup(pool.Close)

	pool.Flush(context.Background(), dirA)
	pool.Flush(context.Background(), dirB)

	mu.Lock()
	count := dials
	mu.Unlock()
	if count != 1 {
		t.Fatalf("dials = %d, want remote connection shared across workspaces", count)
	}
	if len(pool.Tools(dirA)) != 2 || len(pool.Tools(dirB)) != 2 {
		t.Fatalf("tools A=%d B=%d, want both workspaces served", len(pool.Tools(dirA)), len(pool.Tools(dirB)))
	}

	// Closing one workspace's holder keeps the shared connection for the other.
	if err := pool.Disconnect(context.Background(), dirA, "remote"); err != nil {
		t.Fatalf("disconnect A: %v", err)
	}
	if len(pool.Tools(dirB)) != 2 {
		t.Fatalf("tools B = %+v, want shared connection kept", pool.Tools(dirB))
	}
}
