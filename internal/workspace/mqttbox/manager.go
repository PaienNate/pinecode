// Package mqttbox wraps github.com/PaienNate/embed-mqtt-manager/mqttui for
// PineCode, adding secret synchronization for log/LLM redaction and in-process
// programmatic access so AI tools share the exact same live MQTT sessions and
// BRIN message store as the embedded web console.
package mqttbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/PaienNate/embed-mqtt-manager/mqttui"
	"github.com/PaienNate/embed-mqtt-manager/mqttui/mqttclient"
)

// Sentinel errors returned by mqttbox operations.
var (
	ErrNotFound     = errors.New("mqtt connection not found")
	ErrInvalidInput = errors.New("invalid mqtt input")
)

// ConnectionSummary is the credential-free summary returned by mqttui.
type ConnectionSummary struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Enabled           bool   `json:"enabled"`
	Source            string `json:"source"`
	BrokerURL         string `json:"brokerUrl"`
	ClientID          string `json:"clientId"`
	Username          string `json:"username"`
	HasPassword       bool   `json:"hasPassword"`
	State             string `json:"state"`
	Connected         bool   `json:"connected"`
	SubscriptionCount int    `json:"subscriptionCount"`
	Received          uint64 `json:"received"`
}

// MessageItem represents one message returned by mqttui's history/search API.
type MessageItem struct {
	Seq       uint64 `json:"seq"`
	Timestamp int64  `json:"ts"`
	Topic     string `json:"topic"`
	Payload   string `json:"payload"`
	Text      string `json:"text"`
	QoS       byte   `json:"qos"`
	Retain    bool   `json:"retain"`
	Out       bool   `json:"out"`
	Truncated bool   `json:"truncated"`
}

// Option customizes a Manager.
type Option func(*Manager)

// WithPrefix sets the mount prefix for the embedded MQTT UI (default "/mqttui").
func WithPrefix(prefix string) Option {
	return func(m *Manager) {
		if strings.TrimSpace(prefix) != "" {
			m.prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
		}
	}
}

// WithDataDir sets the directory used for MQTT connection storage, TLS certs,
// and the BRIN message store. Empty keeps data in memory (useful for tests).
func WithDataDir(dir string) Option {
	return func(m *Manager) {
		m.dataDir = strings.TrimSpace(dir)
	}
}

// WithVersion sets the version string displayed in the embedded MQTT UI.
func WithVersion(version string) Option {
	return func(m *Manager) {
		m.version = strings.TrimSpace(version)
	}
}

// WithSecretSync registers a callback invoked with all non-empty broker
// passwords on startup and whenever connections are saved or deleted.
func WithSecretSync(fn func([]string)) Option {
	return func(m *Manager) {
		m.onSecretsChanged = fn
	}
}

// Manager hosts the embedded mqttui ServeMux and exposes in-process helpers
// for PineCode's AI tools and MCP server.
type Manager struct {
	prefix           string
	dataDir          string
	version          string
	onSecretsChanged func([]string)

	store  mqttui.Store
	handle *mqttui.Handle
	mux    *http.ServeMux
}

// NewManager initializes the embedded MQTT UI, connection file store, and
// in-process HTTP router.
func NewManager(opts ...Option) (*Manager, error) {
	m := &Manager{
		prefix:  "/mqttui",
		dataDir: "./data/mqttui",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}

	var baseStore mqttui.Store
	if m.dataDir != "" {
		fs, err := mqttui.NewFileStore(filepath.Join(m.dataDir, "connections.json"))
		if err != nil {
			return nil, fmt.Errorf("init mqtt file store: %w", err)
		}
		baseStore = fs
	}
	if baseStore != nil {
		m.store = &secretSyncStore{
			inner: baseStore,
			sync:  m.SyncSecrets,
		}
	}

	handle, err := mqttui.New(mqttui.Config{
		Prefix:  m.prefix,
		Version: m.version,
		Store:   m.store,
		DataDir: m.dataDir,
	})
	if err != nil {
		return nil, fmt.Errorf("create mqttui: %w", err)
	}
	mux := http.NewServeMux()
	if err := handle.Register(mux); err != nil {
		_ = handle.Close()
		return nil, fmt.Errorf("register mqttui: %w", err)
	}
	m.handle = handle
	m.mux = mux
	m.SyncSecrets()
	return m, nil
}

// Close gracefully disconnects all active MQTT broker sessions and flushes WAL/block stores.
func (m *Manager) Close() error {
	if m == nil || m.handle == nil {
		return nil
	}
	return m.handle.Close()
}

// ServeHTTP forwards HTTP & SockJS traffic under prefix to mqttui.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if m == nil || m.mux == nil {
		http.NotFound(w, r)
		return
	}
	m.mux.ServeHTTP(w, r)
}

// SyncSecrets collects all broker passwords from the underlying store and
// notifies the configured redactor callback.
func (m *Manager) SyncSecrets() {
	if m == nil || m.onSecretsChanged == nil || m.store == nil {
		return
	}
	conns, err := m.store.List(context.Background())
	if err != nil {
		return
	}
	secrets := make([]string, 0, len(conns))
	for _, c := range conns {
		if c.Spec.Password != "" {
			secrets = append(secrets, c.Spec.Password)
		}
	}
	m.onSecretsChanged(secrets)
}

// ListConnections returns all connections known to mqttui without passwords.
func (m *Manager) ListConnections(ctx context.Context) ([]ConnectionSummary, error) {
	if m == nil || m.mux == nil {
		return []ConnectionSummary{}, nil
	}
	var resp struct {
		Connections []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Enabled       bool   `json:"enabled"`
			Source        string `json:"source"`
			Broker        string `json:"broker"`
			ClientID      string `json:"clientId"`
			Username      string `json:"username"`
			HasPassword   bool   `json:"hasPassword"`
			State         string `json:"state"`
			Subscriptions int    `json:"subscriptions"`
			Received      uint64 `json:"received"`
		} `json:"connections"`
	}
	if err := m.callJSON(ctx, http.MethodGet, m.prefix+"/api/connections", nil, &resp); err != nil {
		return nil, err
	}
	out := make([]ConnectionSummary, 0, len(resp.Connections))
	for _, item := range resp.Connections {
		out = append(out, ConnectionSummary{
			ID:                item.ID,
			Name:              item.Name,
			Enabled:           item.Enabled,
			Source:            item.Source,
			BrokerURL:         item.Broker,
			ClientID:          item.ClientID,
			Username:          item.Username,
			HasPassword:       item.HasPassword,
			State:             item.State,
			Connected:         strings.EqualFold(item.State, "connected"),
			SubscriptionCount: item.Subscriptions,
			Received:          item.Received,
		})
	}
	return out, nil
}

// ResolveConnection finds a connection by exact ID, case-insensitive name, or broker URL.
func (m *Manager) ResolveConnection(ctx context.Context, query string) (ConnectionSummary, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return ConnectionSummary{}, fmt.Errorf("%w: connection query is required", ErrInvalidInput)
	}
	list, err := m.ListConnections(ctx)
	if err != nil {
		return ConnectionSummary{}, err
	}
	for _, c := range list {
		if c.ID == q {
			return c, nil
		}
	}
	qLower := strings.ToLower(q)
	for _, c := range list {
		if strings.ToLower(c.Name) == qLower || strings.ToLower(c.BrokerURL) == qLower {
			return c, nil
		}
	}
	return ConnectionSummary{}, fmt.Errorf("%w: %s", ErrNotFound, q)
}

// Status returns the live status snapshot of a connection.
func (m *Manager) Status(ctx context.Context, query string) (map[string]any, ConnectionSummary, error) {
	conn, err := m.ResolveConnection(ctx, query)
	if err != nil {
		return nil, ConnectionSummary{}, err
	}
	var out map[string]any
	if err := m.callJSON(ctx, http.MethodGet, m.prefix+"/api/mqtt/"+url.PathEscape(conn.ID)+"/status", nil, &out); err != nil {
		return nil, conn, err
	}
	return out, conn, nil
}

// Connect establishes a broker session for the target connection if not already connected.
func (m *Manager) Connect(ctx context.Context, query string) (map[string]any, ConnectionSummary, error) {
	conn, err := m.ResolveConnection(ctx, query)
	if err != nil {
		return nil, ConnectionSummary{}, err
	}
	var res struct {
		OK     bool           `json:"ok"`
		Error  string         `json:"error"`
		Status map[string]any `json:"status"`
	}
	if err := m.callJSON(ctx, http.MethodPost, m.prefix+"/api/mqtt/"+url.PathEscape(conn.ID)+"/connect", map[string]any{}, &res); err != nil {
		return nil, conn, err
	}
	if !res.OK {
		if res.Error == "" {
			res.Error = "mqtt connect failed"
		}
		return res.Status, conn, errors.New(res.Error)
	}
	return res.Status, conn, nil
}

// Subscribe subscribes the target connection to a topic filter (auto-connecting if needed).
func (m *Manager) Subscribe(ctx context.Context, query, topic string, qos byte) (map[string]any, ConnectionSummary, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return nil, ConnectionSummary{}, fmt.Errorf("%w: topic is required", ErrInvalidInput)
	}
	if qos > 2 {
		qos = 0
	}
	conn, err := m.ResolveConnection(ctx, query)
	if err != nil {
		return nil, ConnectionSummary{}, err
	}
	if !conn.Connected {
		if _, _, err := m.Connect(ctx, conn.ID); err != nil {
			return nil, conn, err
		}
	}
	body := map[string]any{
		"topics": []mqttclient.TopicFilter{{Topic: topic, QoS: qos}},
	}
	var out map[string]any
	if err := m.callJSON(ctx, http.MethodPost, m.prefix+"/api/mqtt/"+url.PathEscape(conn.ID)+"/subscribe", body, &out); err != nil {
		return nil, conn, err
	}
	return out, conn, nil
}

// Publish sends one MQTT message through the target connection (auto-connecting if needed).
func (m *Manager) Publish(ctx context.Context, query, topic, payload, encoding string, qos byte, retain bool) (ConnectionSummary, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return ConnectionSummary{}, fmt.Errorf("%w: topic is required", ErrInvalidInput)
	}
	if encoding == "" {
		encoding = "utf8"
	}
	if qos > 2 {
		qos = 0
	}
	conn, err := m.ResolveConnection(ctx, query)
	if err != nil {
		return ConnectionSummary{}, err
	}
	if !conn.Connected {
		if _, _, err := m.Connect(ctx, conn.ID); err != nil {
			return conn, err
		}
	}
	body := map[string]any{
		"topic":    topic,
		"payload":  payload,
		"encoding": encoding,
		"qos":      qos,
		"retain":   retain,
	}
	var out map[string]any
	if err := m.callJSON(ctx, http.MethodPost, m.prefix+"/api/mqtt/"+url.PathEscape(conn.ID)+"/publish", body, &out); err != nil {
		return conn, err
	}
	return conn, nil
}

// SearchMessages retrieves recent or filtered messages from mqttui's BRIN store.
func (m *Manager) SearchMessages(ctx context.Context, query, topicFilter, payloadFilter string, limit int) ([]MessageItem, ConnectionSummary, error) {
	conn, err := m.ResolveConnection(ctx, query)
	if err != nil {
		return nil, ConnectionSummary{}, err
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	params := url.Values{}
	params.Set("limit", strconv.Itoa(limit))
	endpoint := m.prefix + "/api/mqtt/" + url.PathEscape(conn.ID) + "/messages"
	if strings.TrimSpace(topicFilter) != "" || strings.TrimSpace(payloadFilter) != "" {
		endpoint += "/search"
		if strings.TrimSpace(topicFilter) != "" {
			params.Set("topic", strings.TrimSpace(topicFilter))
		}
		if strings.TrimSpace(payloadFilter) != "" {
			params.Set("payload", strings.TrimSpace(payloadFilter))
		}
	}
	var res struct {
		Messages []MessageItem `json:"messages"`
	}
	if err := m.callJSON(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil, &res); err != nil {
		return nil, conn, err
	}
	return res.Messages, conn, nil
}

func (m *Manager) callJSON(ctx context.Context, method, target string, payload any, dst any) error {
	var bodyReader *bytes.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	m.mux.ServeHTTP(rec, req)
	resp := rec.Result()
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		var errBody struct {
			Error string `json:"error"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&errBody); err == nil && errBody.Error != "" {
			return errors.New(errBody.Error)
		}
		return fmt.Errorf("mqttui %s %s: status %d", method, target, resp.StatusCode)
	}
	if dst == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

type secretSyncStore struct {
	inner mqttui.Store
	sync  func()
}

func (s *secretSyncStore) List(ctx context.Context) ([]mqttui.Connection, error) {
	return s.inner.List(ctx)
}

func (s *secretSyncStore) Get(ctx context.Context, id string) (mqttui.Connection, error) {
	return s.inner.Get(ctx, id)
}

func (s *secretSyncStore) Put(ctx context.Context, c mqttui.Connection) error {
	err := s.inner.Put(ctx, c)
	if err == nil && s.sync != nil {
		s.sync()
	}
	return err
}

func (s *secretSyncStore) Delete(ctx context.Context, id string) error {
	err := s.inner.Delete(ctx, id)
	if err == nil && s.sync != nil {
		s.sync()
	}
	return err
}
