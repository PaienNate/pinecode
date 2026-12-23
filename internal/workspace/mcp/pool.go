package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"auth/internal/host/agentconfig"
)

const (
	// startupGrace bounds how long a turn waits for servers still handshaking.
	//
	// A turn is not a place to wait: the model is idle for every millisecond of
	// it, and a server that takes longer is not worth blocking on. Past this, the
	// turn runs with the tools that are known and the straggler contributes to
	// the next one.
	startupGrace = 2000 * time.Millisecond

	// dialTimeout bounds one handshake when a call needs it on its own.
	dialTimeout = 30 * time.Second

	// catalogTimeout bounds reading one server's tools.
	catalogTimeout = 30 * time.Second

	// callTimeout bounds one MCP tool execution when the caller carries no tighter
	// deadline, so a hung remote or stdio server cannot stall an agent turn forever.
	callTimeout = 120 * time.Second

	// stdioTerminateGrace is how long a server gets to exit after stdin closes,
	// before its process group is killed.
	stdioTerminateGrace = 2 * time.Second
)

// Pool owns every server connection this process holds, per working directory.
//
// It is the only place that spawns a process or speaks the protocol. Everything
// above it reads a catalog and calls a tool, which is what keeps the knowledge of
// MCP out of the agent loop.
type Pool struct {
	mu      sync.Mutex
	entries map[string]*entry
	log     *slog.Logger

	home string
	// store holds the per-tool switches that are not repository content.
	store Store
	// cache persists retained tool listings across restarts.
	cache CatalogCache

	// dial opens one connection. It is a field so a test can connect an
	// in-memory server through the same code path the production one takes,
	// rather than through a parallel one that proves nothing.
	dial dialFunc

	// onChange, when set, notifies the caller whenever a server's connection
	// status or tool catalog changes asynchronously.
	onChange func(dir, server string)

	// extraDeclarations, when set, provides additional MCP declarations (such as
	// from enabled Agent Plugins) merged with mcp.json.
	extraDeclarations func(dir string) []Declaration

	// shared holds remote connections shared across workspaces that configure the
	// same declaration identically, mirroring the reference pool's default for
	// remote servers.
	shared   map[string]*sharedConn
	connRefs map[*conn]int
	connKeys map[*conn]string
	watched  map[*conn]bool
}

// sharedConn is one pool-shared remote connection and the catalog it listed.
type sharedConn struct {
	conn    *conn
	catalog *Catalog
}

// SetOnChange installs an optional callback invoked when a server's status or
// catalog changes asynchronously (handshake finish, crash, tools changed).
func (p *Pool) SetOnChange(fn func(dir, server string)) {
	p.mu.Lock()
	p.onChange = fn
	p.mu.Unlock()
}

// SetExtraDeclarations installs an optional provider of additional MCP server
// declarations (for example from enabled Agent Plugins).
func (p *Pool) SetExtraDeclarations(fn func(dir string) []Declaration) {
	p.mu.Lock()
	p.extraDeclarations = fn
	p.mu.Unlock()
}

// SetCache installs the retained-catalog cache.
func (p *Pool) SetCache(cache CatalogCache) {
	p.mu.Lock()
	p.cache = cache
	p.mu.Unlock()
}

func (p *Pool) notify(dir, server string) {
	p.mu.Lock()
	fn := p.onChange
	p.mu.Unlock()
	if fn != nil {
		fn(dir, server)
	}
}

// shareKey identifies a remote connection that identical workspaces can share.
// Local stdio servers stay private unless explicitly configured otherwise,
// matching the reference pool's defaults.
func shareKey(declaration Declaration) string {
	if declaration.Type == TransportHTTP || declaration.Type == TransportSSE {
		return declaration.Fingerprint()
	}
	return ""
}

// entry is one server in one directory.
type entry struct {
	dir         string
	declaration Declaration

	// phase is the lifecycle state. It is read and written under Pool.mu.
	phase Phase
	// conn is the live connection, nil while not connected.
	conn *conn
	// title is what the server calls itself, for a screen.
	title string
	// dialing marks an attempt in flight, so two turns cannot both start it.
	dialing bool
	// settled is the completion latch of the in-flight dial attempt, stored
	// alongside dialing so a Disconnect transitioning phase never orphans a
	// dialing=true entry with a nil channel.
	settled chan struct{}
	// dialCancel cancels the in-flight dial attempt on Disconnect/Close/Invalidate.
	dialCancel context.CancelFunc
	// stale marks a catalog a list_changed notification invalidated.
	stale bool
}

// New builds the pool from the operator's configuration.
func New(log *slog.Logger) *Pool {
	if log == nil {
		log = slog.Default()
	}
	return &Pool{
		entries: make(map[string]*entry),
		log:     log,
		home:    agentconfig.Home(),
		dial:    dialServer,
	}
}

// NewPool builds a pool over an explicit home and store.
//
// New is this over the operator's configuration; a caller that owns the state
// itself — the server's boot code, or a test — uses this directly.
func NewPool(log *slog.Logger, home string, store Store) *Pool {
	if log == nil {
		log = slog.Default()
	}
	return &Pool{
		entries: make(map[string]*entry),
		log:     log,
		home:    home,
		store:   store,
		dial:    dialServer,
	}
}

// ServerInfo is one server as a screen shows it.
type ServerInfo struct {
	// Name is the declaration's key.
	Name string
	// Title is what the server calls itself, empty before it connects.
	Title string
	// Scope says whether this declaration came from project or global mcp.json.
	Scope Scope
	// Status is the lifecycle state in the contract's vocabulary.
	Status Status
}

// effectiveDisabled reports whether the server is switched off either by its
// declaration file or by a runtime disconnect in this directory.
func effectiveDisabled(declaration Declaration, current *entry) bool {
	if current != nil {
		return IsDisabled(current.phase)
	}
	return declaration.Disabled
}

// readSaved loads a matching retained catalog from the cache, if any.
func (p *Pool) readSaved(dir string, declaration Declaration) *Catalog {
	p.mu.Lock()
	cache := p.cache
	p.mu.Unlock()
	if cache == nil || declaration.Disabled {
		return nil
	}
	raw, ok, err := cache.Get(savedCatalogKey(WorkspaceKey(dir), declaration.Name))
	if err != nil || !ok {
		return nil
	}
	return decodeSavedCatalog(raw, declaration)
}

// writeSaved persists a freshly listed catalog with the cache TTL.
func (p *Pool) writeSaved(dir string, declaration Declaration, catalog *Catalog) {
	if catalog == nil {
		return
	}
	p.mu.Lock()
	cache := p.cache
	p.mu.Unlock()
	if cache == nil {
		return
	}
	encoded, err := encodeSavedCatalog(declaration, catalog)
	if err != nil {
		return
	}
	if err := cache.Set(savedCatalogKey(WorkspaceKey(dir), declaration.Name), encoded, savedCatalogTTL); err != nil {
		p.log.Debug("mcp: could not save retained catalog", "server", declaration.Name, "error", err)
	}
}

// forgetSaved drops a saved catalog for one workspace server.
func (p *Pool) forgetSaved(dir, server string) {
	p.mu.Lock()
	cache := p.cache
	p.mu.Unlock()
	if cache == nil {
		return
	}
	if err := cache.Del(savedCatalogKey(WorkspaceKey(dir), server)); err != nil {
		p.log.Debug("mcp: could not delete retained catalog", "server", server, "error", err)
	}
}

// hydrate loads a saved catalog into a fresh entry so tools are known before
// the server connects, mirroring the reference implementation's boot load.
func (p *Pool) hydrate(dir string, declaration Declaration) *entry {
	p.mu.Lock()
	current := p.entries[key(dir, declaration.Name)]
	if current != nil {
		current.declaration = declaration
		p.mu.Unlock()
		return current
	}
	p.mu.Unlock()

	catalog := p.readSaved(dir, declaration)
	if catalog == nil {
		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	current = p.entries[key(dir, declaration.Name)]
	if current != nil {
		current.declaration = declaration
		return current
	}
	current = &entry{
		dir:         dir,
		declaration: declaration,
		phase:       Idle{Retained: catalog},
	}
	p.entries[key(dir, declaration.Name)] = current
	return current
}

// Servers lists every declared server of a directory with its status.
//
// It never spawns a process: a reader opening a settings page must not spawn a
// JVM per row. A retained catalog from the cache may still be loaded so tools
// remain visible before the first connection.
func (p *Pool) Servers(dir string) []ServerInfo {
	loaded := p.load(dir)

	for _, declaration := range loaded.Declarations {
		p.hydrate(dir, declaration)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]ServerInfo, 0, len(loaded.Declarations))
	for _, declaration := range loaded.Declarations {
		scope := ScopeGlobal
		if declaration.Project {
			scope = ScopeProject
		}
		current := p.entries[key(dir, declaration.Name)]

		if current == nil {
			status := Status{Status: StatusPending}
			if declaration.Disabled {
				status = Status{Status: StatusDisabled}
			}
			out = append(out, ServerInfo{
				Name:   declaration.Name,
				Scope:  scope,
				Status: status,
			})
			continue
		}

		status := StatusOf(current.phase, current.conn != nil)
		if declaration.Disabled && IsDisabled(current.phase) {
			status = Status{Status: StatusDisabled}
		}
		out = append(out, ServerInfo{
			Name:   declaration.Name,
			Title:  current.title,
			Scope:  scope,
			Status: status,
		})
	}

	return out
}

// HTTPServerSpec describes a remote HTTP MCP server enabled for a workspace.
type HTTPServerSpec struct {
	Name    string
	URL     string
	Headers map[string]string
}

// HTTPServers returns remote HTTP MCP declarations that are enabled in dir,
// suitable for forwarding to ACP agents that advertise mcpCapabilities.http.
func (p *Pool) HTTPServers(dir string) []HTTPServerSpec {
	loaded := p.load(dir)

	for _, declaration := range loaded.Declarations {
		p.hydrate(dir, declaration)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	var out []HTTPServerSpec
	for _, declaration := range loaded.Declarations {
		current := p.entries[key(dir, declaration.Name)]
		if effectiveDisabled(declaration, current) {
			continue
		}
		url := strings.TrimSpace(declaration.URL)
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			continue
		}
		headers := make(map[string]string, len(declaration.Headers))
		for k, v := range declaration.Headers {
			headers[k] = v
		}
		out = append(out, HTTPServerSpec{
			Name:    declaration.Name,
			URL:     url,
			Headers: headers,
		})
	}
	return out
}

// Problems returns what the directory's config could not load.
func (p *Pool) Problems(dir string) []Problem {
	return p.load(dir).Problems
}

// AllTools returns every tool the directory's servers listed, including the ones a
// declaration switched off.
func (p *Pool) AllTools(dir string) []ToolInfo {
	return p.tools(dir, false)
}

// Tools returns every tool the directory's servers currently offer.
func (p *Pool) Tools(dir string) []ToolInfo {
	return p.tools(dir, true)
}

func (p *Pool) tools(dir string, filter bool) []ToolInfo {
	loaded := p.load(dir)

	for _, declaration := range loaded.Declarations {
		p.hydrate(dir, declaration)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]ToolInfo, 0, 32)
	for _, declaration := range loaded.Declarations {
		current := p.entries[key(dir, declaration.Name)]
		if effectiveDisabled(declaration, current) || current == nil {
			continue
		}
		catalog := RetainedOf(current.phase)
		if catalog == nil {
			continue
		}
		if filter {
			out = append(out, catalog.Filter(declaration.DisabledTools).Tools...)
		} else {
			out = append(out, catalog.Tools...)
		}
	}
	return out
}

// Instructions returns the handshake hints of connected servers, keyed by name.
func (p *Pool) Instructions(dir string) map[string]string {
	loaded := p.load(dir)

	for _, declaration := range loaded.Declarations {
		p.hydrate(dir, declaration)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	out := make(map[string]string, len(loaded.Declarations))
	for _, declaration := range loaded.Declarations {
		current := p.entries[key(dir, declaration.Name)]
		if effectiveDisabled(declaration, current) || current == nil {
			continue
		}
		if catalog := RetainedOf(current.phase); catalog != nil && catalog.Instructions != "" {
			out[declaration.Name] = catalog.Instructions
		}
	}
	return out
}

// Prime starts every enabled server of a directory asynchronously, like a
// location booting its MCP layer. It never waits for handshakes.
func (p *Pool) Prime(ctx context.Context, dir string) {
	if dir == "" {
		return
	}
	loaded := p.load(dir)
	for _, declaration := range loaded.Declarations {
		if declaration.Disabled {
			continue
		}
		p.hydrate(dir, declaration)
		p.mu.Lock()
		current := p.entries[key(dir, declaration.Name)]
		skip := current != nil && IsDisabled(current.phase)
		p.mu.Unlock()
		if skip {
			continue
		}
		_, _ = p.ensure(ctx, dir, declaration)
	}
}

// Flush starts the directory's servers and waits a bounded moment for the ones
// that are handshaking.
func (p *Pool) Flush(ctx context.Context, dir string) {
	loaded := p.load(dir)

	var waiting []chan struct{}
	var stale []string
	for _, declaration := range loaded.Declarations {
		p.hydrate(dir, declaration)

		p.mu.Lock()
		current := p.entries[key(dir, declaration.Name)]
		if current != nil && IsDisabled(current.phase) {
			p.mu.Unlock()
			continue
		}
		if declaration.Disabled && current == nil {
			p.mu.Unlock()
			continue
		}
		if current != nil && current.conn != nil && current.stale {
			stale = append(stale, declaration.Name)
		}
		p.mu.Unlock()

		started, settle := p.ensure(ctx, dir, declaration)
		if started && settle != nil {
			waiting = append(waiting, settle)
		}
	}

	for _, name := range stale {
		p.refreshCatalog(ctx, dir, name)
	}

	if len(waiting) == 0 {
		return
	}

	deadline := time.NewTimer(startupGrace)
	defer deadline.Stop()

	for _, settle := range waiting {
		select {
		case <-settle:
		case <-deadline.C:
			// The rest keep connecting; the next turn finds them.
			return
		case <-ctx.Done():
			return
		}
	}
}

// Connect starts one server in this directory, restarting it when it was
// previously connected. This is a runtime action: it does not edit any config
// file, so a restart restores the declaration's own disabled state.
func (p *Pool) Connect(ctx context.Context, dir, server string) error {
	loaded := p.load(dir)

	var found *Declaration
	for i := range loaded.Declarations {
		if loaded.Declarations[i].Name == server {
			found = &loaded.Declarations[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("mcp server %q is not declared", server)
	}

	p.mu.Lock()
	current := p.entries[key(dir, server)]
	var release *conn
	var cancelDial context.CancelFunc
	if current != nil {
		release = p.releaseConnLocked(current.conn)
		cancelDial = current.dialCancel
		current.conn = nil
		current.dialing = false
		current.settled = nil
		current.dialCancel = nil
		current.phase = Idle{Retained: RetainedOf(current.phase)}
		current.declaration = *found
	} else {
		current = &entry{dir: dir, declaration: *found, phase: Idle{}}
		p.entries[key(dir, server)] = current
	}
	settled := make(chan struct{})
	dialCtx, dialCancel := context.WithTimeout(ctx, dialTimeout)
	current.dialing = true
	current.settled = settled
	current.dialCancel = dialCancel
	current.stale = false
	current.phase = Advance(current.phase, Connecting{Started: time.Now().UnixMilli(), Settled: settled})
	p.mu.Unlock()

	if cancelDial != nil {
		cancelDial()
	}
	if release != nil {
		_ = release.Close()
	}

	go func() {
		defer dialCancel()
		defer close(settled)
		live, err := p.open(dialCtx, dir, *found)
		p.finish(dir, *found, settled, live, err)
	}()

	select {
	case <-settled:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(dialTimeout):
		return fmt.Errorf("mcp server %q did not finish starting", server)
	}

	p.mu.Lock()
	current = p.entries[key(dir, server)]
	phase := Phase(Idle{})
	if current != nil {
		phase = current.phase
	}
	p.mu.Unlock()

	if failed, ok := phase.(Failed); ok {
		return fmt.Errorf("%s", failed.Error)
	}
	if auth, ok := phase.(NeedsAuth); ok {
		return fmt.Errorf("%s", auth.Error)
	}
	return nil
}

// Disconnect stops one server in this directory and marks it disabled in
// memory for this workspace only. A restart restores the declaration's state.
func (p *Pool) Disconnect(_ context.Context, dir, server string) error {
	loaded := p.load(dir)
	var declared *Declaration
	for i := range loaded.Declarations {
		if loaded.Declarations[i].Name == server {
			declared = &loaded.Declarations[i]
			break
		}
	}

	p.mu.Lock()
	current := p.entries[key(dir, server)]
	if current == nil && declared != nil {
		current = &entry{dir: dir, declaration: *declared, phase: Disabled{}}
		p.entries[key(dir, server)] = current
	}
	var release *conn
	var cancelDial context.CancelFunc
	if current != nil {
		release = p.releaseConnLocked(current.conn)
		cancelDial = current.dialCancel
		current.conn = nil
		current.dialing = false
		current.settled = nil
		current.dialCancel = nil
		current.stale = false
		current.phase = Disabled{}
	}
	p.mu.Unlock()

	if current == nil && declared == nil {
		return fmt.Errorf("mcp server %q is not declared", server)
	}
	if cancelDial != nil {
		cancelDial()
	}
	if release != nil {
		_ = release.Close()
	}
	p.notify(dir, server)
	return nil
}

// Call runs one tool of one server, opening the connection if it is not open.
func (p *Pool) Call(ctx context.Context, dir, server, tool string, args json.RawMessage) (reply, error) {
	loaded := p.load(dir)

	var declaration *Declaration
	for i := range loaded.Declarations {
		if loaded.Declarations[i].Name == server {
			declaration = &loaded.Declarations[i]
			break
		}
	}
	if declaration == nil {
		return reply{}, fmt.Errorf("mcp server %q is not declared", server)
	}
	if declaration.Disabled {
		p.mu.Lock()
		current := p.entries[key(dir, server)]
		active := current != nil && !IsDisabled(current.phase)
		p.mu.Unlock()
		if !active {
			return reply{}, fmt.Errorf("%s", Unavailable(server, Disabled{}))
		}
	}
	if !declaration.AllowsTool(tool) {
		return reply{}, fmt.Errorf("MCP tool %q on server %q is disabled", tool, server)
	}

	live, phase := p.connectionFor(ctx, dir, *declaration)
	if live == nil {
		return reply{}, fmt.Errorf("%s", Unavailable(server, phase))
	}

	p.touch(ctx, dir, server)
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return live.call(callCtx, tool, args)
}

// Close stops every connection this pool holds.
func (p *Pool) Close() {
	p.mu.Lock()
	unique := map[*conn]bool{}
	cancels := make([]context.CancelFunc, 0, len(p.entries))
	for _, current := range p.entries {
		if current.dialCancel != nil {
			cancels = append(cancels, current.dialCancel)
			current.dialCancel = nil
		}
		current.dialing = false
		current.settled = nil
		if current.conn != nil {
			unique[current.conn] = true
			current.conn = nil
		}
	}
	for _, slot := range p.shared {
		if slot != nil && slot.conn != nil {
			unique[slot.conn] = true
		}
	}
	conns := make([]*conn, 0, len(unique))
	for c := range unique {
		conns = append(conns, c)
	}
	p.entries = make(map[string]*entry)
	p.shared = nil
	p.connRefs = nil
	p.connKeys = nil
	p.watched = nil
	p.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	for _, c := range conns {
		_ = c.Close()
	}
}

// connectionFor returns a live connection, dialing when there is none.
func (p *Pool) connectionFor(ctx context.Context, dir string, declaration Declaration) (*conn, Phase) {
	p.mu.Lock()
	current := p.entries[key(dir, declaration.Name)]
	if current == nil {
		if declaration.Disabled {
			p.mu.Unlock()
			return nil, Disabled{}
		}
		current = &entry{dir: dir, declaration: declaration, phase: Idle{}}
		p.entries[key(dir, declaration.Name)] = current
	}
	current.declaration = declaration
	if IsDisabled(current.phase) {
		phase := current.phase
		p.mu.Unlock()
		return nil, phase
	}
	if current.conn != nil {
		live, phase := current.conn, current.phase
		p.mu.Unlock()
		return live, phase
	}
	if failed, ok := current.phase.(Failed); ok {
		if failed.Retry == nil || time.Now().UnixMilli() < failed.Retry.RetryAt {
			p.mu.Unlock()
			return nil, failed
		}
	}
	dialing := current.dialing && current.settled != nil
	settled := current.settled
	phase := current.phase
	var dialCtx context.Context
	var dialCancel context.CancelFunc
	if !dialing {
		settled = make(chan struct{})
		dialCtx, dialCancel = context.WithTimeout(ctx, dialTimeout)
		current.dialing = true
		current.settled = settled
		current.dialCancel = dialCancel
		current.phase = Advance(current.phase, Connecting{Started: time.Now().UnixMilli(), Settled: settled})
	}
	p.mu.Unlock()

	if dialing {
		select {
		case <-settled:
		case <-ctx.Done():
			return nil, phase
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return current.conn, current.phase
	}

	defer close(settled)
	defer dialCancel()

	live, err := p.open(dialCtx, dir, declaration)
	if err != nil {
		p.finish(dir, declaration, settled, nil, err)
	} else {
		p.finish(dir, declaration, settled, live, nil)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if current.conn != nil {
		return current.conn, current.phase
	}
	return nil, current.phase
}

// ensure starts a server when it is neither running nor starting.
func (p *Pool) ensure(ctx context.Context, dir string, declaration Declaration) (bool, chan struct{}) {
	p.mu.Lock()
	current := p.entries[key(dir, declaration.Name)]
	if current == nil {
		if declaration.Disabled {
			p.mu.Unlock()
			return false, nil
		}
		current = &entry{dir: dir, declaration: declaration, phase: Idle{}}
		p.entries[key(dir, declaration.Name)] = current
	}
	current.declaration = declaration

	if IsDisabled(current.phase) {
		p.mu.Unlock()
		return false, nil
	}
	if current.conn != nil || (current.dialing && current.settled != nil) {
		settle := current.settled
		if settle == nil {
			settle = settleChannel(current.phase)
		}
		p.mu.Unlock()
		return false, settle
	}
	if failed, ok := current.phase.(Failed); ok {
		if failed.Retry == nil || time.Now().UnixMilli() < failed.Retry.RetryAt {
			p.mu.Unlock()
			return false, nil
		}
	}

	settled := make(chan struct{})
	dialCtx, dialCancel := context.WithTimeout(context.WithoutCancel(ctx), dialTimeout)
	current.dialing = true
	current.settled = settled
	current.dialCancel = dialCancel
	current.phase = Advance(current.phase, Connecting{Started: time.Now().UnixMilli(), Settled: settled})
	p.mu.Unlock()

	go func() {
		defer dialCancel()
		defer close(settled)

		live, err := p.open(dialCtx, dir, declaration)
		p.finish(dir, declaration, settled, live, err)
	}()

	return true, settled
}

// releaseConnLocked drops one holder's reference to a connection and returns
// the connection to close once its last holder lets go. Caller holds p.mu.
func (p *Pool) releaseConnLocked(live *conn) *conn {
	if live == nil {
		return nil
	}
	refs := p.connRefs[live]
	if refs > 1 {
		p.connRefs[live] = refs - 1
		return nil
	}
	delete(p.connRefs, live)
	if key, ok := p.connKeys[live]; ok {
		if slot := p.shared[key]; slot != nil && slot.conn == live {
			delete(p.shared, key)
		}
		delete(p.connKeys, live)
	}
	if p.watched != nil {
		delete(p.watched, live)
	}
	return live
}

// open dials and reads the catalog.
func (p *Pool) open(ctx context.Context, dir string, declaration Declaration) (*conn, error) {
	share := shareKey(declaration)
	if share != "" {
		p.mu.Lock()
		slot := p.shared[share]
		p.mu.Unlock()
		if slot != nil && slot.conn != nil && slot.catalog != nil {
			p.mu.Lock()
			if current := p.entries[key(dir, declaration.Name)]; current != nil {
				current.stale = false
				current.phase = Advance(current.phase, Retain{Catalog: slot.catalog})
			}
			p.mu.Unlock()
			p.writeSaved(dir, declaration, slot.catalog)
			return slot.conn, nil
		}
	}

	onToolsChanged := func() {
		p.mu.Lock()
		for _, current := range p.entries {
			if current.declaration.Name == declaration.Name {
				current.stale = true
			}
		}
		p.mu.Unlock()
		p.notify(dir, declaration.Name)
	}

	live, err := p.dial(ctx, declaration, dir, onToolsChanged)
	if err != nil {
		return nil, err
	}

	catalogCtx, cancel := context.WithTimeout(ctx, catalogTimeout)
	defer cancel()

	catalog, err := live.catalog(catalogCtx, declaration.Name)
	if err != nil {
		_ = live.Close()
		return nil, fmt.Errorf("list tools: %w", err)
	}

	if share != "" {
		p.mu.Lock()
		if p.shared == nil {
			p.shared = map[string]*sharedConn{}
			p.connKeys = map[*conn]string{}
		}
		if existing := p.shared[share]; existing != nil && existing.conn != nil && existing.conn != live {
			cat := existing.catalog
			p.mu.Unlock()
			_ = live.Close()
			p.mu.Lock()
			if current := p.entries[key(dir, declaration.Name)]; current != nil {
				current.stale = false
				current.phase = Advance(current.phase, Retain{Catalog: cat})
			}
			p.mu.Unlock()
			p.writeSaved(dir, declaration, cat)
			return existing.conn, nil
		}
		p.shared[share] = &sharedConn{conn: live, catalog: catalog}
		p.connKeys[live] = share
		p.mu.Unlock()
	}

	p.mu.Lock()
	if current := p.entries[key(dir, declaration.Name)]; current != nil {
		current.stale = false
		// Retain before Settled so the tools are visible the moment the phase
		// says the server is up.
		current.phase = Advance(current.phase, Retain{Catalog: catalog})
	}
	p.mu.Unlock()

	p.writeSaved(dir, declaration, catalog)
	return live, nil
}

// discardOpenedLocked drops a connection whose attempt no longer owns its entry
// and returns the connection to close when nothing else references it. Caller
// holds p.mu.
func (p *Pool) discardOpenedLocked(live *conn) *conn {
	if live == nil {
		return nil
	}
	if p.connRefs[live] > 0 {
		return nil
	}
	if key, ok := p.connKeys[live]; ok {
		if slot := p.shared[key]; slot != nil && slot.conn == live {
			delete(p.shared, key)
		}
		delete(p.connKeys, live)
	}
	if p.watched != nil {
		delete(p.watched, live)
	}
	return live
}

// finish records the outcome of one attempt.
func (p *Pool) finish(dir string, declaration Declaration, attemptSettled chan struct{}, live *conn, err error) {
	p.mu.Lock()
	current := p.entries[key(dir, declaration.Name)]
	if current == nil || current.settled != attemptSettled {
		drop := p.discardOpenedLocked(live)
		p.mu.Unlock()
		if drop != nil {
			_ = drop.Close()
		}
		return
	}

	current.dialing = false
	current.settled = nil
	current.dialCancel = nil

	if err != nil {
		now := time.Now().UnixMilli()
		previous := RetryOf(current.phase)
		var retry *Retry
		if RetainedOf(current.phase) != nil {
			retry = nextRetry(previous, now)
		} else {
			retry = nextColdStartRetry(previous, now)
		}
		// A failed dial keeps whatever tools were already known: the model was
		// told they exist, and the next call retries the connection.
		current.phase = Advance(current.phase, Fail{Error: err.Error(), Retry: retry})
		p.mu.Unlock()
		p.notify(dir, declaration.Name)
		return
	}

	var superseded *conn
	if current.conn != nil && current.conn != live {
		superseded = p.releaseConnLocked(current.conn)
	}
	current.conn = live
	if live != nil {
		if p.connRefs == nil {
			p.connRefs = map[*conn]int{}
		}
		p.connRefs[live]++
		if live.info != nil && live.info.ServerInfo != nil {
			// Title is what a screen shows, but a server need not send one: GoLand's
			// MCP server sends only a name, so falling back to it keeps a row from
			// rendering as a blank.
			current.title = live.info.ServerInfo.Title
			if current.title == "" {
				current.title = live.info.ServerInfo.Name
			}
		}
	}
	current.phase = Advance(current.phase, Settled{})
	watch := false
	if live != nil && live.session != nil {
		if p.watched == nil {
			p.watched = map[*conn]bool{}
		}
		if !p.watched[live] {
			p.watched[live] = true
			watch = true
		}
	}
	p.mu.Unlock()

	if superseded != nil {
		_ = superseded.Close()
	}

	if watch {
		go p.watchSession(live)
	}
	p.notify(dir, declaration.Name)
}

// watchSession notices when an active MCP process or stream exits unexpectedly
// so every entry holding the connection transitions out of connected, keeps its
// tools, and retries on use.
func (p *Pool) watchSession(watched *conn) {
	if watched == nil || watched.session == nil {
		return
	}
	waitErr := watched.session.Wait()

	type affectedEntry struct {
		dir    string
		server string
	}
	var affected []affectedEntry
	p.mu.Lock()
	delete(p.watched, watched)
	if key, ok := p.connKeys[watched]; ok {
		if slot := p.shared[key]; slot != nil && slot.conn == watched {
			delete(p.shared, key)
		}
		delete(p.connKeys, watched)
	}
	delete(p.connRefs, watched)
	msg := "connection closed"
	if waitErr != nil {
		msg = waitErr.Error()
	}
	for _, current := range p.entries {
		if current.conn != watched {
			continue
		}
		current.conn = nil
		current.phase = Advance(current.phase, Fail{Error: msg, Retry: &Retry{Attempt: 0, RetryAt: time.Now().UnixMilli()}})
		affected = append(affected, affectedEntry{dir: current.dir, server: current.declaration.Name})
	}
	p.mu.Unlock()

	_ = watched.Close()
	for _, item := range affected {
		p.notify(item.dir, item.server)
	}
}

// touch revives a stale catalog after the server announced a change.
func (p *Pool) touch(ctx context.Context, dir, server string) {
	p.mu.Lock()
	current := p.entries[key(dir, server)]
	if current == nil {
		p.mu.Unlock()
		return
	}
	stale := current.stale
	p.mu.Unlock()

	if stale {
		p.refreshCatalog(ctx, dir, server)
	}
}

// refreshCatalog re-reads one server's tools after it announced a change.
func (p *Pool) refreshCatalog(ctx context.Context, dir, server string) {
	p.mu.Lock()
	current := p.entries[key(dir, server)]
	if current == nil || current.conn == nil {
		p.mu.Unlock()
		return
	}
	live := current.conn
	declaration := current.declaration
	p.mu.Unlock()

	catalogCtx, cancel := context.WithTimeout(ctx, catalogTimeout)
	defer cancel()

	catalog, err := live.catalog(catalogCtx, server)
	if err != nil {
		p.log.WarnContext(ctx, "mcp: could not re-read the tool list", "server", server, "error", err)
		return
	}

	p.mu.Lock()
	if current := p.entries[key(dir, server)]; current != nil {
		current.stale = false
		current.phase = Advance(current.phase, Retain{Catalog: catalog})
	}
	p.mu.Unlock()
	p.writeSaved(dir, declaration, catalog)
}

// key names one server in one directory.
func key(dir, server string) string {
	return dir + "\x00" + server
}

// settleChannel is the latch of an attempt under way, if there is one.
func settleChannel(phase Phase) chan struct{} {
	if starting := StartingOf(phase); starting != nil {
		return starting.Settled
	}
	return nil
}

// load reads the directory's declarations and its stored state.
func (p *Pool) load(dir string) Loaded {
	return Load(p.options(dir))
}

// options is what reading and writing one workspace needs.
func (p *Pool) options(dir string) LoadOptions {
	p.mu.Lock()
	extraFn := p.extraDeclarations
	p.mu.Unlock()

	var extra []Declaration
	if extraFn != nil {
		extra = extraFn(dir)
	}
	return LoadOptions{Home: p.home, CWD: dir, Store: p.store, ExtraDeclarations: extra}
}

// Read returns one declaration as the editor sees it.
func (p *Pool) Read(dir string, scope Scope, name string) (Detail, bool) {
	return Read(p.options(dir), scope, name)
}

// Save writes one declaration and forgets what this pool knew about it, when what
// it knew stopped being true.
func (p *Pool) Save(dir string, scope Scope, name string, declaration Declaration, fingerprint string) error {
	before, existed := p.Read(dir, scope, name)

	if err := Save(p.options(dir), scope, name, declaration, fingerprint); err != nil {
		return err
	}

	after, _ := p.Read(dir, scope, name)
	changed := !existed || before.Fingerprint != after.Fingerprint || before.Disabled != after.Disabled
	if changed {
		if scope == ScopeGlobal {
			p.invalidateGlobal(name)
		} else {
			p.Invalidate(dir, name)
		}
		return nil
	}

	p.mu.Lock()
	for _, current := range p.entries {
		if current.declaration.Name != name {
			continue
		}
		if scope == ScopeProject && current.dir != dir {
			continue
		}
		if scope == ScopeGlobal && current.declaration.Project {
			continue
		}
		current.declaration = after.Declaration
	}
	p.mu.Unlock()
	return nil
}

func declarationProject(loaded Loaded, name string) bool {
	for _, declaration := range loaded.Declarations {
		if declaration.Name == name {
			return declaration.Project
		}
	}
	return false
}

// invalidateGlobal forgets a global declaration change in every directory that
// does not shadow it with its own project declaration.
func (p *Pool) invalidateGlobal(name string) {
	p.mu.Lock()
	dirs := map[string]bool{}
	for _, current := range p.entries {
		if current.declaration.Name == name {
			dirs[current.dir] = true
		}
	}
	p.mu.Unlock()

	for dir := range dirs {
		if declarationProject(p.load(dir), name) {
			continue
		}
		p.Invalidate(dir, name)
		p.notify(dir, name)
	}
}

// EnsureStarted connects a declared server so that reading it can report the
// tools it offers. A config-disabled or runtime-disconnected server stays off.
func (p *Pool) EnsureStarted(ctx context.Context, dir, name string) {
	for _, declaration := range p.load(dir).Declarations {
		if declaration.Name != name {
			continue
		}
		p.hydrate(dir, declaration)
		p.mu.Lock()
		current := p.entries[key(dir, name)]
		if current != nil && IsDisabled(current.phase) {
			p.mu.Unlock()
			return
		}
		if declaration.Disabled && current == nil {
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()

		started, settle := p.ensure(ctx, dir, declaration)
		if started && settle != nil {
			select {
			case <-settle:
			case <-ctx.Done():
			case <-time.After(dialTimeout):
			}
		}
		return
	}
}

// Delete removes one declaration from one scope.
func (p *Pool) Delete(dir string, scope Scope, name string) error {
	if err := Delete(p.options(dir), scope, name); err != nil {
		return err
	}
	if scope == ScopeGlobal {
		p.invalidateGlobal(name)
		return nil
	}
	p.Invalidate(dir, name)
	p.forgetSaved(dir, name)
	return nil
}

// Invalidate forgets one server: its declaration changed or it is gone, so the
// connection and the tools it listed no longer describe the file.
func (p *Pool) Invalidate(dir, name string) {
	p.mu.Lock()
	current := p.entries[key(dir, name)]
	delete(p.entries, key(dir, name))
	var release *conn
	var cancelDial context.CancelFunc
	if current != nil {
		cancelDial = current.dialCancel
		current.dialCancel = nil
		current.dialing = false
		current.settled = nil
		release = p.releaseConnLocked(current.conn)
		current.conn = nil
	}
	p.mu.Unlock()

	if cancelDial != nil {
		cancelDial()
	}
	if release != nil {
		if err := release.Close(); err != nil {
			p.log.Debug("mcp: closing a replaced server failed", "server", name, "error", err)
		}
	}
}
