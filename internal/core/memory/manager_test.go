package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaienNate/pineagent/redact"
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

func (s *memTestStore) ListRuns(_ context.Context, limit int) ([]Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Run, 0, len(s.runs))
	for _, r := range s.runs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt > out[j].StartedAt
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *memTestStore) UpsertRun(ctx context.Context, run Run) error {
	if err := ctx.Err(); err != nil {
		return err
	}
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

func (s *memTestStore) LastCursorAt(_ context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var maxCursor int64
	for _, r := range s.runs {
		if r.CursorAt > maxCursor {
			maxCursor = r.CursorAt
		}
	}
	return maxCursor, nil
}

func (s *memTestStore) RecoverInterruptedRuns(_ context.Context, reason string, finishedAt int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for id, r := range s.runs {
		if r.Status != "running" {
			continue
		}
		r.Status = "failed"
		r.Phase = "interrupted"
		r.Error = reason
		r.FinishedAt = finishedAt
		if r.StartedAt > 0 && finishedAt > r.StartedAt {
			r.DurationMs = finishedAt - r.StartedAt
		}
		s.runs[id] = r
		n++
	}
	return n, nil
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

func TestDreamExtractFailurePreservesCursorBackoffAndPartialProgress(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 14, 21, 24, 0, 0, time.UTC)
	now := baseNow
	store := newMemTestStore()
	cfg := DefaultConfig()
	cfg.DreamEnabled = true
	cfg.DreamMinSessions = 3
	cfg.DreamIntervalHours = 12
	cfg.DreamMergeMode = "review"
	mgr := NewManager(store, func() Config { return cfg })
	mgr.nowFn = func() time.Time { return now }
	ctx := context.Background()

	// Seed 6 idle sessions in ascending UpdatedAt order.
	allSessions := make([]SessionTranscript, 6)
	for i := range allSessions {
		allSessions[i] = SessionTranscript{
			SessionID: fmt.Sprintf("ses_%d", i+1),
			Title:     fmt.Sprintf("会话 %d", i+1),
			UpdatedAt: baseNow.Add(-time.Duration(60-i*5) * time.Minute),
			Text:      fmt.Sprintf("User: 规则 %d", i+1),
		}
	}

	feedFn := func(_ context.Context, since time.Time, limit int) ([]SessionTranscript, error) {
		var out []SessionTranscript
		for _, tr := range allSessions {
			if !since.IsZero() && !tr.UpdatedAt.After(since) {
				continue
			}
			out = append(out, tr)
			if len(out) >= limit {
				break
			}
		}
		return out, nil
	}

	// 1. First auto run fails immediately on batch 1 (simulating 90s timeout).
	batchCalls := 0
	mgr.SetDreamProviders(
		func(_ context.Context, _, _ string) (string, error) {
			batchCalls++
			return "", context.DeadlineExceeded
		},
		feedFn,
	)

	r1, err := mgr.RunDream(ctx, "auto", false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded error, got %v", err)
	}
	if r1 == nil || r1.Status != "failed" || r1.CursorAt != 0 {
		t.Fatalf("failed extraction must mark run failed without advancing cursor, got %+v", r1)
	}

	// All 6 sessions must STILL be reported as pending (never skipped!).
	stats, err := mgr.Stats(ctx, "")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.SessionsSinceDream != 6 {
		t.Fatalf("expected all 6 sessions still pending after failed dream, got %d", stats.SessionsSinceDream)
	}

	// 2. Auto retry 5m later must be held back by exponential failure backoff (15m).
	now = baseNow.Add(5 * time.Minute)
	skippedAuto, err := mgr.RunDream(ctx, "auto", false)
	if err != nil || skippedAuto != nil {
		t.Fatalf("expected auto retry within failure cooldown to be skipped, got run=%+v err=%v", skippedAuto, err)
	}

	// 3. Manual retry immediately runs: batch 1 (sessions 1..4) succeeds, batch 2 (5..6) fails.
	callNum := 0
	mgr.SetDreamProviders(
		func(_ context.Context, _, _ string) (string, error) {
			callNum++
			if callNum == 1 {
				return `[{"action":"create","scope":"global","kind":"preference","title":"第一批偏好","content":"第一批会话已成功提炼。","importance":0.8,"reason":"批次1"}]`, nil
			}
			return "", errors.New("upstream 502")
		},
		feedFn,
	)

	r2, err := mgr.RunDream(ctx, "manual", true)
	if err == nil || r2 == nil || r2.Status != "failed" {
		t.Fatalf("expected partial batch failure to return failed run, got run=%+v err=%v", r2, err)
	}
	if r2.ProposalsCount != 1 {
		t.Fatalf("expected batch 1 proposal persisted, got %d", r2.ProposalsCount)
	}
	wantPartialCursor := allSessions[3].UpdatedAt.UnixMilli()
	if r2.CursorAt != wantPartialCursor {
		t.Fatalf("expected cursor advanced only to batch 1 end (%d), got %d", wantPartialCursor, r2.CursorAt)
	}

	// 4. Next retry scans ONLY the remaining 2 sessions (5..6) and succeeds.
	var scannedIDs []string
	mgr.SetDreamProviders(
		func(_ context.Context, _, userPrompt string) (string, error) {
			for _, tr := range allSessions {
				if strings.Contains(userPrompt, tr.SessionID) {
					scannedIDs = append(scannedIDs, tr.SessionID)
				}
			}
			return `[{"action":"create","scope":"global","kind":"workflow","title":"第二批流程","content":"剩余两个会话补抽完成。","importance":0.8,"reason":"批次2"}]`, nil
		},
		feedFn,
	)

	now = baseNow.Add(10 * time.Minute)
	r3, err := mgr.RunDream(ctx, "manual", true)
	if err != nil || r3 == nil || r3.Status != "succeeded" {
		t.Fatalf("expected final retry to succeed, got run=%+v err=%v", r3, err)
	}
	if r3.SessionsScanned != 2 || len(scannedIDs) != 2 || scannedIDs[0] != "ses_5" || scannedIDs[1] != "ses_6" {
		t.Fatalf("expected only remaining sessions [ses_5 ses_6] scanned, got count=%d ids=%v", r3.SessionsScanned, scannedIDs)
	}
	if r3.ProposalsCount != 1 {
		t.Fatalf("expected batch 2 proposal persisted, got %d", r3.ProposalsCount)
	}
	statsAfter, _ := mgr.Stats(ctx, "")
	if statsAfter.SessionsSinceDream != 0 {
		t.Fatalf("expected 0 pending sessions after catch-up, got %d", statsAfter.SessionsSinceDream)
	}
}

func TestDreamCanceledContextFinalizesAuditRowAndBacklogDrains(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 14, 22, 0, 0, 0, time.UTC)
	store := newMemTestStore()
	mgr := NewManager(store, DefaultConfig)
	mgr.nowFn = func() time.Time { return baseNow }

	// 1. Canceled request ctx must still persist `failed` (never leave `running` zombie row).
	reqCtx, cancel := context.WithCancel(context.Background())
	mgr.SetDreamProviders(
		func(ctx context.Context, _, _ string) (string, error) {
			cancel()
			return "", ctx.Err()
		},
		func(_ context.Context, _ time.Time, _ int) ([]SessionTranscript, error) {
			return []SessionTranscript{{
				SessionID: "ses_cancel",
				Title:     "中断测试",
				UpdatedAt: baseNow.Add(-10 * time.Minute),
				Text:      "User: 测试取消",
			}}, nil
		},
	)

	canceledRun, err := mgr.RunDream(reqCtx, "manual", true)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if canceledRun == nil || canceledRun.Status != "failed" || canceledRun.CursorAt != 0 {
		t.Fatalf("expected failed run with cursor=0 on cancel, got %+v", canceledRun)
	}
	storedRuns, _ := store.ListRuns(context.Background(), 10)
	if len(storedRuns) != 1 || storedRuns[0].Status != "failed" {
		t.Fatalf("expected persisted run to be finalized as failed (not running), got %+v", storedRuns)
	}

	// 2. Backlog of 14 sessions (> dreamMaxSessionsPerRun=12) drains across 2 runs cleanly.
	all14 := make([]SessionTranscript, 14)
	for i := range all14 {
		all14[i] = SessionTranscript{
			SessionID: fmt.Sprintf("ses_bg_%02d", i+1),
			Title:     fmt.Sprintf("积压会话 %d", i+1),
			UpdatedAt: baseNow.Add(-time.Duration(100-i*3) * time.Minute),
			Text:      "User: 测试积压",
		}
	}
	batchesSeen := 0
	mgr.SetDreamProviders(
		func(_ context.Context, _, _ string) (string, error) {
			batchesSeen++
			return `[]`, nil
		},
		func(_ context.Context, since time.Time, limit int) ([]SessionTranscript, error) {
			var out []SessionTranscript
			for _, tr := range all14 {
				if !since.IsZero() && !tr.UpdatedAt.After(since) {
					continue
				}
				out = append(out, tr)
				if len(out) >= limit {
					break
				}
			}
			return out, nil
		},
	)

	first, err := mgr.RunDream(context.Background(), "manual", true)
	if err != nil || first.Status != "succeeded" || first.SessionsScanned != 12 {
		t.Fatalf("first backlog run: err=%v run=%+v", err, first)
	}
	if batchesSeen != 3 {
		t.Fatalf("expected 12 sessions split into 3 batches of 4, got %d LLM calls", batchesSeen)
	}
	if first.CursorAt != all14[11].UpdatedAt.UnixMilli() {
		t.Fatalf("expected backlog cursor at 12th session (%d), got %d", all14[11].UpdatedAt.UnixMilli(), first.CursorAt)
	}

	second, err := mgr.RunDream(context.Background(), "manual", true)
	if err != nil || second.Status != "succeeded" || second.SessionsScanned != 2 {
		t.Fatalf("second backlog run should drain remaining 2 sessions: err=%v run=%+v", err, second)
	}
	if batchesSeen != 4 {
		t.Fatalf("expected 1 extra LLM call for remaining 2 sessions, got total %d", batchesSeen)
	}
}
