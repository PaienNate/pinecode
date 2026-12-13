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
	"auth/utils"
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

	// defaultIdle is how long a connection nobody touches stays open.
	defaultIdle = 300 * time.Second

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

	home  string
	trust string
	idle  time.Duration
	// store holds the switches and approvals that are not repository content.
	store Store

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
}

// SetOnChange installs an optional callback invoked when a server's status or
// catalog changes asynchronously (handshake finish, crash, idle close, tools changed).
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

func (p *Pool) notify(dir, server string) {
	p.mu.Lock()
	fn := p.onChange
	p.mu.Unlock()
	if fn != nil {
		fn(dir, server)
	}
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
	// alongside dialing so a Disconnect transitioning phase to Idle never
	// orphans a dialing=true entry with a nil channel.
	settled chan struct{}
	// dialCancel cancels the in-flight dial attempt on Disconnect/Close/Invalidate.
	dialCancel context.CancelFunc
	// stale marks a catalog a list_changed notification invalidated.
	stale bool
	// inFlight counts active Call invocations so idleTimer never closes a busy server.
	inFlight int
	// idleTimer stops the connection when nobody has used it for a while.
	idleTimer *time.Timer
}

// New builds the pool from the operator's configuration.
func New(log *slog.Logger) *Pool {
	config := utils.Current().Agent
	if log == nil {
		log = slog.Default()
	}

	idle := defaultIdle
	if config.MCP.IdleTimeoutSeconds != nil {
		idle = time.Duration(*config.MCP.IdleTimeoutSeconds) * time.Second
	}

	return &Pool{
		entries: make(map[string]*entry),
		log:     log,
		home:    agentconfig.Home(),
		trust:   config.MCP.ProjectTrust,
		idle:    idle,
		dial:    dialServer,
	}
}

// NewPool builds a pool over an explicit home and policy.
//
// New is this over the operator's configuration; a caller that owns the state
// itself — the server's boot code, or a test — uses this directly.
func NewPool(log *slog.Logger, home, trust string, idle time.Duration, store Store) *Pool {
	if log == nil {
		log = slog.Default()
	}
	if idle <= 0 {
		idle = defaultIdle
	}
	return &Pool{
		entries: make(map[string]*entry),
		log:     log,
		home:    home,
		trust:   trust,
		idle:    idle,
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

// Servers lists every declared server of a directory with its status.
//
// It never starts anything: a reader opening a settings page must not spawn a
// JVM per row.
func (p *Pool) Servers(dir string) []ServerInfo {
	loaded := p.load(dir)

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
			// Untouched / cold servers report disabled so the UI toggle stays
			// interactive; pending is reserved for an active Starting attempt.
			out = append(out, ServerInfo{
				Name:   declaration.Name,
				Scope:  scope,
				Status: Status{Status: StatusDisabled},
			})
			continue
		}

		status := StatusOf(current.phase, current.conn != nil)
		if declaration.Disabled && current.conn == nil {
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

// HTTPServers returns remote HTTP MCP declarations that are enabled and
// approved (or currently connected) in dir, suitable for forwarding to ACP
// agents that advertise mcpCapabilities.http.
func (p *Pool) HTTPServers(dir string) []HTTPServerSpec {
	loaded := p.load(dir)

	p.mu.Lock()
	defer p.mu.Unlock()

	var out []HTTPServerSpec
	for _, declaration := range loaded.Declarations {
		if declaration.Disabled {
			continue
		}
		url := strings.TrimSpace(declaration.URL)
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			continue
		}
		// Only forward servers the user has enabled/connected or global servers
		// that don't require workspace trust approval.
		current := p.entries[key(dir, declaration.Name)]
		if declaration.Project && (current == nil || current.conn == nil) {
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
//
// The editor needs these: a tool that is switched off must still have a switch, or
// there would be no way to switch it back on. The model's loadout wants Tools
// instead, which is the same list minus the switched-off ones.
func (p *Pool) AllTools(dir string) []ToolInfo {
	loaded := p.load(dir)

	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]ToolInfo, 0, 32)
	for _, declaration := range loaded.Declarations {
		if declaration.Disabled {
			continue
		}

		current := p.entries[key(dir, declaration.Name)]
		if current == nil {
			continue
		}

		catalog := RetainedOf(current.phase)
		if catalog == nil {
			continue
		}

		out = append(out, catalog.Tools...)
	}

	return out
}

// Tools returns every tool the directory's servers currently offer.
//
// A server that is starting, or one that failed but kept its tools, still
// contributes: the model was told these tools exist and must keep being able to
// call them, which is also what lets a dropped connection revive on use.
func (p *Pool) Tools(dir string) []ToolInfo {
	loaded := p.load(dir)

	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]ToolInfo, 0, 32)
	for _, declaration := range loaded.Declarations {
		if declaration.Disabled {
			continue
		}

		current := p.entries[key(dir, declaration.Name)]
		if current == nil {
			continue
		}

		catalog := RetainedOf(current.phase)
		if catalog == nil {
			continue
		}

		out = append(out, catalog.Filter(declaration.DisabledTools).Tools...)
	}

	return out
}

// Instructions returns the handshake hints of connected servers, keyed by name.
func (p *Pool) Instructions(dir string) map[string]string {
	loaded := p.load(dir)

	p.mu.Lock()
	defer p.mu.Unlock()

	out := make(map[string]string, len(loaded.Declarations))
	for _, declaration := range loaded.Declarations {
		current := p.entries[key(dir, declaration.Name)]
		if current == nil {
			continue
		}
		if catalog := RetainedOf(current.phase); catalog != nil && catalog.Instructions != "" {
			out[declaration.Name] = catalog.Instructions
		}
	}
	return out
}

// Flush starts the directory's servers and waits a bounded moment for the ones
// that are handshaking.
//
// This is the one call a turn makes before it asks for its tools. The wait is
// capped by startupGrace, measured from when each attempt began, so a server
// that never answers costs the turn nothing after the first two seconds and
// nothing at all on later turns.
func (p *Pool) Flush(ctx context.Context, dir string) {
	loaded := p.load(dir)

	var waiting []chan struct{}
	var stale []string
	for _, declaration := range loaded.Declarations {
		if declaration.Disabled || declaration.NeedsApproval {
			continue
		}

		p.mu.Lock()
		if current := p.entries[key(dir, declaration.Name)]; current != nil && current.conn != nil && current.stale {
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

// Connect starts one server, approving the workspace's declaration first when
// that is what stands between it and running.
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

	// Connecting a server the workspace has not approved is that approval: the
	// reader asked for this one by name. The receipt records exactly the
	// declaration that starts, so a later edit asks again.
	if found.NeedsApproval {
		if p.store != nil {
			if err := p.store.Approve(WorkspaceKey(dir), server, found.Fingerprint()); err != nil {
				return err
			}
		}
		found.NeedsApproval = false
	}
	if found.Disabled {
		if p.store != nil {
			if err := p.store.SetServerDisabled(WorkspaceKey(dir), server, false); err != nil {
				return err
			}
		}
		found.Disabled = false
	}

	p.mu.Lock()
	current := p.entries[key(dir, server)]
	if current != nil {
		current.declaration = *found
	}
	p.mu.Unlock()

	_, settle := p.ensure(ctx, dir, *found)
	if settle == nil {
		return nil
	}

	select {
	case <-settle:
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

// Disconnect stops one server and keeps the tools it had.
//
// Keeping them is what makes a disconnect recoverable: the tool names stay in
// the model's list, and calling one reopens the connection.
func (p *Pool) Disconnect(_ context.Context, dir, server string) error {
	loaded := p.load(dir)
	declared := false
	for i := range loaded.Declarations {
		if loaded.Declarations[i].Name == server {
			declared = true
			break
		}
	}

	p.mu.Lock()
	current := p.entries[key(dir, server)]
	var release *conn
	var cancelDial context.CancelFunc
	if current != nil {
		release = current.conn
		cancelDial = current.dialCancel
		current.conn = nil
		current.dialing = false
		current.settled = nil
		current.dialCancel = nil
		current.phase = Advance(current.phase, Retain{})
		if _, ok := current.phase.(Starting); ok {
			current.phase = Advance(current.phase, Settled{})
		}
		current.phase = Idle{Retained: RetainedOf(current.phase)}
		current.stopIdle()
	}
	p.mu.Unlock()

	if current == nil && !declared {
		return fmt.Errorf("mcp server %q is not declared", server)
	}
	if p.store != nil && declared {
		if err := p.store.SetServerDisabled(WorkspaceKey(dir), server, true); err != nil {
			return err
		}
	}

	if cancelDial != nil {
		cancelDial()
	}
	_ = release.Close()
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
		return reply{}, fmt.Errorf("%s", Unavailable(server, Disabled{}))
	}
	if declaration.NeedsApproval {
		return reply{}, fmt.Errorf("MCP server %q requires workspace approval before use", server)
	}
	if !declaration.AllowsTool(tool) {
		return reply{}, fmt.Errorf("MCP tool %q on server %q is disabled", tool, server)
	}

	live, phase := p.connectionFor(ctx, dir, *declaration)
	if live == nil {
		return reply{}, fmt.Errorf("%s", Unavailable(server, phase))
	}

	p.beginCall(dir, server)
	defer p.endCall(dir, server)
	p.touch(ctx, dir, server)
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return live.call(callCtx, tool, args)
}

// Close stops every connection this pool holds.
func (p *Pool) Close() {
	p.mu.Lock()
	conns := make([]*conn, 0, len(p.entries))
	cancels := make([]context.CancelFunc, 0, len(p.entries))
	for _, current := range p.entries {
		current.stopIdle()
		if current.dialCancel != nil {
			cancels = append(cancels, current.dialCancel)
			current.dialCancel = nil
		}
		current.dialing = false
		current.settled = nil
		if current.conn != nil {
			conns = append(conns, current.conn)
			current.conn = nil
		}
	}
	p.entries = make(map[string]*entry)
	p.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	for _, c := range conns {
		_ = c.Close()
	}
}

// connectionFor returns a live connection, dialing when there is none.
//
// A call is where a dropped server comes back: the tools stay listed, and using
// one is the only signal that someone still wants it.
func (p *Pool) connectionFor(ctx context.Context, dir string, declaration Declaration) (*conn, Phase) {
	p.mu.Lock()
	current := p.entries[key(dir, declaration.Name)]
	if current == nil {
		current = &entry{dir: dir, declaration: declaration, phase: Idle{}}
		p.entries[key(dir, declaration.Name)] = current
	}
	current.declaration = declaration
	if current.conn != nil {
		live, phase := current.conn, current.phase
		p.mu.Unlock()
		return live, phase
	}
	dialing := current.dialing && current.settled != nil
	settled := current.settled
	phase := current.phase
	var dialCtx context.Context
	var dialCancel context.CancelFunc
	if !dialing {
		// Claim single-flight ownership before dropping p.mu so concurrent calls
		// join this dial instead of spawning duplicate MCP servers.
		settled = make(chan struct{})
		dialCtx, dialCancel = context.WithTimeout(ctx, dialTimeout)
		current.dialing = true
		current.settled = settled
		current.dialCancel = dialCancel
		current.phase = Advance(current.phase, Connecting{Started: time.Now().UnixMilli(), Settled: settled})
	}
	p.mu.Unlock()

	// An attempt is already running: join it rather than starting a second.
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

	// Nobody was dialing, so this call owns the dial and must close settled.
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
//
// It reports whether this call began an attempt, and the channel that closes
// when that attempt settles, so a turn can wait a bounded time on it.
func (p *Pool) ensure(ctx context.Context, dir string, declaration Declaration) (bool, chan struct{}) {
	p.mu.Lock()
	current := p.entries[key(dir, declaration.Name)]
	if current == nil {
		current = &entry{dir: dir, declaration: declaration, phase: Idle{}}
		p.entries[key(dir, declaration.Name)] = current
	}
	current.declaration = declaration

	if current.conn != nil || (current.dialing && current.settled != nil) {
		settle := current.settled
		if settle == nil {
			settle = settleChannel(current.phase)
		}
		p.mu.Unlock()
		return false, settle
	}

	settled := make(chan struct{})
	dialCtx, dialCancel := context.WithTimeout(context.WithoutCancel(ctx), dialTimeout)
	current.dialing = true
	current.settled = settled
	current.dialCancel = dialCancel
	current.phase = Advance(current.phase, Connecting{Started: time.Now().UnixMilli(), Settled: settled})
	p.mu.Unlock()

	// The attempt outlives the turn that started it: a server that takes four
	// seconds must not be abandoned at two, or it would restart on every turn
	// and never finish.
	go func() {
		defer dialCancel()
		defer close(settled)

		live, err := p.open(dialCtx, dir, declaration)
		p.finish(dir, declaration, settled, live, err)
	}()

	return true, settled
}

// open dials and reads the catalog.
func (p *Pool) open(ctx context.Context, dir string, declaration Declaration) (*conn, error) {
	onToolsChanged := func() {
		p.mu.Lock()
		if current := p.entries[key(dir, declaration.Name)]; current != nil {
			current.stale = true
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

	p.mu.Lock()
	if current := p.entries[key(dir, declaration.Name)]; current != nil {
		current.stale = false
		// Retain before Settled so the tools are visible the moment the phase
		// says the server is up.
		current.phase = Advance(current.phase, Retain{Catalog: catalog})
	}
	p.mu.Unlock()

	return live, nil
}

// finish records the outcome of one attempt.
func (p *Pool) finish(dir string, declaration Declaration, attemptSettled chan struct{}, live *conn, err error) {
	p.mu.Lock()
	current := p.entries[key(dir, declaration.Name)]
	if current == nil || current.settled != attemptSettled {
		p.mu.Unlock()
		if live != nil {
			_ = live.Close()
		}
		return
	}

	current.dialing = false
	current.settled = nil
	current.dialCancel = nil

	if err != nil {
		// A failed dial keeps whatever tools were already known: the model was
		// told they exist, and the next call retries the connection.
		current.phase = Advance(current.phase, Fail{Error: err.Error()})
		p.mu.Unlock()
		p.notify(dir, declaration.Name)
		return
	}

	var superseded *conn
	if current.conn != nil && current.conn != live {
		superseded = current.conn
	}
	current.conn = live
	if live != nil && live.info != nil && live.info.ServerInfo != nil {
		// Title is what a screen shows, but a server need not send one: GoLand's
		// MCP server sends only a name, so falling back to it keeps a row from
		// rendering as a blank.
		current.title = live.info.ServerInfo.Title
		if current.title == "" {
			current.title = live.info.ServerInfo.Name
		}
	}
	current.phase = Advance(current.phase, Settled{})
	p.armIdleLocked(current, dir, declaration.Name)
	p.mu.Unlock()

	if superseded != nil {
		_ = superseded.Close()
	}

	if live != nil && live.session != nil {
		go p.watchSession(dir, declaration.Name, live)
	}
	p.notify(dir, declaration.Name)
}

// watchSession notices when an active MCP process or stream exits unexpectedly
// so the pool transitions out of connected and notifies UI subscribers.
func (p *Pool) watchSession(dir, server string, watched *conn) {
	if watched == nil || watched.session == nil {
		return
	}
	waitErr := watched.session.Wait()

	p.mu.Lock()
	current := p.entries[key(dir, server)]
	if current == nil || current.conn != watched {
		p.mu.Unlock()
		return
	}
	current.conn = nil
	current.stopIdle()
	msg := "connection closed"
	if waitErr != nil {
		msg = waitErr.Error()
	}
	current.phase = Advance(current.phase, Fail{Error: msg})
	p.mu.Unlock()

	_ = watched.Close()
	p.notify(dir, server)
}

// touch records that the connection was just used, and revives a stale catalog.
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

	p.mu.Lock()
	defer p.mu.Unlock()
	if current := p.entries[key(dir, server)]; current != nil {
		p.armIdleLocked(current, dir, server)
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
	p.mu.Unlock()

	catalogCtx, cancel := context.WithTimeout(ctx, catalogTimeout)
	defer cancel()

	catalog, err := live.catalog(catalogCtx, server)
	if err != nil {
		p.log.WarnContext(ctx, "mcp: could not re-read the tool list", "server", server, "error", err)
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if current := p.entries[key(dir, server)]; current != nil {
		current.stale = false
		current.phase = Advance(current.phase, Retain{Catalog: catalog})
	}
}

func (p *Pool) beginCall(dir, server string) {
	p.mu.Lock()
	if current := p.entries[key(dir, server)]; current != nil {
		current.inFlight++
		current.stopIdle()
	}
	p.mu.Unlock()
}

func (p *Pool) endCall(dir, server string) {
	p.mu.Lock()
	if current := p.entries[key(dir, server)]; current != nil {
		if current.inFlight > 0 {
			current.inFlight--
		}
		if current.inFlight == 0 && current.conn != nil {
			p.armIdleLocked(current, dir, server)
		}
	}
	p.mu.Unlock()
}

// armIdleLocked arms the timer that stops a connection nobody uses.
//
// The caller holds p.mu. An idle stop is what keeps a workspace's editor from
// being held open forever by a session that ran one turn an hour ago.
func (p *Pool) armIdleLocked(current *entry, dir, server string) {
	current.stopIdle()
	if p.idle <= 0 || current.inFlight > 0 {
		return
	}
	current.idleTimer = time.AfterFunc(p.idle, func() {
		p.releaseIdle(dir, server)
	})
}

// releaseIdle stops one connection and keeps the tools it had.
//
// Keeping them is deliberate: a session that comes back finds the names it was
// told about, and calling one reopens the connection.
func (p *Pool) releaseIdle(dir, server string) {
	p.mu.Lock()
	current := p.entries[key(dir, server)]
	if current == nil || current.conn == nil || current.inFlight > 0 {
		p.mu.Unlock()
		return
	}
	release := current.conn
	current.conn = nil
	current.phase = Idle{Retained: RetainedOf(current.phase)}
	current.idleTimer = nil
	p.mu.Unlock()

	p.log.Debug("mcp: closing an idle server", "server", server)
	if err := release.Close(); err != nil {
		p.log.Debug("mcp: closing an idle server failed", "server", server, "error", err)
	}
	p.notify(dir, server)
}

// stopIdle cancels a pending idle stop.
func (e *entry) stopIdle() {
	if e.idleTimer != nil {
		e.idleTimer.Stop()
		e.idleTimer = nil
	}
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
	return LoadOptions{Home: p.home, CWD: dir, Trust: p.trust, Store: p.store, ExtraDeclarations: extra}
}

// Read returns one declaration as the editor sees it.
func (p *Pool) Read(dir string, scope Scope, name string) (Detail, bool) {
	return Read(p.options(dir), scope, name)
}

// Save writes one declaration and forgets what this pool knew about it, when what
// it knew stopped being true.
//
// The cached entry holds the command that was started and the tools it listed. A
// save that changed the command must drop it, or the old process keeps serving. A
// save that only moved a tool switch must keep it: switching a tool off is not a
// reason to restart a server, and dropping it would empty the editor's tool list
// until the next turn reconnected. The fingerprint covers exactly what the process
// is, so it is what decides.
func (p *Pool) Save(dir string, scope Scope, name string, declaration Declaration, fingerprint string) error {
	before, existed := p.Read(dir, scope, name)

	if err := Save(p.options(dir), scope, name, declaration, fingerprint); err != nil {
		return err
	}

	after, _ := p.Read(dir, scope, name)
	if !existed || before.Fingerprint != after.Fingerprint || after.Disabled {
		p.Invalidate(dir, name)
	} else {
		p.mu.Lock()
		if current := p.entries[key(dir, name)]; current != nil {
			current.declaration.Disabled = after.Disabled
			current.declaration.DisabledTools = after.DisabledTools
		}
		p.mu.Unlock()
	}
	return nil
}

// EnsureStarted connects a declared server so that reading it can report the tools
// it offers.
//
// A server that is switched off stays off, and one waiting for approval stays
// waiting: connecting those would turn a look at the editor into a decision the
// trust gate is there to ask for.
func (p *Pool) EnsureStarted(ctx context.Context, dir, name string) {
	for _, declaration := range p.load(dir).Declarations {
		if declaration.Name != name {
			continue
		}
		if declaration.Disabled || declaration.NeedsApproval {
			return
		}
		if err := p.Connect(ctx, dir, name); err != nil {
			// A server that will not start still has a declaration to show; the
			// dialog reports the failure through the status it already reads.
			p.log.DebugContext(ctx, "mcp: reading a declaration could not start its server", "server", name, "error", err)
		}
		return
	}
}

// Delete removes one declaration from one scope.
func (p *Pool) Delete(dir string, scope Scope, name string) error {
	if err := Delete(p.options(dir), scope, name); err != nil {
		return err
	}
	p.Invalidate(dir, name)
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
		current.stopIdle()
		cancelDial = current.dialCancel
		current.dialCancel = nil
		current.dialing = false
		current.settled = nil
		release = current.conn
		current.conn = nil
	}
	p.mu.Unlock()

	if cancelDial != nil {
		cancelDial()
	}
	if err := release.Close(); err != nil {
		p.log.Debug("mcp: closing a replaced server failed", "server", name, "error", err)
	}
}
