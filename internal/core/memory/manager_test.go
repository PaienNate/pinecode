package memory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"auth/internal/security/redact"
)

type memTestStore struct {
	mu        sync.Mutex
	items     map[string]Item
	proposals map[string]Proposal
	runs      map[string]Run
}

func newMemTestStore() *memTestStore {
	return &memTestStore{
		items:     make(map[string]Item),
		proposals: make(map[string]Proposal),
		runs:      make(map[string]Run),
	}
}

func (s *memTestStore) ListItems(_ context.Context, filter ListFilter) ([]Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Item, 0, len(s.items))
	for _, it := range s.items {
		if filter.Scope != "" && it.Scope != filter.Scope {
			continue
		}
		if filter.ProjectID != "" && filter.Scope == ScopeProject && it.ProjectID != filter.ProjectID {
			continue
		}
		if filter.Tier != "" && it.Tier != filter.Tier {
			continue
		}
		if filter.Kind != "" && it.Kind != filter.Kind {
			continue
		}
		if filter.Status != "" && it.Status != filter.Status {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

func (s *memTestStore) GetItem(_ context.Context, id string) (*Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return nil, nil
	}
	cp := it
	return &cp, nil
}

func (s *memTestStore) UpsertItem(_ context.Context, item Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[item.ID] = item
	return nil
}

func (s *memTestStore) DeleteItem(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
	return nil
}

func (s *memTestStore) RecordHit(_ context.Context, id string, recalledAt int64, strength float64) error {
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

func (s *memTestStore) ListProposals(_ context.Context, status string, _ int) ([]Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Proposal
	for _, p := range s.proposals {
		if status != "" && p.Status != status {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *memTestStore) GetProposal(_ context.Context, id string) (*Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.proposals[id]
	if !ok {
		return nil, nil
	}
	cp := p
	return &cp, nil
}

func (s *memTestStore) UpsertProposal(_ context.Context, prop Proposal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.proposals[prop.ID] = prop
	return nil
}

func (s *memTestStore) ListRuns(_ context.Context, _ int) ([]Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Run, 0, len(s.runs))
	for _, r := range s.runs {
		out = append(out, r)
	}
	return out, nil
}

func (s *memTestStore) UpsertRun(_ context.Context, run Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[run.ID] = run
	return nil
}

func (s *memTestStore) LastSuccessfulRun(_ context.Context) (*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var latest *Run
	for _, r := range s.runs {
		if r.Status != "succeeded" {
			continue
		}
		if latest == nil || r.FinishedAt > latest.FinishedAt {
			cp := r
			latest = &cp
		}
	}
	return latest, nil
}

func TestCJKTwoCharAndMixedCodeRecall(t *testing.T) {
	t.Parallel()

	store := newMemTestStore()
	mgr := NewManager(store, DefaultConfig)
	ctx := context.Background()

	_, err := mgr.Create(ctx, CreateInput{
		Scope:      ScopeGlobal,
		Kind:       KindDecision,
		Title:      "前端四层状态边界",
		Content:    "请求状态一律用 @tanstack/solid-query，禁止引入 XState。",
		Tags:       []string{"前端", "solid-query"},
		Importance: 0.9,
	})
	if err != nil {
		t.Fatalf("create 1: %v", err)
	}
	_, err = mgr.Create(ctx, CreateInput{
		Scope:      ScopeGlobal,
		Kind:       KindWorkflow,
		Title:      "本机部署压缩习惯",
		Content:    "更新本机 pinecode 二进制时记得先用 upx -9 压缩，并开启回环代理脱敏。",
		Tags:       []string{"部署", "脱敏"},
		Importance: 0.85,
	})
	if err != nil {
		t.Fatalf("create 2: %v", err)
	}

	// 2-char Chinese query ("脱敏") that SQLite trigram / unicode61 would completely miss!
	hits, err := mgr.Recall(ctx, RecallQuery{Query: "脱敏", Limit: 5, RecordHit: true})
	if err != nil {
		t.Fatalf("recall 脱敏: %v", err)
	}
	if len(hits) != 1 || hits[0].Item.Title != "本机部署压缩习惯" {
		t.Fatalf("expected 脱敏 to hit deployment memory, got %+v", hits)
	}
	if hits[0].Item.RecallCount != 1 {
		t.Fatalf("expected recall count incremented to 1, got %d", hits[0].Item.RecallCount)
	}

	// Mixed Chinese + code identifier query.
	hits2, err := mgr.Recall(ctx, RecallQuery{Query: "前端 solid-query", Limit: 5})
	if err != nil {
		t.Fatalf("recall mixed: %v", err)
	}
	if len(hits2) == 0 || hits2[0].Item.Title != "前端四层状态边界" {
		t.Fatalf("expected mixed query to rank frontend memory first, got %+v", hits2)
	}

	// Chinese token estimation should exceed naive ASCII len/4.
	zhTokens := EstimateTokens("请求状态一律用纯函数")
	if zhTokens < 12 {
		t.Fatalf("expected CJK token estimate >= 12 for 10 Chinese chars, got %d", zhTokens)
	}
}

func TestWeightDecayVeracityAndChineseEmbeddingHybrid(t *testing.T) {
	t.Parallel()

	var sawQueryPrefix bool
	var sawDocWithoutPrefix bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input any `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var texts []string
		switch v := req.Input.(type) {
		case string:
			texts = []string{v}
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok {
					texts = append(texts, s)
				}
			}
		}
		data := make([]map[string]any, len(texts))
		for i, text := range texts {
			if strings.HasPrefix(text, "Instruct:") {
				sawQueryPrefix = true
			} else {
				sawDocWithoutPrefix = true
			}
			// Simulate Chinese semantic similarity: "体积瘦身" and "upx -9" share vector [1, 0].
			vec := []float32{0.0, 1.0}
			if strings.Contains(text, "upx") || strings.Contains(text, "瘦身") {
				vec = []float32{1.0, 0.0}
			}
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.EmbeddingEnabled = true
	cfg.EmbeddingURL = srv.URL
	cfg.EmbeddingModel = "qwen3-embedding"
	cfg.EmbeddingQueryPrefix = "Instruct: 检索记忆\nQuery: "

	store := newMemTestStore()
	mgr := NewManager(store, func() Config { return cfg })
	ctx := context.Background()

	_, err := mgr.Create(ctx, CreateInput{
		Scope:      ScopeGlobal,
		Kind:       KindWorkflow,
		Title:      "二进制打包命令",
		Content:    "编译后执行 upx -9。",
		Importance: 0.85,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Zero lexical overlap ("体积瘦身" vs "upx -9"), recalled purely by Chinese embedding!
	hits, err := mgr.Recall(ctx, RecallQuery{Query: "怎么给编译产物做体积瘦身", Limit: 5})
	if err != nil {
		t.Fatalf("hybrid recall: %v", err)
	}
	if len(hits) != 1 || hits[0].VectorScore < 0.99 {
		t.Fatalf("expected vector hit with cosine ~1.0, got %+v", hits)
	}
	if !sawQueryPrefix || !sawDocWithoutPrefix {
		t.Fatalf("expected asymmetric queryPrefix on query only (query=%v, doc=%v)", sawQueryPrefix, sawDocWithoutPrefix)
	}

	// Verify veracity & decay ordering.
	now := time.Now()
	freshStated := Item{Tier: TierEpisodic, DegradeTier: 1, Importance: 0.8, Veracity: VeracityStated, UpdatedAt: now.UnixMilli()}
	staleTool := Item{Tier: TierEpisodic, DegradeTier: 3, Importance: 0.8, Veracity: VeracityTool, UpdatedAt: now.Add(-30 * 24 * time.Hour).UnixMilli()}
	_, wFresh := EffectiveWeight(freshStated, now)
	_, wStale := EffectiveWeight(staleTool, now)
	if wFresh <= wStale*2 {
		t.Fatalf("expected fresh stated Tier1 (%.3f) >> stale tool Tier3 (%.3f)", wFresh, wStale)
	}
}

func TestDreamConsolidationProposalsDecayAndShadowRestore(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	store := newMemTestStore()
	cfg := DefaultConfig()
	cfg.DreamEnabled = true
	cfg.DreamMergeMode = "review"
	mgr := NewManager(store, func() Config { return cfg })
	mgr.nowFn = func() time.Time { return baseNow }
	ctx := context.Background()

	// Seed an old working memory eligible for sleep promotion (> 12h old).
	oldWorking := Item{
		ID: "mem_old_work", Scope: ScopeGlobal, Tier: TierWorking, Kind: KindFact, Status: StatusConfirmed,
		Veracity: VeracityStated, DegradeTier: 1, Title: "旧短期记忆", Content: "超过12小时未巩固",
		Importance: 0.7, Strength: 0.9,
		CreatedAt: baseNow.Add(-18 * time.Hour).UnixMilli(),
		UpdatedAt: baseNow.Add(-18 * time.Hour).UnixMilli(),
	}
	// Seed a very stale memory that should decay below ShadowThreshold -> shadow.
	decayed := Item{
		ID: "mem_decayed", Scope: ScopeGlobal, Tier: TierEpisodic, Kind: KindFact, Status: StatusConfirmed,
		Veracity: VeracityInferred, DegradeTier: 1, Title: "极老遗忘条目", Content: "两个月没人看过",
		Importance: 0.6,
		CreatedAt:  baseNow.Add(-90 * 24 * time.Hour).UnixMilli(),
		UpdatedAt:  baseNow.Add(-90 * 24 * time.Hour).UnixMilli(),
	}
	// Seed a pinned Core memory that must NEVER decay even after 120 days!
	pinned := Item{
		ID: "mem_pinned", Scope: ScopeGlobal, Tier: TierCore, Kind: KindPreference, Status: StatusConfirmed,
		Veracity: VeracityStated, DegradeTier: 1, Pinned: true, Title: "永久规则", Content: "禁止引入 XState",
		Importance: 0.9,
		CreatedAt:  baseNow.Add(-120 * 24 * time.Hour).UnixMilli(),
		UpdatedAt:  baseNow.Add(-120 * 24 * time.Hour).UnixMilli(),
	}
	_ = store.UpsertItem(ctx, oldWorking)
	_ = store.UpsertItem(ctx, decayed)
	_ = store.UpsertItem(ctx, pinned)

	secret := "sk-proj-DreamSecretLeakTest1234567890"
	redact.Default().SetSource("test-dream", []redact.SecretEntry{{Name: "API", Value: secret}})
	defer redact.Default().SetSource("test-dream", nil)

	mgr.SetDreamProviders(
		func(_ context.Context, _, _ string) (string, error) {
			return `[{"action":"create","scope":"global","kind":"correction","title":"中文记忆防截断","content":"截断必须按 rune 切，绝不能泄露 ` + secret + `","tags":["中文","UTF-8"],"importance":0.88,"reason":"防止中文乱码"}]`, nil
		},
		func(_ context.Context, _ time.Time, _ int) ([]SessionTranscript, error) {
			return []SessionTranscript{{SessionID: "ses_1", Title: "记忆讨论", Text: "User: 我们记忆大概率都是中文"}}, nil
		},
	)

	run, err := mgr.RunDream(ctx, "manual", true)
	if err != nil {
		t.Fatalf("RunDream: %v", err)
	}
	if run.Status != "succeeded" || run.PromotedCount != 1 || run.ShadowedCount != 1 || run.ProposalsCount != 1 {
		t.Fatalf("unexpected dream run counts: %+v", run)
	}

	// Verify working promoted to episodic, decayed moved to shadow, pinned untouched.
	gotWork, _ := mgr.Get(ctx, "mem_old_work", false)
	if gotWork.Tier != TierEpisodic {
		t.Fatalf("expected old working promoted to episodic, got %s", gotWork.Tier)
	}
	gotDecayed, _ := mgr.Get(ctx, "mem_decayed", false)
	if gotDecayed.Tier != TierShadow {
		t.Fatalf("expected decayed item moved to shadow, got %s", gotDecayed.Tier)
	}
	gotPinned, _ := mgr.Get(ctx, "mem_pinned", false)
	if gotPinned.Tier != TierCore || gotPinned.EffectiveWeight != 1.0 {
		t.Fatalf("expected pinned item preserved at weight 1.0, got tier=%s weight=%.2f", gotPinned.Tier, gotPinned.EffectiveWeight)
	}

	// Verify shadow restoration resurrects cleanly.
	restored, err := mgr.RestoreFromShadow(ctx, "mem_decayed")
	if err != nil || restored.Tier != TierWorking || restored.EffectiveWeight <= 0 {
		t.Fatalf("restore failed: err=%v item=%+v", err, restored)
	}

	// Verify proposal redaction + approval flow.
	props, _ := mgr.ListProposals(ctx, "pending", 10)
	if len(props) != 1 {
		t.Fatalf("expected 1 pending proposal, got %d", len(props))
	}
	if strings.Contains(props[0].Content, secret) {
		t.Fatalf("secret leaked into dream proposal: %q", props[0].Content)
	}
	approved, createdItem, err := mgr.ApproveProposal(ctx, props[0].ID)
	if err != nil || approved.Status != "approved" || createdItem == nil {
		t.Fatalf("approve proposal failed: err=%v prop=%+v item=%+v", err, approved, createdItem)
	}

	// Verify RenderCorePrompt includes pinned Core memory cleanly.
	prompt := mgr.RenderCorePrompt(ctx, "")
	if !strings.Contains(prompt, "永久规则") || !strings.Contains(prompt, "<memory>") {
		t.Fatalf("unexpected core prompt:\n%s", prompt)
	}
}

func TestEmbeddingSiliconFlowDimensionsFallback(t *testing.T) {
	t.Parallel()

	var attempts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, hasDim := body["dimensions"]; hasDim {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":20015,"message":"The parameter is invalid. Please check again.","data":null}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"index": 0, "embedding": []float32{0.25, 0.75, 0.5}},
			},
			"usage": map[string]any{
				"prompt_tokens": 12,
				"total_tokens":  12,
			},
		})
	}))
	defer srv.Close()

	var recorded EmbedUsage
	client := &EmbedClient{
		BaseURL:    srv.URL,
		Model:      "BAAI/bge-m3",
		Dimensions: 1024,
		OnUsage: func(_ context.Context, u EmbedUsage) {
			recorded = u
		},
	}
	vec, err := client.EmbedDocument(context.Background(), "硅基流动测试")
	if err != nil {
		t.Fatalf("expected auto-fallback without dimensions to succeed, got %v", err)
	}
	if attempts != 2 {
		t.Fatalf("expected 2 attempts (with dimensions -> retry without), got %d", attempts)
	}
	if len(vec) != 3 {
		t.Fatalf("expected 3-dim vector, got %d", len(vec))
	}
	if recorded.InputTokens != 12 || recorded.StatusCode != http.StatusOK || recorded.Model != "BAAI/bge-m3" {
		t.Fatalf("expected embed usage telemetry recorded, got %+v", recorded)
	}
}

func TestListSemanticSearchStaleInvalidationAndDreamOverlapDedup(t *testing.T) {
	t.Parallel()

	failEmbed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failEmbed {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var req struct {
			Input any `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		text, _ := req.Input.(string)
		vec := []float32{0.0, 1.0}
		if strings.Contains(text, "upx") || strings.Contains(text, "瘦身") {
			vec = []float32{1.0, 0.0}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": vec}},
		})
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.EmbeddingEnabled = true
	cfg.EmbeddingURL = srv.URL
	cfg.EmbeddingModel = "bge-m3"

	store := newMemTestStore()
	mgr := NewManager(store, func() Config { return cfg })
	ctx := context.Background()

	created, err := mgr.Create(ctx, CreateInput{
		Scope:      ScopeGlobal,
		Kind:       KindWorkflow,
		Title:      "二进制打包命令",
		Content:    "编译后执行 upx -9。",
		Importance: 0.85,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// 1. UI List search box should find semantic match ("瘦身" -> "upx -9") without incrementing recallCount.
	listed, err := mgr.List(ctx, ListFilter{Query: "瘦身"})
	if err != nil {
		t.Fatalf("list semantic: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("expected semantic List hit for 瘦身, got %+v", listed)
	}
	if listed[0].RecallCount != 0 {
		t.Fatalf("List search must not increment recallCount, got %d", listed[0].RecallCount)
	}

	// 2. Editing text while embedding fails must clear stale EmbeddingModel so stats flags rebuild.
	failEmbed = true
	newContent := "编译后执行 upx -9 压缩并重启服务。"
	updated, err := mgr.Update(ctx, created.ID, UpdateInput{Content: &newContent})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.EmbeddingModel != "" || len(updated.Embedding) != 0 {
		t.Fatalf("expected stale embedding cleared on failed re-embed, got model=%q len=%d", updated.EmbeddingModel, len(updated.Embedding))
	}

	// 3. Dream 5-minute overlap rewind + pending proposal deduplication.
	var observedSince time.Time
	fixedNow := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	mgr.nowFn = func() time.Time { return fixedNow }
	_ = store.UpsertRun(ctx, Run{
		ID:         "drm_prev",
		Status:     "succeeded",
		StartedAt:  fixedNow.Add(-10 * time.Minute).UnixMilli(),
		FinishedAt: fixedNow.Add(-9 * time.Minute).UnixMilli(),
	})
	mgr.SetDreamProviders(
		func(_ context.Context, _, _ string) (string, error) {
			return `[{"action":"create","scope":"global","kind":"preference","title":"统一用中文回复","content":"所有回复和注释保持简洁中文。","importance":0.8,"reason":"用户明确偏好"}]`, nil
		},
		func(_ context.Context, since time.Time, _ int) ([]SessionTranscript, error) {
			observedSince = since
			return []SessionTranscript{{SessionID: "ses_overlap", Title: "Overlap", Text: "User: 统一用中文回复"}}, nil
		},
	)

	r1, err := mgr.RunDream(ctx, "manual", true)
	if err != nil || r1.ProposalsCount != 1 {
		t.Fatalf("first dream: err=%v run=%+v", err, r1)
	}
	wantSince := fixedNow.Add(-14 * time.Minute)
	if !observedSince.Equal(wantSince) {
		t.Fatalf("expected scanSince rewound by 5m to %v, got %v", wantSince, observedSince)
	}

	// Running Dream again with the same overlap transcript must NOT create duplicate pending proposal.
	r2, err := mgr.RunDream(ctx, "manual", true)
	if err != nil {
		t.Fatalf("second dream: %v", err)
	}
	if r2.ProposalsCount != 0 {
		t.Fatalf("expected duplicate pending proposal skipped, got %d", r2.ProposalsCount)
	}
}
