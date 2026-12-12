package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"auth/internal/host/kvstore"
)

const (
	dedupTTL       = 10 * time.Minute
	maxDedupItems  = 4096
	dedupKeyPrefix = "gw:dedup:"
)

type dedupCache struct {
	mu    sync.Mutex
	items map[string]time.Time
	kv    kvstore.Store
}

func newDedupCache() *dedupCache {
	return &dedupCache{items: make(map[string]time.Time)}
}

func (d *dedupCache) SetStore(store kvstore.Store) {
	d.mu.Lock()
	d.kv = store
	d.mu.Unlock()
}

// SeenOrMark returns true if key was seen within dedupTTL, otherwise records it.
func (d *dedupCache) SeenOrMark(key string) bool {
	if key == "" {
		return false
	}
	d.mu.Lock()
	store := d.kv
	d.mu.Unlock()

	if store != nil {
		if created, err := store.SetNX(dedupKeyPrefix+key, []byte("1"), dedupTTL); err == nil {
			return !created
		}
	}

	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if exp, ok := d.items[key]; ok && now.Before(exp) {
		return true
	}
	if len(d.items) >= maxDedupItems {
		for k, exp := range d.items {
			if !now.Before(exp) {
				delete(d.items, k)
			}
		}
	}
	d.items[key] = now.Add(dedupTTL)
	return false
}

type channelRunner struct {
	mu       sync.RWMutex
	cfg      ChannelConfig
	platform Platform
	status   ChannelStatus
	cancel   context.CancelFunc
	done     chan struct{}
}

func (r *channelRunner) config() ChannelConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg.Clone()
}

func (r *channelRunner) snapshotStatus() ChannelStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.status
}

func (r *channelRunner) setStatus(state, lastErr string) ChannelStatus {
	now := time.Now().UnixMilli()
	r.mu.Lock()
	r.status.State = state
	r.status.LastError = lastErr
	r.status.UpdatedAt = now
	if state == StateConnected {
		r.status.ConnectedAt = now
		r.status.LastError = ""
	}
	if state == StateStopped {
		r.status.ConnectedAt = 0
	}
	snap := r.status
	r.mu.Unlock()
	return snap
}

// Manager coordinates all configured IM gateway channels, routing, and event bridging.
type Manager struct {
	registry *Registry
	store    Store
	backend  Backend
	logger   *slog.Logger
	bridge   *eventBridge
	dedup    *dedupCache

	mu      sync.RWMutex
	lifeCtx context.Context
	runners map[string]*channelRunner
}

// NewManager constructs a Gateway Manager.
func NewManager(registry *Registry, store Store, backend Backend, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{
		registry: registry,
		store:    store,
		backend:  backend,
		logger:   logger,
		dedup:    newDedupCache(),
		runners:  make(map[string]*channelRunner),
	}
	m.bridge = newEventBridge(m, logger)
	return m
}

// SetDedupStore injects a persistent KV/TTL store for cross-restart message
// deduplication. When nil, dedup stays purely in-memory.
func (m *Manager) SetDedupStore(store kvstore.Store) {
	if m == nil || m.dedup == nil {
		return
	}
	m.dedup.SetStore(store)
}

// Start initializes the event bridge and starts every enabled channel persisted in Store.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.lifeCtx = ctx
	m.mu.Unlock()

	m.bridge.start(ctx)

	channels, err := m.store.ListChannels()
	if err != nil {
		return err
	}
	for _, ch := range channels {
		if ch.Enabled {
			if startErr := m.startRunner(ch); startErr != nil {
				m.logger.WarnContext(ctx, "gateway channel failed to start on boot", "id", ch.ID, "platform", ch.Platform, "err", startErr)
			}
		}
	}
	return nil
}

// Stop gracefully stops all running platform adapters and the event bridge.
func (m *Manager) Stop() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.runners))
	for id := range m.runners {
		ids = append(ids, id)
	}
	m.mu.Unlock()

	for _, id := range ids {
		m.stopRunner(id)
	}
	m.bridge.stop()
}

// ListChannels returns all persisted channels together with live runtime status.
func (m *Manager) ListChannels() ([]ChannelConfig, map[string]ChannelStatus, error) {
	channels, err := m.store.ListChannels()
	if err != nil {
		return nil, nil, err
	}
	bindings, _ := m.store.ListBindings("")
	counts := make(map[string]int, len(channels))
	for _, b := range bindings {
		counts[b.ChannelID]++
	}

	statuses := make(map[string]ChannelStatus, len(channels))
	m.mu.RLock()
	for _, ch := range channels {
		st := ChannelStatus{
			ChannelID:      ch.ID,
			Platform:       ch.Platform,
			State:          StateStopped,
			UpdatedAt:      ch.TimeUpdated,
			ActiveBindings: counts[ch.ID],
		}
		if r, ok := m.runners[ch.ID]; ok {
			st = r.snapshotStatus()
			st.ActiveBindings = counts[ch.ID]
		}
		statuses[ch.ID] = st
	}
	m.mu.RUnlock()
	return channels, statuses, nil
}

// GetChannel returns one channel and its current runtime status.
func (m *Manager) GetChannel(id string) (*ChannelConfig, ChannelStatus, error) {
	ch, err := m.store.GetChannel(id)
	if err != nil {
		return nil, ChannelStatus{}, err
	}
	bindings, _ := m.store.ListBindings(id)
	st := ChannelStatus{
		ChannelID:      ch.ID,
		Platform:       ch.Platform,
		State:          StateStopped,
		UpdatedAt:      ch.TimeUpdated,
		ActiveBindings: len(bindings),
	}
	m.mu.RLock()
	if r, ok := m.runners[id]; ok {
		st = r.snapshotStatus()
		st.ActiveBindings = len(bindings)
	}
	m.mu.RUnlock()
	return ch, st, nil
}

// CreateChannel validates, persists, and optionally starts a new channel.
func (m *Manager) CreateChannel(cfg ChannelConfig) (*ChannelConfig, ChannelStatus, error) {
	cfg = cfg.Normalized()
	if err := m.validateConfig(cfg); err != nil {
		return nil, ChannelStatus{}, err
	}
	now := time.Now().UnixMilli()
	if cfg.ID == "" {
		cfg.ID = NewChannelID()
	}
	cfg.TimeCreated = now
	cfg.TimeUpdated = now

	if err := m.store.CreateChannel(&cfg); err != nil {
		return nil, ChannelStatus{}, err
	}
	if cfg.Enabled {
		_ = m.startRunner(cfg)
	}
	return m.GetChannel(cfg.ID)
}

// UpdateChannel merges updates into an existing channel, preserving omitted secrets,
// and hot-restarts the channel if enabled.
func (m *Manager) UpdateChannel(id string, patch ChannelConfig) (*ChannelConfig, ChannelStatus, error) {
	existing, err := m.store.GetChannel(id)
	if err != nil {
		return nil, ChannelStatus{}, err
	}
	merged := existing.Clone()
	if name := strings.TrimSpace(patch.Name); name != "" {
		merged.Name = name
	}
	if plat := strings.ToLower(strings.TrimSpace(patch.Platform)); plat != "" {
		merged.Platform = plat
	}
	merged.Enabled = patch.Enabled
	merged.DefaultDirectory = patch.DefaultDirectory
	merged.DefaultModel = patch.DefaultModel
	if patch.PermissionPolicy != "" {
		merged.PermissionPolicy = patch.PermissionPolicy
	}
	if patch.GroupPolicy != "" {
		merged.GroupPolicy = patch.GroupPolicy
	}
	if patch.AllowFrom != nil {
		merged.AllowFrom = patch.AllowFrom
	}
	if patch.Options != nil {
		merged.Options = patch.Options
	}
	// Preserve existing secrets when caller sends empty string for a credential key.
	if patch.Credentials != nil {
		if merged.Credentials == nil {
			merged.Credentials = map[string]string{}
		}
		for k, v := range patch.Credentials {
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				merged.Credentials[k] = trimmed
			}
		}
	}
	merged = merged.Normalized()
	if err := m.validateConfig(merged); err != nil {
		return nil, ChannelStatus{}, err
	}
	merged.TimeUpdated = time.Now().UnixMilli()

	if err := m.store.UpdateChannel(&merged); err != nil {
		return nil, ChannelStatus{}, err
	}
	m.stopRunner(id)
	if merged.Enabled {
		_ = m.startRunner(merged)
	}
	return m.GetChannel(id)
}

// DeleteChannel stops the runner and removes the channel and its bindings.
func (m *Manager) DeleteChannel(id string) error {
	if _, err := m.store.GetChannel(id); err != nil {
		return err
	}
	m.stopRunner(id)
	_ = m.store.DeleteBindingsByChannel(id)
	return m.store.DeleteChannel(id)
}

// StartChannel marks a channel enabled and launches its runner.
func (m *Manager) StartChannel(id string) (ChannelStatus, error) {
	ch, err := m.store.GetChannel(id)
	if err != nil {
		return ChannelStatus{}, err
	}
	if !ch.Enabled {
		ch.Enabled = true
		ch.TimeUpdated = time.Now().UnixMilli()
		if err := m.store.UpdateChannel(ch); err != nil {
			return ChannelStatus{}, err
		}
	}
	if err := m.startRunner(*ch); err != nil {
		return ChannelStatus{}, err
	}
	_, st, err := m.GetChannel(id)
	return st, err
}

// StopChannel marks a channel disabled and stops its runner.
func (m *Manager) StopChannel(id string) (ChannelStatus, error) {
	ch, err := m.store.GetChannel(id)
	if err != nil {
		return ChannelStatus{}, err
	}
	if ch.Enabled {
		ch.Enabled = false
		ch.TimeUpdated = time.Now().UnixMilli()
		if err := m.store.UpdateChannel(ch); err != nil {
			return ChannelStatus{}, err
		}
	}
	m.stopRunner(id)
	_, st, err := m.GetChannel(id)
	return st, err
}

// TestChannel probes connectivity for a saved channel ID or an unsaved draft config.
func (m *Manager) TestChannel(ctx context.Context, id string, draft *ChannelConfig) error {
	var cfg ChannelConfig
	if id != "" {
		saved, err := m.store.GetChannel(id)
		if err != nil {
			return err
		}
		cfg = saved.Clone()
	}
	if draft != nil {
		if draft.Platform != "" {
			cfg.Platform = draft.Platform
		}
		if draft.Options != nil {
			cfg.Options = draft.Options
		}
		if draft.Credentials != nil {
			if cfg.Credentials == nil {
				cfg.Credentials = map[string]string{}
			}
			for k, v := range draft.Credentials {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					cfg.Credentials[k] = trimmed
				}
			}
		}
	}
	cfg = cfg.Normalized()
	if err := m.validateConfig(cfg); err != nil {
		return err
	}
	plat, err := m.registry.Create(cfg)
	if err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return plat.Probe(probeCtx)
}

// ListBindings returns persisted chat-to-session bindings (optionally filtered by channelID).
func (m *Manager) ListBindings(channelID string) ([]Binding, error) {
	return m.store.ListBindings(channelID)
}

// DeleteBinding removes one chat-to-session binding without deleting the underlying PineCode session.
func (m *Manager) DeleteBinding(id string) error {
	return m.store.DeleteBinding(id)
}

// HandleWebhook dispatches an incoming HTTP webhook (e.g. QQ Official Bot Webhook mode)
// to the matching running channel adapter.
func (m *Manager) HandleWebhook(channelID string, w http.ResponseWriter, r *http.Request) error {
	m.mu.RLock()
	runner, ok := m.runners[channelID]
	m.mu.RUnlock()
	if !ok || runner == nil {
		return ErrChannelNotFound
	}
	receiver, ok := runner.platform.(WebhookReceiver)
	if !ok {
		return ErrWebhookNotSupported
	}
	receiver.HandleWebhook(w, r)
	return nil
}

// GenerateShareLink mints a platform-native bot invite/chat URL for channelID if supported.
func (m *Manager) GenerateShareLink(ctx context.Context, channelID string) (string, error) {
	var plat Platform
	m.mu.RLock()
	if runner, ok := m.runners[channelID]; ok && runner != nil {
		plat = runner.platform
	}
	m.mu.RUnlock()
	if plat == nil {
		ch, err := m.store.GetChannel(channelID)
		if err != nil {
			return "", err
		}
		created, err := m.registry.Create(*ch)
		if err != nil {
			return "", err
		}
		plat = created
	}
	gen, ok := plat.(ShareLinkGenerator)
	if !ok {
		return "", ErrShareNotSupported
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return gen.GenerateShareLink(callCtx)
}

func (m *Manager) validateConfig(cfg ChannelConfig) error {
	if cfg.Name == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidConfig)
	}
	if !m.registry.Has(cfg.Platform) {
		return fmt.Errorf("%w: %s", ErrUnsupportedPlatform, cfg.Platform)
	}
	// Let platform factory validate credentials/options eagerly.
	if _, err := m.registry.Create(cfg); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	return nil
}

func (m *Manager) startRunner(cfg ChannelConfig) error {
	m.stopRunner(cfg.ID)

	plat, err := m.registry.Create(cfg)
	if err != nil {
		return err
	}

	m.mu.RLock()
	parentCtx := m.lifeCtx
	m.mu.RUnlock()
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	runCtx, cancel := context.WithCancel(parentCtx)

	runner := &channelRunner{
		cfg:      cfg.Clone(),
		platform: plat,
		status: ChannelStatus{
			ChannelID: cfg.ID,
			Platform:  cfg.Platform,
			State:     StateConnecting,
			UpdatedAt: time.Now().UnixMilli(),
		},
		cancel: cancel,
		done:   make(chan struct{}),
	}

	m.mu.Lock()
	m.runners[cfg.ID] = runner
	m.mu.Unlock()

	m.publishStatus(runner.snapshotStatus())

	go m.runLoop(runCtx, runner)
	return nil
}

func (m *Manager) stopRunner(id string) {
	m.mu.Lock()
	runner, ok := m.runners[id]
	if ok {
		delete(m.runners, id)
	}
	m.mu.Unlock()
	if !ok || runner == nil {
		return
	}

	runner.cancel()
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = runner.platform.Stop(stopCtx)
	<-runner.done
	m.publishStatus(runner.setStatus(StateStopped, ""))
}

func (m *Manager) runLoop(ctx context.Context, runner *channelRunner) {
	defer close(runner.done)

	backoff := 2 * time.Second
	const maxBackoff = 60 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		m.publishStatus(runner.setStatus(StateConnecting, ""))

		onEvent := func(evCtx context.Context, ev InboundEvent) {
			go m.handleInbound(evCtx, runner, ev)
		}

		// Mark connected once Start doesn't immediately error; adapters that block inside Start
		// run until disconnected, so we mark connected after a brief grace window if still running.
		started := make(chan struct{})
		go func() {
			select {
			case <-started:
				return
			case <-ctx.Done():
				return
			case <-time.After(1500 * time.Millisecond):
				if runner.snapshotStatus().State == StateConnecting {
					m.publishStatus(runner.setStatus(StateConnected, ""))
				}
			}
		}()

		err := runner.platform.Start(ctx, onEvent)
		close(started)

		if ctx.Err() != nil {
			return
		}
		if err == nil {
			// Adapter returned cleanly (e.g. non-blocking webhook listener); keep connected until canceled.
			m.publishStatus(runner.setStatus(StateConnected, ""))
			<-ctx.Done()
			return
		}

		m.logger.WarnContext(ctx, "gateway platform disconnected", "channel", runner.cfg.ID, "platform", runner.cfg.Platform, "err", err)
		m.publishStatus(runner.setStatus(StateError, err.Error()))

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (m *Manager) publishStatus(st ChannelStatus) {
	if m.backend != nil {
		m.backend.PublishStatusChanged(st)
	}
}

func (m *Manager) handleInbound(ctx context.Context, runner *channelRunner, ev InboundEvent) {
	cfg := runner.config()

	if ev.Action != nil {
		m.handleAction(ctx, runner, cfg, ev.Action)
		return
	}
	msg := ev.Message
	if msg == nil {
		return
	}

	// Deduplicate by EventID or MessageID.
	dedupKey := msg.EventID
	if dedupKey == "" {
		dedupKey = msg.MessageID
	}
	if dedupKey != "" && m.dedup.SeenOrMark(cfg.ID+":"+dedupKey) {
		return
	}

	// Enforce group chat policy.
	if msg.IsGroup {
		switch cfg.GroupPolicy {
		case GroupPolicyDisabled:
			return
		case GroupPolicyMention:
			if !msg.Mentioned {
				return
			}
		}
	}

	// Enforce allowlist.
	if !cfg.IsAllowed(msg.UserID, msg.ChatID) {
		m.logger.InfoContext(ctx, "gateway message ignored by allowlist", "channel", cfg.ID, "user", msg.UserID, "chat", msg.ChatID)
		return
	}

	// Fill standard ReplyContext defaults.
	if msg.Reply.ChannelID == "" {
		msg.Reply.ChannelID = cfg.ID
	}
	if msg.Reply.Platform == "" {
		msg.Reply.Platform = cfg.Platform
	}
	if msg.Reply.ScopeKey == "" {
		msg.Reply.ScopeKey = msg.ScopeKey
	}

	binding, err := m.store.GetBinding(cfg.ID, msg.ScopeKey)
	if err != nil && !errors.Is(err, ErrBindingNotFound) {
		m.logger.WarnContext(ctx, "gateway lookup binding failed", "channel", cfg.ID, "scope", msg.ScopeKey, "err", err)
	}

	if handled, replyText := m.tryHandleCommand(ctx, runner, msg, binding); handled {
		if replyText != "" {
			replyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			_, _ = runner.platform.Reply(replyCtx, msg.Reply, OutgoingMessage{Text: replyText, Markdown: true})
		}
		return
	}

	if strings.TrimSpace(msg.Text) == "" && len(msg.Attachments) == 0 {
		return
	}

	ensured, err := m.ensureBinding(ctx, cfg, msg, binding)
	if err != nil {
		replyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, _ = runner.platform.Reply(replyCtx, msg.Reply, OutgoingMessage{Text: fmt.Sprintf("创建会话失败：%v", err)})
		return
	}

	attachments := m.downloadAttachments(ctx, runner.platform, msg.Attachments)

	turn := &activeTurn{
		channelID:        cfg.ID,
		sessionID:        ensured.SessionID,
		reply:            msg.Reply.Clone(),
		platform:         runner.platform,
		permissionPolicy: effectivePermissionPolicy(cfg, ensured),
		streamPreview:    cfg.OptionBool("streamPreview", true),
	}
	m.bridge.attachTurn(turn)

	promptText := strings.TrimSpace(msg.Text)
	if promptText == "" && len(attachments) > 0 {
		promptText = "请查看我发送的附件。"
	}

	if err := m.backend.SendPrompt(ctx, ensured.SessionID, promptText, attachments); err != nil {
		m.bridge.detachTurn(ensured.SessionID, turn)
		replyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, _ = runner.platform.Reply(replyCtx, msg.Reply, OutgoingMessage{Text: fmt.Sprintf("发送消息失败：%v", err)})
	}
}

func (m *Manager) handleAction(ctx context.Context, runner *channelRunner, cfg ChannelConfig, act *ActionEvent) {
	if act.EventID != "" && m.dedup.SeenOrMark(cfg.ID+":act:"+act.EventID) {
		return
	}
	if !cfg.IsAllowed(act.UserID, act.ChatID) {
		return
	}
	sessionID, requestID, decision, ok := parsePermissionActionValue(act.Value)
	if !ok {
		return
	}
	if err := m.backend.ReplyPermission(ctx, sessionID, requestID, decision); err != nil {
		m.logger.WarnContext(ctx, "gateway card permission reply failed", "channel", cfg.ID, "req", requestID, "err", err)
		if act.Reply.ChatID != "" || act.Reply.MessageID != "" {
			replyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_, _ = runner.platform.Reply(replyCtx, act.Reply, OutgoingMessage{Text: fmt.Sprintf("权限处理失败（可能已在 Web UI 处理）：%v", err)})
		}
	}
}

func (m *Manager) ensureBinding(ctx context.Context, cfg ChannelConfig, msg *IncomingMessage, existing *Binding) (*Binding, error) {
	if existing != nil && existing.SessionID != "" {
		if summary, ok, err := m.backend.GetSession(ctx, existing.SessionID); err == nil && ok {
			existing.Directory = summary.Directory
			existing.LastActiveAt = time.Now().UnixMilli()
			if msg.ChatTitle != "" {
				existing.ChatTitle = msg.ChatTitle
			}
			_ = m.store.UpsertBinding(existing)
			return existing, nil
		}
	}

	dir := m.effectiveDir(cfg, existing)
	summary, err := m.backend.CreateSession(ctx, dir, defaultSessionTitle(cfg, msg), cfg.DefaultModel)
	if err != nil {
		return nil, err
	}
	updated := nextBinding(cfg.ID, msg, existing, summary.ID, summary.Directory)
	if err := m.store.UpsertBinding(&updated); err != nil {
		return nil, err
	}
	return &updated, nil
}

func (m *Manager) effectiveDir(cfg ChannelConfig, binding *Binding) string {
	if binding != nil && strings.TrimSpace(binding.Directory) != "" {
		return binding.Directory
	}
	if strings.TrimSpace(cfg.DefaultDirectory) != "" {
		return cfg.DefaultDirectory
	}
	if m.backend != nil {
		return m.backend.DefaultDirectory()
	}
	return ""
}

func (m *Manager) downloadAttachments(ctx context.Context, plat Platform, in []IncomingAttachment) []PromptAttachment {
	if len(in) == 0 {
		return nil
	}
	dl, hasDL := plat.(MediaDownloader)
	out := make([]PromptAttachment, 0, len(in))
	for _, att := range in {
		data := att.Data
		mime := att.MimeType
		if len(data) == 0 && hasDL {
			dlCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			fetched, fetchedMime, err := dl.DownloadMedia(dlCtx, att)
			cancel()
			if err != nil {
				m.logger.WarnContext(ctx, "gateway media download failed", "name", att.Name, "err", err)
				continue
			}
			data = fetched
			if fetchedMime != "" {
				mime = fetchedMime
			}
		}
		if len(data) == 0 {
			continue
		}
		name := att.Name
		if name == "" {
			name = "attachment"
		}
		if mime == "" {
			mime = "application/octet-stream"
		}
		out = append(out, PromptAttachment{
			Name:     name,
			MimeType: mime,
			Data:     data,
		})
	}
	return out
}

// NewChannelID mints a stable gateway channel identifier.
func NewChannelID() string {
	return mintGatewayID("gwc_")
}

// NewBindingID mints a stable gateway binding identifier.
func NewBindingID() string {
	return mintGatewayID("gwb_")
}

func mintGatewayID(prefix string) string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(buf[:])
}
