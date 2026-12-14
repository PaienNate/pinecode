package redisbox

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PaienNate/embed-redis-manager/redisui"
	"github.com/PaienNate/embed-redis-manager/redisui/goredisv9"
	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
)

// Option customizes a Manager.
type Option func(*Manager)

// WithPrefix sets the mount prefix for the embedded Redis UI (default "/redisui").
func WithPrefix(prefix string) Option {
	return func(m *Manager) {
		if strings.TrimSpace(prefix) != "" {
			m.prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
		}
	}
}

// WithVersion sets the version string displayed in the Redis UI settings panel.
func WithVersion(version string) Option {
	return func(m *Manager) {
		m.version = strings.TrimSpace(version)
	}
}

// WithSecretSync registers a callback invoked with all non-empty connection
// passwords whenever the stored connection list changes.
func WithSecretSync(fn func([]string)) Option {
	return func(m *Manager) {
		m.onSecretsChanged = fn
	}
}

// Manager owns persisted Redis connections, live go-redis v9 clients, and a
// hot-swappable embedded redisui HTTP handler.
type Manager struct {
	store            Store
	prefix           string
	version          string
	onSecretsChanged func([]string)

	mu        sync.RWMutex
	conns     map[string]Connection
	order     []string
	clients   map[string]*redis.Client
	dbClients map[string]map[int]*redis.Client
	uiHandle  *redisui.Handle

	uiHandler atomic.Pointer[http.Handler]
}

// NewManager initializes a Manager, loads existing connections from store, and
// prepares the embedded redisui HTTP handler.
func NewManager(store Store, opts ...Option) (*Manager, error) {
	m := &Manager{
		store:     store,
		prefix:    "/redisui",
		conns:     make(map[string]Connection),
		clients:   make(map[string]*redis.Client),
		dbClients: make(map[string]map[int]*redis.Client),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	if err := m.Reload(context.Background()); err != nil {
		return nil, err
	}
	return m, nil
}

// ServeHTTP routes requests under the configured prefix to the current
// embedded redisui handler.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if m == nil {
		http.NotFound(w, r)
		return
	}
	h := m.uiHandler.Load()
	if h == nil || *h == nil {
		http.NotFound(w, r)
		return
	}
	(*h).ServeHTTP(w, r)
}

// Reload re-reads all connections from Store, rebuilds go-redis clients, swaps
// the embedded redisui mux, and refreshes registered redaction secrets.
func (m *Manager) Reload(ctx context.Context) error {
	var rows []Connection
	if m.store != nil {
		var err error
		rows, err = m.store.ListConnections(ctx)
		if err != nil && !errors.Is(err, ErrStoreNotReady) {
			return err
		}
	}

	nextConns := make(map[string]Connection, len(rows))
	nextOrder := make([]string, 0, len(rows))
	nextClients := make(map[string]*redis.Client, len(rows))
	uiConns := make([]redisui.Connection, 0, len(rows))
	secrets := make([]string, 0, len(rows))

	for _, c := range rows {
		c.AIPolicy = c.EffectiveAIPolicy()
		c.DB = c.EffectiveDB()
		cli := newRedisClient(c, c.DB)
		nextConns[c.ID] = c
		nextOrder = append(nextOrder, c.ID)
		nextClients[c.ID] = cli
		uiConns = append(uiConns, redisui.Connection{
			ID:      c.ID,
			Name:    c.Name,
			Client:  goredisv9.New(cli),
			Enabled: true,
		})
		if c.Password != "" {
			secrets = append(secrets, c.Password)
		}
	}

	uiHandle, err := redisui.New(redisui.Config{
		Prefix:      m.prefix,
		Connections: uiConns,
		Version:     m.version,
	})
	if err != nil {
		for _, cli := range nextClients {
			_ = cli.Close()
		}
		return fmt.Errorf("create redisui: %w", err)
	}
	mux := http.NewServeMux()
	if err := uiHandle.Register(mux); err != nil {
		_ = uiHandle.Close()
		for _, cli := range nextClients {
			_ = cli.Close()
		}
		return fmt.Errorf("register redisui: %w", err)
	}
	var handler http.Handler = mux

	m.mu.Lock()
	oldClients := m.clients
	oldDBClients := m.dbClients
	oldHandle := m.uiHandle
	m.conns = nextConns
	m.order = nextOrder
	m.clients = nextClients
	m.dbClients = make(map[string]map[int]*redis.Client)
	m.uiHandle = uiHandle
	m.uiHandler.Store(&handler)
	m.mu.Unlock()

	if oldHandle != nil {
		_ = oldHandle.Close()
	}
	for _, cli := range oldClients {
		_ = cli.Close()
	}
	for _, perDB := range oldDBClients {
		for _, cli := range perDB {
			_ = cli.Close()
		}
	}
	if m.onSecretsChanged != nil {
		m.onSecretsChanged(secrets)
	}
	return nil
}

// Close shuts down all open go-redis client pools.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	oldClients := m.clients
	oldDBClients := m.dbClients
	oldHandle := m.uiHandle
	m.clients = make(map[string]*redis.Client)
	m.dbClients = make(map[string]map[int]*redis.Client)
	m.uiHandle = nil
	m.mu.Unlock()

	if oldHandle != nil {
		_ = oldHandle.Close()
	}

	for _, cli := range oldClients {
		_ = cli.Close()
	}
	for _, perDB := range oldDBClients {
		for _, cli := range perDB {
			_ = cli.Close()
		}
	}
	return nil
}

// List returns credential-free views of all configured Redis connections.
func (m *Manager) List(ctx context.Context) ([]ConnectionView, error) {
	if m == nil {
		return []ConnectionView{}, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ConnectionView, 0, len(m.order))
	for _, id := range m.order {
		if c, ok := m.conns[id]; ok {
			out = append(out, c.View())
		}
	}
	return out, nil
}

// Resolve locates a connection by exact ID, case-insensitive name, or address.
func (m *Manager) Resolve(_ context.Context, query string) (Connection, error) {
	if m == nil {
		return Connection{}, ErrNotFound
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return Connection{}, fmt.Errorf("%w: connection query is required", ErrInvalidInput)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if c, ok := m.conns[q]; ok {
		return c, nil
	}
	qLower := strings.ToLower(q)
	for _, id := range m.order {
		c := m.conns[id]
		if strings.ToLower(c.Name) == qLower || strings.ToLower(c.Addr) == qLower {
			return c, nil
		}
	}
	return Connection{}, fmt.Errorf("%w: %s", ErrNotFound, q)
}

// Create validates, persists, and activates a new Redis connection.
func (m *Manager) Create(ctx context.Context, c Connection) (ConnectionView, error) {
	if m == nil || m.store == nil {
		return ConnectionView{}, ErrStoreNotReady
	}
	c, err := normalizeConnection(c)
	if err != nil {
		return ConnectionView{}, err
	}
	now := time.Now().UnixMilli()
	if c.ID == "" {
		c.ID = NewID()
	}
	c.CreatedAt = now
	c.UpdatedAt = now
	if err := m.store.SaveConnection(ctx, c); err != nil {
		return ConnectionView{}, err
	}
	if err := m.Reload(ctx); err != nil {
		return ConnectionView{}, err
	}
	return c.View(), nil
}

// Update modifies an existing Redis connection and hot-reloads the UI handler.
func (m *Manager) Update(ctx context.Context, id string, patch UpdatePatch) (ConnectionView, error) {
	if m == nil || m.store == nil {
		return ConnectionView{}, ErrStoreNotReady
	}
	cur, err := m.store.GetConnection(ctx, strings.TrimSpace(id))
	if err != nil {
		return ConnectionView{}, err
	}
	if patch.Name != nil {
		cur.Name = *patch.Name
	}
	if patch.Addr != nil {
		cur.Addr = *patch.Addr
	}
	if patch.Username != nil {
		cur.Username = *patch.Username
	}
	if patch.ClearPassword {
		cur.Password = ""
	} else if patch.Password != nil && *patch.Password != "" {
		cur.Password = *patch.Password
	}
	if patch.DB != nil {
		cur.DB = *patch.DB
	}
	if patch.UseTLS != nil {
		cur.UseTLS = *patch.UseTLS
	}
	if patch.InsecureSkipVerify != nil {
		cur.InsecureSkipVerify = *patch.InsecureSkipVerify
	}
	if patch.AIPolicy != nil {
		cur.AIPolicy = *patch.AIPolicy
	}
	if patch.Note != nil {
		cur.Note = *patch.Note
	}
	cur, err = normalizeConnection(cur)
	if err != nil {
		return ConnectionView{}, err
	}
	cur.UpdatedAt = time.Now().UnixMilli()
	if err := m.store.SaveConnection(ctx, cur); err != nil {
		return ConnectionView{}, err
	}
	if err := m.Reload(ctx); err != nil {
		return ConnectionView{}, err
	}
	return cur.View(), nil
}

// Delete removes a Redis connection and hot-reloads the UI handler.
func (m *Manager) Delete(ctx context.Context, id string) error {
	if m == nil || m.store == nil {
		return ErrStoreNotReady
	}
	if err := m.store.DeleteConnection(ctx, strings.TrimSpace(id)); err != nil {
		return err
	}
	return m.Reload(ctx)
}

// Test probes connectivity to a Redis target (optionally reusing stored
// password when id is non-empty and password is omitted).
func (m *Manager) Test(ctx context.Context, id string, c Connection) (latencyMs int64, serverVersion string, err error) {
	if strings.TrimSpace(id) != "" && c.Password == "" && m != nil && m.store != nil {
		if existing, getErr := m.store.GetConnection(ctx, strings.TrimSpace(id)); getErr == nil {
			c.Password = existing.Password
		}
	}
	c, err = normalizeConnection(c)
	if err != nil {
		return 0, "", err
	}
	cli := newRedisClient(c, c.DB)
	defer func() { _ = cli.Close() }()

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	start := time.Now()
	if err := cli.Ping(probeCtx).Err(); err != nil {
		return 0, "", err
	}
	latencyMs = time.Since(start).Milliseconds()

	if info, infoErr := cli.Info(probeCtx, "server").Result(); infoErr == nil {
		for _, line := range strings.Split(info, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "redis_version:") {
				serverVersion = strings.TrimPrefix(line, "redis_version:")
				break
			}
		}
	}
	return latencyMs, serverVersion, nil
}

// Do executes a Redis command against the target connection (resolved by ID,
// name, or address). When db >= 0 and differs from the connection's default DB,
// a cached db-pinned client is used so the default pool is never mutated.
func (m *Manager) Do(ctx context.Context, query string, db int, args ...any) (any, Connection, error) {
	conn, err := m.Resolve(ctx, query)
	if err != nil {
		return nil, Connection{}, err
	}
	cli, err := m.clientFor(conn, db)
	if err != nil {
		return nil, conn, err
	}
	cmd := cli.Do(ctx, args...)
	if err := cmd.Err(); err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, conn, nil
		}
		return nil, conn, err
	}
	return cmd.Val(), conn, nil
}

func (m *Manager) clientFor(conn Connection, db int) (*redis.Client, error) {
	if db < 0 || db == conn.DB {
		m.mu.RLock()
		cli := m.clients[conn.ID]
		m.mu.RUnlock()
		if cli == nil {
			return nil, fmt.Errorf("%w: client not ready for %s", ErrNotFound, conn.ID)
		}
		return cli, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	perDB := m.dbClients[conn.ID]
	if perDB == nil {
		perDB = make(map[int]*redis.Client)
		m.dbClients[conn.ID] = perDB
	}
	if cli, ok := perDB[db]; ok {
		return cli, nil
	}
	cli := newRedisClient(conn, db)
	perDB[db] = cli
	return cli, nil
}

func normalizeConnection(c Connection) (Connection, error) {
	c.Name = strings.TrimSpace(c.Name)
	c.Addr = strings.TrimSpace(c.Addr)
	c.Username = strings.TrimSpace(c.Username)
	c.Note = strings.TrimSpace(c.Note)
	c.AIPolicy = c.EffectiveAIPolicy()
	c.DB = c.EffectiveDB()

	if c.Addr == "" {
		return Connection{}, fmt.Errorf("%w: addr is required (e.g. 127.0.0.1:6379)", ErrInvalidInput)
	}
	if !strings.Contains(c.Addr, ":") {
		c.Addr = net.JoinHostPort(c.Addr, "6379")
	}
	if c.Name == "" {
		c.Name = c.Addr
	}
	return c, nil
}

func newRedisClient(c Connection, db int) *redis.Client {
	opts := &redis.Options{
		Addr:                     c.Addr,
		Username:                 c.Username,
		Password:                 c.Password,
		DB:                       db,
		DialTimeout:              5 * time.Second,
		ReadTimeout:              10 * time.Second,
		WriteTimeout:             10 * time.Second,
		PoolSize:                 4,
		MinIdleConns:             0,
		MaxIdleConns:             2,
		MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
	}
	if c.UseTLS {
		opts.TLSConfig = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: c.InsecureSkipVerify, //nolint:gosec // user explicitly requested skipping TLS verify for self-signed Redis
		}
	}
	return redis.NewClient(opts)
}
