package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type memStore struct {
	mu       sync.Mutex
	channels map[string]ChannelConfig
	bindings map[string]Binding
}

func newMemStore() *memStore {
	return &memStore{
		channels: make(map[string]ChannelConfig),
		bindings: make(map[string]Binding),
	}
}

func (s *memStore) ListChannels() ([]ChannelConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ChannelConfig, 0, len(s.channels))
	for _, c := range s.channels {
		out = append(out, c.Clone())
	}
	return out, nil
}

func (s *memStore) GetChannel(id string) (*ChannelConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.channels[id]
	if !ok {
		return nil, ErrChannelNotFound
	}
	cp := c.Clone()
	return &cp, nil
}

func (s *memStore) CreateChannel(cfg *ChannelConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels[cfg.ID] = cfg.Clone()
	return nil
}

func (s *memStore) UpdateChannel(cfg *ChannelConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.channels[cfg.ID]; !ok {
		return ErrChannelNotFound
	}
	s.channels[cfg.ID] = cfg.Clone()
	return nil
}

func (s *memStore) DeleteChannel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.channels[id]; !ok {
		return ErrChannelNotFound
	}
	delete(s.channels, id)
	return nil
}

func (s *memStore) ListBindings(channelID string) ([]Binding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Binding, 0, len(s.bindings))
	for _, b := range s.bindings {
		if channelID == "" || b.ChannelID == channelID {
			out = append(out, b)
		}
	}
	return out, nil
}

func (s *memStore) GetBinding(channelID, scopeKey string) (*Binding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.bindings {
		if b.ChannelID == channelID && b.ScopeKey == scopeKey {
			cp := b
			return &cp, nil
		}
	}
	return nil, ErrBindingNotFound
}

func (s *memStore) GetBindingBySession(sessionID string) ([]Binding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Binding
	for _, b := range s.bindings {
		if b.SessionID == sessionID {
			out = append(out, b)
		}
	}
	return out, nil
}

func (s *memStore) UpsertBinding(b *Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, cur := range s.bindings {
		if cur.ChannelID == b.ChannelID && cur.ScopeKey == b.ScopeKey {
			b.ID = id
			s.bindings[id] = *b
			return nil
		}
	}
	if b.ID == "" {
		b.ID = NewBindingID()
	}
	s.bindings[b.ID] = *b
	return nil
}

func (s *memStore) DeleteBinding(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.bindings[id]; !ok {
		return ErrBindingNotFound
	}
	delete(s.bindings, id)
	return nil
}

func (s *memStore) DeleteBindingsByChannel(channelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, b := range s.bindings {
		if b.ChannelID == channelID {
			delete(s.bindings, id)
		}
	}
	return nil
}

type fakeBackend struct {
	mu          sync.Mutex
	defaultDir  string
	sessions    map[string]SessionSummary
	nextSession int
	prompts     []string
	pending     map[string][]PermissionPrompt
	permReplies []string
	events      chan map[string]any
}

func newFakeBackend(dir string) *fakeBackend {
	return &fakeBackend{
		defaultDir: dir,
		sessions:   make(map[string]SessionSummary),
		pending:    make(map[string][]PermissionPrompt),
		events:     make(chan map[string]any, 128),
	}
}

func (b *fakeBackend) DefaultDirectory() string { return b.defaultDir }

func (b *fakeBackend) CreateSession(_ context.Context, directory, title, modelRef string) (SessionSummary, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextSession++
	id := fmt.Sprintf("ses_%d", b.nextSession)
	if directory == "" {
		directory = b.defaultDir
	}
	s := SessionSummary{ID: id, Title: title, Directory: directory, Model: modelRef, UpdatedAt: time.Now().UnixMilli()}
	b.sessions[id] = s
	return s, nil
}

func (b *fakeBackend) GetSession(_ context.Context, sessionID string) (SessionSummary, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[sessionID]
	return s, ok, nil
}

func (b *fakeBackend) ListSessions(_ context.Context, directory string, _ int) ([]SessionSummary, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]SessionSummary, 0, len(b.sessions))
	for _, s := range b.sessions {
		if directory == "" || s.Directory == directory {
			out = append(out, s)
		}
	}
	return out, nil
}

func (b *fakeBackend) SendPrompt(_ context.Context, sessionID, text string, _ []PromptAttachment) error {
	b.mu.Lock()
	b.prompts = append(b.prompts, sessionID+":"+text)
	b.mu.Unlock()
	return nil
}

func (b *fakeBackend) InterruptSession(_ context.Context, _ string) error { return nil }

func (b *fakeBackend) SwitchModel(_ context.Context, sessionID, providerID, modelID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[sessionID]
	s.Model = providerID + "/" + modelID
	b.sessions[sessionID] = s
	return nil
}

func (b *fakeBackend) ListModels(_ context.Context) ([]ModelOption, error) {
	return []ModelOption{{ProviderID: "openai", ModelID: "gpt-5", Label: "GPT-5"}}, nil
}

func (b *fakeBackend) ReplyPermission(_ context.Context, sessionID, requestID, decision string) error {
	b.mu.Lock()
	b.permReplies = append(b.permReplies, sessionID+":"+requestID+":"+decision)
	delete(b.pending, sessionID)
	b.mu.Unlock()
	b.emit("permission.replied", map[string]any{
		"sessionID": sessionID,
		"requestID": requestID,
		"reply":     decision,
	})
	return nil
}

func (b *fakeBackend) PendingPermissions(sessionID string) []PermissionPrompt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]PermissionPrompt(nil), b.pending[sessionID]...)
}

func (b *fakeBackend) SubscribeEvents() (<-chan map[string]any, func()) {
	return b.events, func() {}
}

func (b *fakeBackend) PublishStatusChanged(_ ChannelStatus) {}

func (b *fakeBackend) emit(evType string, data map[string]any) {
	b.events <- map[string]any{"type": evType, "data": data}
}

type mockCardPlatform struct {
	mu        sync.Mutex
	onEvent   EventHandler
	replies   []OutgoingMessage
	cards     []Card
	updates   []Card
	ready     chan struct{}
	readyOnce sync.Once
}

func newMockCardPlatform() *mockCardPlatform {
	return &mockCardPlatform{ready: make(chan struct{})}
}

func (p *mockCardPlatform) Type() string { return PlatformFeishu }

func (p *mockCardPlatform) Start(ctx context.Context, onEvent EventHandler) error {
	p.mu.Lock()
	p.onEvent = onEvent
	p.mu.Unlock()
	p.readyOnce.Do(func() { close(p.ready) })
	<-ctx.Done()
	return nil
}

func (p *mockCardPlatform) Stop(_ context.Context) error  { return nil }
func (p *mockCardPlatform) Probe(_ context.Context) error { return nil }

func (p *mockCardPlatform) Reply(_ context.Context, _ ReplyContext, msg OutgoingMessage) (MessageRef, error) {
	p.mu.Lock()
	p.replies = append(p.replies, msg)
	idx := len(p.replies)
	p.mu.Unlock()
	return MessageRef{MessageID: fmt.Sprintf("reply_%d", idx)}, nil
}

func (p *mockCardPlatform) Send(_ context.Context, _ Target, msg OutgoingMessage) (MessageRef, error) {
	p.mu.Lock()
	p.replies = append(p.replies, msg)
	idx := len(p.replies)
	p.mu.Unlock()
	return MessageRef{MessageID: fmt.Sprintf("send_%d", idx)}, nil
}

func (p *mockCardPlatform) SendCard(_ context.Context, _ ReplyContext, card Card) (MessageRef, error) {
	p.mu.Lock()
	p.cards = append(p.cards, card)
	idx := len(p.cards)
	p.mu.Unlock()
	return MessageRef{MessageID: fmt.Sprintf("card_%d", idx)}, nil
}

func (p *mockCardPlatform) UpdateCard(_ context.Context, _ MessageRef, card Card) error {
	p.mu.Lock()
	p.updates = append(p.updates, card)
	p.mu.Unlock()
	return nil
}

func (p *mockCardPlatform) push(ev InboundEvent) {
	<-p.ready
	p.mu.Lock()
	cb := p.onEvent
	p.mu.Unlock()
	cb(context.Background(), ev)
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func TestSplitMessagePreservesCodeFences(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("intro\n```go\n")
	for i := range 30 {
		fmt.Fprintf(&b, "fmt.Println(%d)\n", i)
	}
	b.WriteString("```\noutro")

	chunks := SplitMessage(b.String(), 120)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if strings.Count(chunk, "```")%2 != 0 {
			t.Fatalf("chunk %d has unbalanced code fence:\n%s", i, chunk)
		}
	}
}

func TestManagerEndToEndFlowAndPermissionSync(t *testing.T) {
	t.Parallel()

	store := newMemStore()
	backend := newFakeBackend(t.TempDir())
	plat := newMockCardPlatform()
	reg := NewRegistry()
	reg.Register(PlatformFeishu, func(_ ChannelConfig) (Platform, error) { return plat, nil })

	mgr := NewManager(reg, store, backend, slog.Default())
	mgr.bridge.flushInterval = 40 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := mgr.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer mgr.Stop()

	ch, _, err := mgr.CreateChannel(ChannelConfig{
		Name:             "测试飞书",
		Platform:         PlatformFeishu,
		Enabled:          true,
		PermissionPolicy: PermPolicyAsk,
		GroupPolicy:      GroupPolicyMention,
		AllowFrom:        []string{"*"},
	})
	if err != nil {
		t.Fatalf("CreateChannel failed: %v", err)
	}

	// 1. Inbound DM message creates a session and sends a prompt.
	plat.push(InboundEvent{
		Message: &IncomingMessage{
			EventID:   "evt_1",
			MessageID: "om_1",
			ScopeKey:  "dm:u_1",
			ChatID:    "oc_1",
			UserID:    "u_1",
			Text:      "帮我查下状态",
			Reply:     ReplyContext{ChatID: "oc_1", UserID: "u_1", MessageID: "om_1"},
		},
	})

	waitUntil(t, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return len(backend.prompts) == 1
	})

	// 2. Permission asked pushes a card to IM; button click replies to permission & settles card.
	backend.mu.Lock()
	backend.pending["ses_1"] = []PermissionPrompt{{ID: "per_1", SessionID: "ses_1", Action: "shell", Resources: []string{"git status"}}}
	backend.mu.Unlock()
	backend.emit("permission.asked", map[string]any{
		"id":        "per_1",
		"sessionID": "ses_1",
		"action":    "shell",
		"resources": []string{"git status"},
	})

	waitUntil(t, 2*time.Second, func() bool {
		plat.mu.Lock()
		defer plat.mu.Unlock()
		return len(plat.cards) >= 1 && plat.cards[len(plat.cards)-1].Title == "需要权限确认"
	})

	// Click "允许一次" on the card.
	plat.push(InboundEvent{
		Action: &ActionEvent{
			EventID:  "act_1",
			ActionID: "permission",
			Value:    "perm:ses_1:per_1:once",
			UserID:   "u_1",
			ChatID:   "oc_1",
		},
	})

	waitUntil(t, 2*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return len(backend.permReplies) == 1 && backend.permReplies[0] == "ses_1:per_1:once"
	})
	waitUntil(t, 2*time.Second, func() bool {
		plat.mu.Lock()
		defer plat.mu.Unlock()
		for _, u := range plat.updates {
			if u.Title == "权限已处理" && u.Disabled {
				return true
			}
		}
		return false
	})

	// 3. Streaming text + execution.succeeded finishes the turn.
	backend.emit("session.step.started", map[string]any{"sessionID": "ses_1"})
	backend.emit("session.text.delta", map[string]any{"sessionID": "ses_1", "delta": "一切正常！"})
	backend.emit("session.text.ended", map[string]any{"sessionID": "ses_1", "text": "一切正常！"})
	backend.emit("session.execution.succeeded", map[string]any{"sessionID": "ses_1"})

	waitUntil(t, 2*time.Second, func() bool {
		plat.mu.Lock()
		defer plat.mu.Unlock()
		for _, r := range plat.replies {
			if strings.Contains(r.Text, "一切正常！") {
				return true
			}
		}
		for _, u := range plat.updates {
			if strings.Contains(u.Body, "一切正常！") && u.Header == "green" {
				return true
			}
		}
		return false
	})

	// 4. /status and /perm auto commands work without mutating channel config.
	plat.push(InboundEvent{
		Message: &IncomingMessage{
			EventID:   "evt_2",
			MessageID: "om_2",
			ScopeKey:  "dm:u_1",
			ChatID:    "oc_1",
			UserID:    "u_1",
			Text:      "/perm auto",
			Reply:     ReplyContext{ChatID: "oc_1", UserID: "u_1", MessageID: "om_2"},
		},
	})
	waitUntil(t, 2*time.Second, func() bool {
		b, bErr := store.GetBinding(ch.ID, "dm:u_1")
		return bErr == nil && b.PermissionPolicyOverride == PermPolicyAuto
	})

	// 5. Group message without mention is ignored when GroupPolicy == mention.
	plat.push(InboundEvent{
		Message: &IncomingMessage{
			EventID:   "evt_3",
			MessageID: "om_3",
			ScopeKey:  "group:oc_grp",
			ChatID:    "oc_grp",
			UserID:    "u_2",
			IsGroup:   true,
			Mentioned: false,
			Text:      "闲聊",
		},
	})
	time.Sleep(80 * time.Millisecond)
	backend.mu.Lock()
	promptCount := len(backend.prompts)
	backend.mu.Unlock()
	if promptCount != 1 {
		t.Fatalf("expected unmentioned group message to be ignored, got %d prompts", promptCount)
	}
}
