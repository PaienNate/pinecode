package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PaienNate/pineagent/redact"

	"auth/internal/host/idgen"
)

// CreateInput holds parameters for creating a new memory item.
type CreateInput struct {
	Scope           Scope
	ProjectID       string
	Tier            Tier
	Kind            Kind
	Status          Status
	Veracity        Veracity
	Pinned          bool
	Title           string
	Content         string
	Tags            []string
	Importance      float64
	SourceSessionID string
}

// UpdateInput holds partial modifications for an existing memory item.
type UpdateInput struct {
	Scope      *Scope
	ProjectID  *string
	Tier       *Tier
	Kind       *Kind
	Status     *Status
	Veracity   *Veracity
	Pinned     *bool
	Title      *string
	Content    *string
	Tags       *[]string
	Importance *float64
}

// Manager coordinates memory CRUD, CJK + Embedding hybrid recall, stable
// Core prompt injection, and Dream consolidation.
type Manager struct {
	store        Store
	configFn     func() Config
	completeFn   CompleteFunc
	sessionsFn   SessionFeedFunc
	embedUsageFn func(context.Context, EmbedUsage)
	nowFn        func() time.Time

	dreamMu      sync.Mutex
	dreamRunning bool
	dreamPhase   string
}

// NewManager constructs a Memory & Dream manager backed by store.
func NewManager(store Store, configFn func() Config) *Manager {
	if configFn == nil {
		configFn = DefaultConfig
	}
	return &Manager{
		store:    store,
		configFn: configFn,
		nowFn:    time.Now,
	}
}

// SetDreamProviders attaches the LLM completion and session feed callbacks
// used during Dream consolidation.
func (m *Manager) SetDreamProviders(complete CompleteFunc, sessions SessionFeedFunc) {
	m.dreamMu.Lock()
	defer m.dreamMu.Unlock()
	m.completeFn = complete
	m.sessionsFn = sessions
}

// SetEmbedUsageHook registers an optional telemetry callback invoked after
// every embedding HTTP request (success or failure).
func (m *Manager) SetEmbedUsageHook(fn func(context.Context, EmbedUsage)) {
	m.dreamMu.Lock()
	defer m.dreamMu.Unlock()
	m.embedUsageFn = fn
}

func (m *Manager) embedUsageHook() func(context.Context, EmbedUsage) {
	m.dreamMu.Lock()
	defer m.dreamMu.Unlock()
	return m.embedUsageFn
}

// DefaultConfig returns safe defaults: Memory usable immediately with zero-CGO
// CJK lexical search; background Dream off by default until explicitly enabled.
func DefaultConfig() Config {
	return Config{
		Enabled:            true,
		CoreTokenBudget:    2000,
		AutoRecall:         true,
		DreamEnabled:       false,
		DreamIntervalHours: 12,
		DreamMinSessions:   3,
		DreamMergeMode:     "review",
	}
}

func (m *Manager) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

// Config returns the normalized runtime configuration snapshot.
func (m *Manager) Config() Config {
	return m.cfg()
}

func (m *Manager) cfg() Config {
	c := m.configFn()
	if c.CoreTokenBudget <= 0 {
		c.CoreTokenBudget = 2000
	}
	if c.DreamIntervalHours <= 0 {
		c.DreamIntervalHours = 12
	}
	if c.DreamMinSessions <= 0 {
		c.DreamMinSessions = 3
	}
	if c.DreamMergeMode != "auto" {
		c.DreamMergeMode = "review"
	}
	c.HasEmbeddingAPIKey = strings.TrimSpace(c.EmbeddingAPIKey) != ""
	return c
}

func (m *Manager) embedClient(c Config) *EmbedClient {
	if !c.EmbeddingEnabled || strings.TrimSpace(c.EmbeddingURL) == "" || strings.TrimSpace(c.EmbeddingModel) == "" {
		return nil
	}
	return &EmbedClient{
		BaseURL:     c.EmbeddingURL,
		APIKey:      c.EmbeddingAPIKey,
		Model:       c.EmbeddingModel,
		QueryPrefix: c.EmbeddingQueryPrefix,
		Dimensions:  c.EmbeddingDim,
		OnUsage:     m.embedUsageHook(),
	}
}

const (
	dreamIdleOverlap          = 5 * time.Minute
	dreamMaxSessionsPerRun    = 12
	dreamExtractBatchSize     = 4
	dreamAutoRetryBaseBackoff = 15 * time.Minute
	dreamAutoRetryMaxBackoff  = 2 * time.Hour
)

// List returns enriched, filtered, and sorted memories. When `filter.Query` is
// non-empty and an Embedding endpoint is configured, List performs the same
// hybrid CJK lexical + semantic cosine search as Recall (without incrementing
// recall counters) so the Settings search box supports Chinese semantic lookup.
func (m *Manager) List(ctx context.Context, filter ListFilter) ([]Item, error) {
	raw, err := m.store.ListItems(ctx, filter)
	if err != nil {
		return nil, err
	}
	now := m.now()
	q := strings.TrimSpace(filter.Query)

	var queryVec []float32
	if q != "" {
		if client := m.embedClient(m.cfg()); client != nil {
			embedCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			vec, eErr := client.EmbedQuery(embedCtx, q)
			cancel()
			if eErr == nil && len(vec) > 0 {
				queryVec = vec
			}
		}
	}

	type scored struct {
		item  Item
		score float64
	}
	out := make([]scored, 0, len(raw))
	for i := range raw {
		EnrichComputed(&raw[i], now)
		if q != "" {
			lex := LexicalScore(q, raw[i].Title, raw[i].Content, raw[i].Tags)
			vecSim := 0.0
			if len(queryVec) > 0 && len(raw[i].Embedding) == len(queryVec) {
				vecSim = CosineSimilarity(queryVec, raw[i].Embedding)
			}
			var relevance float64
			switch {
			case len(queryVec) > 0 && len(raw[i].Embedding) == len(queryVec):
				if lex == 0 && vecSim < 0.28 {
					continue
				}
				relevance = 0.55*vecSim + 0.45*lex
			default:
				if lex <= 0 {
					continue
				}
				relevance = lex
			}
			if relevance <= 0 {
				continue
			}
			out = append(out, scored{item: raw[i], score: relevance*0.75 + raw[i].EffectiveWeight*0.25})
			continue
		}
		out = append(out, scored{item: raw[i], score: raw[i].EffectiveWeight})
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].item, out[j].item
		if q != "" && out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		switch filter.Sort {
		case "recent":
			return a.UpdatedAt > b.UpdatedAt
		case "recalled":
			if a.RecallCount != b.RecallCount {
				return a.RecallCount > b.RecallCount
			}
			return a.LastRecalledAt > b.LastRecalledAt
		case "created":
			return a.CreatedAt > b.CreatedAt
		default: // weight
			if a.Pinned != b.Pinned {
				return a.Pinned
			}
			if a.EffectiveWeight != b.EffectiveWeight {
				return a.EffectiveWeight > b.EffectiveWeight
			}
			return a.UpdatedAt > b.UpdatedAt
		}
	})

	if filter.Offset > 0 {
		if filter.Offset >= len(out) {
			return []Item{}, nil
		}
		out = out[filter.Offset:]
	}
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	res := make([]Item, len(out))
	for i, s := range out {
		res[i] = s.item
	}
	return res, nil
}

// Get returns one enriched memory item by ID.
func (m *Manager) Get(ctx context.Context, id string, recordHit bool) (*Item, error) {
	item, err := m.store.GetItem(ctx, strings.TrimSpace(id))
	if err != nil || item == nil {
		return item, err
	}
	now := m.now()
	if recordHit && item.Tier != TierShadow {
		item.RecallCount++
		item.LastRecalledAt = now.UnixMilli()
		EnrichComputed(item, now)
		_ = m.store.RecordHit(ctx, item.ID, item.LastRecalledAt, item.Strength)
		return item, nil
	}
	EnrichComputed(item, now)
	return item, nil
}

// Create validates, redacts secrets, embeds (when configured), and persists one memory.
func (m *Manager) Create(ctx context.Context, in CreateInput) (*Item, error) {
	r := redact.Default()
	title := strings.TrimSpace(r.RedactString(in.Title))
	content := strings.TrimSpace(r.RedactString(in.Content))
	if content == "" {
		return nil, errors.New("记忆内容不能为空")
	}
	if title == "" {
		title = TruncateRunes(firstLineOf(content), 48)
	}

	scope := in.Scope
	if scope != ScopeProject {
		scope = ScopeGlobal
	}
	projectID := strings.TrimSpace(in.ProjectID)
	if scope == ScopeGlobal {
		projectID = ""
	}
	tier := normalizeTier(in.Tier)
	if in.Pinned {
		tier = TierCore
	}
	kind := normalizeKind(in.Kind)
	veracity := normalizeVeracity(in.Veracity)
	status := normalizeStatus(in.Status)
	if status == "" {
		if veracity == VeracityStated || veracity == VeracityConfirmed {
			status = StatusConfirmed
		} else {
			status = StatusTentative
		}
	}
	imp := in.Importance
	if imp <= 0 {
		imp = 0.7
	}
	imp = clamp01(imp)
	tags := cleanTags(in.Tags, r)

	now := m.now()
	nowMs := now.UnixMilli()
	item := Item{
		ID:              newMemoryID("mem"),
		Scope:           scope,
		ProjectID:       projectID,
		Tier:            tier,
		Kind:            kind,
		Status:          status,
		Veracity:        veracity,
		DegradeTier:     1,
		Pinned:          in.Pinned,
		Title:           title,
		Content:         content,
		Tags:            tags,
		Importance:      round3(imp),
		Strength:        1.0,
		SourceSessionID: strings.TrimSpace(in.SourceSessionID),
		SearchTokens:    BuildCJKSearchTokens(title, content, tags),
		CreatedAt:       nowMs,
		UpdatedAt:       nowMs,
	}

	if client := m.embedClient(m.cfg()); client != nil {
		embedCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		vec, err := client.EmbedDocument(embedCtx, item.Title+"\n"+item.Content)
		cancel()
		if err == nil && len(vec) > 0 {
			item.Embedding = vec
			item.EmbeddingDim = len(vec)
			item.EmbeddingModel = strings.TrimSpace(client.Model)
		}
	}

	EnrichComputed(&item, now)
	if err := m.store.UpsertItem(ctx, item); err != nil {
		return nil, err
	}
	return &item, nil
}

// Update mutates an existing memory's text, tier, weight, tags, or pin status.
func (m *Manager) Update(ctx context.Context, id string, in UpdateInput) (*Item, error) {
	item, err := m.store.GetItem(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, errors.New("未找到该记忆条目")
	}

	r := redact.Default()
	textChanged := false
	if in.Scope != nil {
		if *in.Scope == ScopeProject {
			item.Scope = ScopeProject
		} else {
			item.Scope = ScopeGlobal
			item.ProjectID = ""
		}
	}
	if in.ProjectID != nil && item.Scope == ScopeProject {
		item.ProjectID = strings.TrimSpace(*in.ProjectID)
	}
	if in.Tier != nil {
		item.Tier = normalizeTier(*in.Tier)
		if item.Tier == TierShadow {
			item.Pinned = false
			item.Status = StatusArchived
		} else if item.Status == StatusArchived {
			item.Status = StatusConfirmed
		}
	}
	if in.Kind != nil {
		item.Kind = normalizeKind(*in.Kind)
	}
	if in.Status != nil {
		item.Status = normalizeStatus(*in.Status)
	}
	if in.Veracity != nil {
		item.Veracity = normalizeVeracity(*in.Veracity)
	}
	if in.Pinned != nil {
		item.Pinned = *in.Pinned
		if item.Pinned {
			item.Tier = TierCore
			if item.Status == StatusArchived || item.Status == StatusTentative {
				item.Status = StatusConfirmed
			}
		}
	}
	if in.Title != nil {
		nextTitle := strings.TrimSpace(r.RedactString(*in.Title))
		if nextTitle != "" && nextTitle != item.Title {
			item.Title = nextTitle
			textChanged = true
		}
	}
	if in.Content != nil {
		nextContent := strings.TrimSpace(r.RedactString(*in.Content))
		if nextContent == "" {
			return nil, errors.New("记忆内容不能为空")
		}
		if nextContent != item.Content {
			item.Content = nextContent
			textChanged = true
		}
	}
	if in.Tags != nil {
		item.Tags = cleanTags(*in.Tags, r)
		textChanged = true
	}
	if in.Importance != nil {
		item.Importance = round3(clamp01(*in.Importance))
	}

	now := m.now()
	item.UpdatedAt = now.UnixMilli()
	item.SearchTokens = BuildCJKSearchTokens(item.Title, item.Content, item.Tags)

	if textChanged {
		// Invalidate old vector first so a transient embedding error never
		// leaves stale vectors masquerading as up-to-date.
		item.Embedding = nil
		item.EmbeddingDim = 0
		item.EmbeddingModel = ""
		if client := m.embedClient(m.cfg()); client != nil {
			embedCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			vec, err := client.EmbedDocument(embedCtx, item.Title+"\n"+item.Content)
			cancel()
			if err == nil && len(vec) > 0 {
				item.Embedding = vec
				item.EmbeddingDim = len(vec)
				item.EmbeddingModel = strings.TrimSpace(client.Model)
			}
		}
	}

	EnrichComputed(item, now)
	if err := m.store.UpsertItem(ctx, *item); err != nil {
		return nil, err
	}
	return item, nil
}

// AdjustWeight nudges importance and refreshes last_recalled_at (for UI +/- buttons).
func (m *Manager) AdjustWeight(ctx context.Context, id string, delta float64) (*Item, error) {
	item, err := m.store.GetItem(ctx, strings.TrimSpace(id))
	if err != nil || item == nil {
		return nil, errors.New("未找到该记忆条目")
	}
	now := m.now()
	item.Importance = round3(clamp01(item.Importance + delta))
	if delta > 0 {
		item.LastRecalledAt = now.UnixMilli()
		item.RecallCount++
		if item.Tier == TierShadow {
			item.Tier = TierWorking
			item.Status = StatusConfirmed
		}
	}
	item.UpdatedAt = now.UnixMilli()
	EnrichComputed(item, now)
	if err := m.store.UpsertItem(ctx, *item); err != nil {
		return nil, err
	}
	return item, nil
}

// ArchiveToShadow softly moves a memory to the Palimpsest shadow layer instead
// of deleting it permanently.
func (m *Manager) ArchiveToShadow(ctx context.Context, id, reason, replacementID string) (*Item, error) {
	item, err := m.store.GetItem(ctx, strings.TrimSpace(id))
	if err != nil || item == nil {
		return nil, errors.New("未找到该记忆条目")
	}
	now := m.now()
	item.Tier = TierShadow
	item.Status = StatusArchived
	item.Pinned = false
	item.ArchiveReason = strings.TrimSpace(reason)
	if strings.TrimSpace(replacementID) != "" {
		item.SupersededBy = strings.TrimSpace(replacementID)
	}
	item.UpdatedAt = now.UnixMilli()
	EnrichComputed(item, now)
	if err := m.store.UpsertItem(ctx, *item); err != nil {
		return nil, err
	}
	return item, nil
}

// RestoreFromShadow resurrects a shadow memory back into active working memory.
func (m *Manager) RestoreFromShadow(ctx context.Context, id string) (*Item, error) {
	item, err := m.store.GetItem(ctx, strings.TrimSpace(id))
	if err != nil || item == nil {
		return nil, errors.New("未找到该记忆条目")
	}
	now := m.now()
	item.Tier = TierWorking
	item.Status = StatusConfirmed
	item.DegradeTier = 1
	item.ArchiveReason = ""
	item.SupersededBy = ""
	item.LastRecalledAt = now.UnixMilli()
	item.UpdatedAt = now.UnixMilli()
	if item.Importance < 0.5 {
		item.Importance = 0.6
	}
	EnrichComputed(item, now)
	if err := m.store.UpsertItem(ctx, *item); err != nil {
		return nil, err
	}
	return item, nil
}

// Delete permanently removes a memory item.
func (m *Manager) Delete(ctx context.Context, id string) error {
	return m.store.DeleteItem(ctx, strings.TrimSpace(id))
}

// Recall performs CJK-native lexical + optional Chinese embedding hybrid search
// multiplied by explicit memory weight (`importance * strength * veracity * tier`).
func (m *Manager) Recall(ctx context.Context, q RecallQuery) ([]RecallHit, error) {
	queryText := strings.TrimSpace(q.Query)
	if queryText == "" {
		return []RecallHit{}, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 8
	}
	if limit > 30 {
		limit = 30
	}

	items, err := m.store.ListItems(ctx, ListFilter{})
	if err != nil {
		return nil, err
	}

	cfg := m.cfg()
	var queryVec []float32
	embedModel := strings.TrimSpace(cfg.EmbeddingModel)
	if client := m.embedClient(cfg); client != nil {
		embedCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		vec, embedErr := client.EmbedQuery(embedCtx, queryText)
		cancel()
		if embedErr == nil && len(vec) > 0 {
			queryVec = vec
		}
	}

	now := m.now()
	hits := make([]RecallHit, 0, len(items))
	for i := range items {
		item := items[i]
		if !q.IncludeShadow && item.Tier == TierShadow {
			continue
		}
		if q.ProjectID != "" && item.Scope == ScopeProject && item.ProjectID != q.ProjectID {
			continue
		}
		EnrichComputed(&item, now)

		lex := LexicalScore(queryText, item.Title, item.Content, item.Tags)
		vecSim := 0.0
		if len(queryVec) > 0 && len(item.Embedding) == len(queryVec) && (embedModel == "" || item.EmbeddingModel == embedModel) {
			vecSim = CosineSimilarity(queryVec, item.Embedding)
		}

		// Filter out completely unrelated rows.
		if lex < 0.05 && vecSim < 0.38 {
			continue
		}

		relevance := lex
		if len(queryVec) > 0 && vecSim > 0 {
			relevance = 0.42*lex + 0.58*vecSim
		}
		weightFactor := 0.45 + 0.55*item.EffectiveWeight
		if item.Tier == TierShadow {
			weightFactor = 0.25
		}
		score := round3(relevance * weightFactor)
		hits = append(hits, RecallHit{
			Item:         item,
			Score:        score,
			LexicalScore: round3(lex),
			VectorScore:  round3(vecSim),
			WeightFactor: round3(weightFactor),
		})
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Item.EffectiveWeight > hits[j].Item.EffectiveWeight
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}

	if q.RecordHit {
		nowMs := now.UnixMilli()
		for i := range hits {
			if hits[i].Item.Tier == TierShadow {
				continue
			}
			hits[i].Item.RecallCount++
			hits[i].Item.LastRecalledAt = nowMs
			EnrichComputed(&hits[i].Item, now)
			_ = m.store.RecordHit(ctx, hits[i].Item.ID, nowMs, hits[i].Item.Strength)
		}
	}

	return hits, nil
}

// RenderCorePrompt compiles a Prompt-Cache-stable `<memory>` block containing
// `core` (pinned + highest-weight) memories within the configured CJK-aware
// token budget. Items are ordered deterministically by ID so recall counts do
// not reorder the system prompt prefix and bust provider prompt caches.
func (m *Manager) RenderCorePrompt(ctx context.Context, projectID string) string {
	cfg := m.cfg()
	if !cfg.Enabled || !cfg.AutoRecall {
		return ""
	}
	items, err := m.store.ListItems(ctx, ListFilter{})
	if err != nil || len(items) == 0 {
		return ""
	}
	now := m.now()

	var coreItems []Item
	activeCount := 0
	for i := range items {
		it := items[i]
		if it.Tier == TierShadow || it.Status == StatusArchived {
			continue
		}
		if it.Scope == ScopeProject && projectID != "" && it.ProjectID != projectID {
			continue
		}
		if it.Scope == ScopeProject && projectID == "" {
			continue
		}
		EnrichComputed(&it, now)
		if it.Tier == TierCore || it.Pinned {
			coreItems = append(coreItems, it)
		} else {
			activeCount++
		}
	}

	if len(coreItems) == 0 && activeCount == 0 {
		return ""
	}

	// Select within token budget (pinned first, then highest effective weight).
	sort.SliceStable(coreItems, func(i, j int) bool {
		if coreItems[i].Pinned != coreItems[j].Pinned {
			return coreItems[i].Pinned
		}
		if coreItems[i].EffectiveWeight != coreItems[j].EffectiveWeight {
			return coreItems[i].EffectiveWeight > coreItems[j].EffectiveWeight
		}
		return coreItems[i].ID < coreItems[j].ID
	})

	budget := cfg.CoreTokenBudget
	selected := make([]Item, 0, len(coreItems))
	used := 0
	for _, it := range coreItems {
		cost := it.TokenEstimate + 12
		if len(selected) > 0 && used+cost > budget {
			continue
		}
		selected = append(selected, it)
		used += cost
	}

	// Re-sort selected items by stable ID ascending so prompt-cache prefix stays stable!
	sort.Slice(selected, func(i, j int) bool { return selected[i].ID < selected[j].ID })

	var b strings.Builder
	b.WriteString("<memory>\n")
	b.WriteString("以下是已确认的长期记忆（仅供参考，若与当前仓库代码或用户最新指令冲突，以代码与最新指令为准）。")
	if activeCount > 0 {
		fmt.Fprintf(&b, "记忆库中另有 %d 条按需记忆，可通过 `memory_search` / `memory_read` 检索，或通过 `memory_note` 记录新记忆。\n", activeCount)
	} else {
		b.WriteByte('\n')
	}
	for _, it := range selected {
		scopeTag := "全局"
		if it.Scope == ScopeProject {
			scopeTag = "项目"
		}
		pinMark := ""
		if it.Pinned {
			pinMark = " [置顶]"
		}
		fmt.Fprintf(&b, "- [%s][%s|%s]%s %s: %s\n", it.ID, scopeTag, it.Kind, pinMark, it.Title, it.Content)
	}
	b.WriteString("</memory>")
	return b.String()
}

// Stats returns live counts, Core token usage, embedding status, and Dream gate state.
func (m *Manager) Stats(ctx context.Context, projectID string) (Stats, error) {
	cfg := m.cfg()
	items, err := m.store.ListItems(ctx, ListFilter{})
	if err != nil {
		return Stats{}, err
	}
	proposals, err := m.store.ListProposals(ctx, "pending", 500)
	if err != nil {
		return Stats{}, err
	}
	lastRun, _ := m.store.LastSuccessfulRun(ctx)

	now := m.now()
	stats := Stats{
		Enabled:            cfg.Enabled,
		CoreTokenBudget:    cfg.CoreTokenBudget,
		PendingProposals:   len(proposals),
		EmbeddingEnabled:   cfg.EmbeddingEnabled && strings.TrimSpace(cfg.EmbeddingURL) != "" && strings.TrimSpace(cfg.EmbeddingModel) != "",
		EmbeddingModel:     strings.TrimSpace(cfg.EmbeddingModel),
		DreamEnabled:       cfg.DreamEnabled,
		DreamMergeMode:     cfg.DreamMergeMode,
		DreamMinSessions:   cfg.DreamMinSessions,
		DreamIntervalHours: cfg.DreamIntervalHours,
	}

	m.dreamMu.Lock()
	stats.DreamRunning = m.dreamRunning
	stats.DreamPhase = m.dreamPhase
	sessionsFn := m.sessionsFn
	m.dreamMu.Unlock()

	if lastRun != nil {
		stats.LastDreamAt = lastRun.FinishedAt
		if stats.LastDreamAt == 0 {
			stats.LastDreamAt = lastRun.StartedAt
		}
	}

	if sessionsFn != nil {
		scanSince := m.resolveScanSince(ctx, lastRun)
		if recent, sErr := sessionsFn(ctx, scanSince, 50); sErr == nil {
			stats.SessionsSinceDream = len(recent)
		}
	}

	for i := range items {
		it := items[i]
		if projectID != "" && it.Scope == ScopeProject && it.ProjectID != projectID {
			continue
		}
		EnrichComputed(&it, now)
		stats.TotalCount++
		switch it.Tier {
		case TierCore:
			stats.CoreCount++
			stats.CoreTokensUsed += it.TokenEstimate + 12
		case TierWorking:
			stats.WorkingCount++
		case TierEpisodic:
			stats.EpisodicCount++
		case TierShadow:
			stats.ShadowCount++
		}
		if it.Status == StatusTentative {
			stats.TentativeCount++
		}
		if it.Status == StatusConflicted {
			stats.ConflictedCount++
		}
		if stats.EmbeddingEnabled && it.Tier != TierShadow && (len(it.Embedding) == 0 || it.EmbeddingModel != stats.EmbeddingModel) {
			stats.StaleEmbeddingCount++
		}
	}

	return stats, nil
}

// RebuildEmbeddings re-embeds all non-shadow memories with the currently
// configured Chinese/multilingual embedding model.
func (m *Manager) RebuildEmbeddings(ctx context.Context) (updated int, err error) {
	cfg := m.cfg()
	client := m.embedClient(cfg)
	if client == nil {
		return 0, errors.New("尚未启用或配置 Embedding 服务")
	}
	items, err := m.store.ListItems(ctx, ListFilter{})
	if err != nil {
		return 0, err
	}
	targets := make([]Item, 0, len(items))
	for _, it := range items {
		if it.Tier == TierShadow {
			continue
		}
		targets = append(targets, it)
	}
	if len(targets) == 0 {
		return 0, nil
	}

	const batchSize = 8
	for start := 0; start < len(targets); start += batchSize {
		end := min(start+batchSize, len(targets))
		batch := targets[start:end]
		texts := make([]string, len(batch))
		for i, it := range batch {
			texts[i] = it.Title + "\n" + it.Content
		}
		vecs, err := client.EmbedBatch(ctx, texts, false)
		if err != nil {
			return updated, err
		}
		for i, it := range batch {
			if i >= len(vecs) || len(vecs[i]) == 0 {
				continue
			}
			it.Embedding = vecs[i]
			it.EmbeddingDim = len(vecs[i])
			it.EmbeddingModel = strings.TrimSpace(client.Model)
			if err := m.store.UpsertItem(ctx, it); err != nil {
				return updated, err
			}
			updated++
		}
	}
	return updated, nil
}

// TestEmbedding validates the configured (or candidate) embedding endpoint
// using a short Chinese probe sentence and returns vector dimension + latency.
func (m *Manager) TestEmbedding(ctx context.Context, url, apiKey, model, queryPrefix string, dim int) (int, int64, error) {
	if strings.TrimSpace(apiKey) == "" {
		apiKey = m.cfg().EmbeddingAPIKey
	}
	client := &EmbedClient{
		BaseURL:     url,
		APIKey:      apiKey,
		Model:       model,
		QueryPrefix: queryPrefix,
		Dimensions:  dim,
		OnUsage:     m.embedUsageHook(),
	}
	start := time.Now()
	vec, err := client.EmbedQuery(ctx, "测试中文记忆语义向量连通性与维度")
	if err != nil {
		return 0, 0, err
	}
	return len(vec), time.Since(start).Milliseconds(), nil
}

// ListProposals returns Dream consolidation proposals.
func (m *Manager) ListProposals(ctx context.Context, status string, limit int) ([]Proposal, error) {
	if limit <= 0 {
		limit = 50
	}
	return m.store.ListProposals(ctx, status, limit)
}

// ListRuns returns recent Dream run audit logs.
func (m *Manager) ListRuns(ctx context.Context, limit int) ([]Run, error) {
	if limit <= 0 {
		limit = 20
	}
	return m.store.ListRuns(ctx, limit)
}

// RecoverInterruptedRuns marks any stale `running` Dream audit logs left behind
// by a previous process exit or abrupt cancellation as `failed`.
func (m *Manager) RecoverInterruptedRuns(ctx context.Context) (int64, error) {
	return m.store.RecoverInterruptedRuns(ctx, "上次 Dream 整理因服务重启或请求中断未完成", m.now().UnixMilli())
}

func (m *Manager) resolveScanSince(ctx context.Context, lastSuccess *Run) time.Time {
	var cursorMs int64
	if c, err := m.store.LastCursorAt(ctx); err == nil && c > 0 {
		cursorMs = c
	}
	// Legacy fallback for succeeded runs recorded before CursorAt existed:
	// rewind FinishedAt by the 5m idle guard window so sessions ending just
	// before that run are never permanently skipped.
	if lastSuccess != nil && lastSuccess.CursorAt == 0 && lastSuccess.FinishedAt > 0 {
		legacy := time.UnixMilli(lastSuccess.FinishedAt).Add(-dreamIdleOverlap).UnixMilli()
		if legacy > cursorMs {
			cursorMs = legacy
		}
	}
	if cursorMs <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(cursorMs)
}

func (m *Manager) autoFailureBackoffActive(ctx context.Context, now time.Time) bool {
	recent, err := m.store.ListRuns(ctx, 5)
	if err != nil || len(recent) == 0 || recent[0].Status != "failed" {
		return false
	}
	failures := 0
	for _, r := range recent {
		if r.Status != "failed" {
			break
		}
		failures++
	}
	lastFailedAt := recent[0].FinishedAt
	if lastFailedAt <= 0 {
		lastFailedAt = recent[0].StartedAt
	}
	if lastFailedAt <= 0 {
		return false
	}
	cooldown := dreamAutoRetryBaseBackoff
	for i := 1; i < failures && cooldown < dreamAutoRetryMaxBackoff; i++ {
		cooldown *= 2
	}
	if cooldown > dreamAutoRetryMaxBackoff {
		cooldown = dreamAutoRetryMaxBackoff
	}
	return now.Sub(time.UnixMilli(lastFailedAt)) < cooldown
}

func (m *Manager) persistRun(ctx context.Context, run Run) {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = m.store.UpsertRun(persistCtx, run)
}

// ApproveProposal applies a pending Dream proposal to the memory store.
func (m *Manager) ApproveProposal(ctx context.Context, proposalID string) (*Proposal, *Item, error) {
	prop, err := m.store.GetProposal(ctx, strings.TrimSpace(proposalID))
	if err != nil || prop == nil {
		return nil, nil, errors.New("未找到该梦境提案")
	}
	if prop.Status != "pending" {
		return prop, nil, nil
	}

	var affected *Item
	switch prop.Action {
	case ProposalCreate:
		affected, err = m.Create(ctx, CreateInput{
			Scope:           prop.Scope,
			ProjectID:       prop.ProjectID,
			Tier:            TierWorking,
			Kind:            prop.Kind,
			Status:          StatusConfirmed,
			Veracity:        VeracityConfirmed,
			Title:           prop.Title,
			Content:         prop.Content,
			Tags:            prop.Tags,
			Importance:      prop.Importance,
			SourceSessionID: prop.SourceSessionID,
		})
	case ProposalPromoteCore:
		core := TierCore
		confirmed := StatusConfirmed
		affected, err = m.Update(ctx, prop.TargetID, UpdateInput{
			Tier:   &core,
			Status: &confirmed,
		})
	case ProposalUpdate, ProposalResolveConflict:
		confirmed := StatusConfirmed
		ver := VeracityConfirmed
		affected, err = m.Update(ctx, prop.TargetID, UpdateInput{
			Title:      &prop.Title,
			Content:    &prop.Content,
			Tags:       &prop.Tags,
			Importance: &prop.Importance,
			Status:     &confirmed,
			Veracity:   &ver,
		})
		if err == nil && prop.SecondaryID != "" {
			_, _ = m.ArchiveToShadow(ctx, prop.SecondaryID, "冲突裁决已由新记忆替换", prop.TargetID)
		}
	case ProposalArchive:
		affected, err = m.ArchiveToShadow(ctx, prop.TargetID, prop.Reason, "")
	default:
		err = fmt.Errorf("未知的提案动作: %s", prop.Action)
	}
	if err != nil {
		return nil, nil, err
	}

	prop.Status = "approved"
	prop.ResolvedAt = m.now().UnixMilli()
	if err := m.store.UpsertProposal(ctx, *prop); err != nil {
		return nil, affected, err
	}
	return prop, affected, nil
}

// RejectProposal marks a pending Dream proposal as rejected without mutating memories.
func (m *Manager) RejectProposal(ctx context.Context, proposalID string) (*Proposal, error) {
	prop, err := m.store.GetProposal(ctx, strings.TrimSpace(proposalID))
	if err != nil || prop == nil {
		return nil, errors.New("未找到该梦境提案")
	}
	if prop.Status != "pending" {
		return prop, nil
	}
	prop.Status = "rejected"
	prop.ResolvedAt = m.now().UnixMilli()
	if err := m.store.UpsertProposal(ctx, *prop); err != nil {
		return nil, err
	}
	return prop, nil
}

// RunDream executes the 5-phase Dream consolidation cycle:
//  1. Scan (check dual gate unless forced; fetch recent sessions)
//  2. Extract (LLM-backed Chinese-aware candidate extraction from recent sessions)
//  3. Consolidate (deduplicate, promote tentative→confirmed, emit proposals or auto-apply)
//  4. Sleep Promote (Mnemopi working → episodic Tier 1 past TTL/2)
//  5. Decay & Degrade (Tier 1→2→3 degradation + Weibull decay → shadow)
func (m *Manager) RunDream(ctx context.Context, trigger string, force bool) (*Run, error) {
	cfg := m.cfg()
	if !force && (!cfg.Enabled || !cfg.DreamEnabled) {
		return nil, nil
	}

	m.dreamMu.Lock()
	if m.dreamRunning {
		m.dreamMu.Unlock()
		return nil, errors.New("梦境整理正在运行中，请稍候")
	}
	m.dreamRunning = true
	m.dreamPhase = "scan"
	completeFn := m.completeFn
	sessionsFn := m.sessionsFn
	m.dreamMu.Unlock()

	defer func() {
		m.dreamMu.Lock()
		m.dreamRunning = false
		m.dreamPhase = ""
		m.dreamMu.Unlock()
	}()

	setPhase := func(phase string) {
		m.dreamMu.Lock()
		m.dreamPhase = phase
		m.dreamMu.Unlock()
	}

	now := m.now()
	lastSuccess, _ := m.store.LastSuccessfulRun(ctx)
	var since time.Time
	if lastSuccess != nil && lastSuccess.FinishedAt > 0 {
		since = time.UnixMilli(lastSuccess.FinishedAt)
	}
	scanSince := m.resolveScanSince(ctx, lastSuccess)

	// Dual gate for automatic runs: interval hours + minimum new sessions,
	// plus exponential retry cooldown after consecutive failures.
	if !force {
		if !since.IsZero() && now.Sub(since) < time.Duration(cfg.DreamIntervalHours)*time.Hour {
			return nil, nil
		}
		if m.autoFailureBackoffActive(ctx, now) {
			return nil, nil
		}
	}

	var transcripts []SessionTranscript
	if sessionsFn != nil {
		if list, err := sessionsFn(ctx, scanSince, dreamMaxSessionsPerRun); err == nil {
			transcripts = list
		}
	}
	if !force && len(transcripts) < cfg.DreamMinSessions {
		return nil, nil
	}

	run := Run{
		ID:              newMemoryID("drm"),
		Trigger:         trigger,
		Status:          "running",
		Phase:           "scan",
		SessionsScanned: len(transcripts),
		StartedAt:       now.UnixMilli(),
	}
	m.persistRun(ctx, run)

	existing, err := m.store.ListItems(ctx, ListFilter{})
	if err != nil {
		run.Status = "failed"
		run.Error = err.Error()
		run.FinishedAt = m.now().UnixMilli()
		run.DurationMs = max(0, run.FinishedAt-run.StartedAt)
		m.persistRun(ctx, run)
		return &run, err
	}

	// Phase 2 & 3: Extract & Consolidate from recent sessions via fast LLM in small batches.
	var extractErr error
	extractedSessions := 0
	var maxExtractedAt time.Time
	if completeFn != nil && len(transcripts) > 0 {
		for start := 0; start < len(transcripts); start += dreamExtractBatchSize {
			if err := ctx.Err(); err != nil {
				extractErr = err
				break
			}
			end := min(start+dreamExtractBatchSize, len(transcripts))
			batch := transcripts[start:end]

			setPhase("extract")
			run.Phase = "extract"
			m.persistRun(ctx, run)

			candidates, err := extractDreamCandidates(ctx, completeFn, batch, existing, now)
			if err != nil {
				extractErr = err
				break
			}

			setPhase("consolidate")
			run.Phase = "consolidate"
			m.persistRun(ctx, run)

			existing = m.applyDreamCandidates(ctx, &run, candidates, existing, cfg.DreamMergeMode)
			extractedSessions += len(batch)
			for _, tr := range batch {
				if tr.UpdatedAt.After(maxExtractedAt) {
					maxExtractedAt = tr.UpdatedAt
				}
			}
		}
	}

	// If caller context was canceled (e.g. browser disconnected or shutdown),
	// finalize immediately with a detached write context so the audit row never
	// stays stuck in `running`.
	if ctx.Err() != nil {
		if extractErr == nil {
			extractErr = ctx.Err()
		}
		if extractedSessions > 0 && !maxExtractedAt.IsZero() {
			run.CursorAt = maxExtractedAt.UnixMilli()
		}
		run.Status = "failed"
		run.Error = extractErr.Error()
		run.FinishedAt = m.now().UnixMilli()
		run.DurationMs = max(0, run.FinishedAt-run.StartedAt)
		run.Summary = formatDreamSummary(run, extractedSessions, "整理已中断："+extractErr.Error())
		m.persistRun(ctx, run)
		return &run, extractErr
	}

	// Phase 4: Mnemopi-style working → episodic (Tier 1) sleep promotion past TTL/2.
	setPhase("sleep_promote")
	run.Phase = "sleep_promote"
	m.persistRun(ctx, run)

	promoteCutoff := now.Add(-time.Duration(WorkingMemoryTTLHours/2) * time.Hour).UnixMilli()
	// Refresh list so newly created items are seen.
	allItems, _ := m.store.ListItems(ctx, ListFilter{})
	for i := range allItems {
		it := allItems[i]
		if it.Tier == TierWorking && !it.Pinned && it.CreatedAt > 0 && it.CreatedAt <= promoteCutoff {
			it.Tier = TierEpisodic
			it.DegradeTier = 1
			if it.Status == StatusTentative && it.RecallCount >= 2 {
				it.Status = StatusConfirmed
			}
			it.UpdatedAt = now.UnixMilli()
			EnrichComputed(&it, now)
			if err := m.store.UpsertItem(ctx, it); err == nil {
				run.PromotedCount++
			}
			allItems[i] = it
		}
	}

	// Phase 5: Tier 1→2→3 degradation + Weibull strength decay → shadow.
	setPhase("decay_degrade")
	run.Phase = "decay_degrade"
	m.persistRun(ctx, run)

	tier2Cutoff := now.Add(-Tier2DegradeDays * 24 * time.Hour).UnixMilli()
	tier3Cutoff := now.Add(-Tier3DegradeDays * 24 * time.Hour).UnixMilli()

	for i := range allItems {
		it := allItems[i]
		if it.Tier == TierShadow || it.Pinned {
			continue
		}
		EnrichComputed(&it, now)

		// Softly sink severely decayed items into the Palimpsest shadow layer.
		if it.Strength < ShadowThreshold {
			it.Tier = TierShadow
			it.Status = StatusArchived
			it.ArchiveReason = fmt.Sprintf("长期未命中自然衰减（活跃度 %.0f%%）", it.Strength*100)
			it.UpdatedAt = now.UnixMilli()
			EnrichComputed(&it, now)
			if err := m.store.UpsertItem(ctx, it); err == nil {
				run.ShadowedCount++
			}
			continue
		}

		// Degrade older episodic items gradually while keeping them readable.
		if it.Tier == TierEpisodic {
			lastTouch := max(it.LastRecalledAt, it.UpdatedAt)
			if it.DegradeTier <= 1 && lastTouch < tier2Cutoff && it.RecallCount < 3 {
				it.DegradeTier = 2
				it.Content = TruncateRunes(it.Content, 800)
				it.DegradedAt = now.UnixMilli()
				it.SearchTokens = BuildCJKSearchTokens(it.Title, it.Content, it.Tags)
				EnrichComputed(&it, now)
				if err := m.store.UpsertItem(ctx, it); err == nil {
					run.DegradedCount++
				}
			} else if it.DegradeTier == 2 && lastTouch < tier3Cutoff && it.RecallCount < 5 {
				it.DegradeTier = 3
				it.Content = TruncateRunes(it.Content, 360)
				it.DegradedAt = now.UnixMilli()
				it.SearchTokens = BuildCJKSearchTokens(it.Title, it.Content, it.Tags)
				EnrichComputed(&it, now)
				if err := m.store.UpsertItem(ctx, it); err == nil {
					run.DegradedCount++
				}
			}
		}
	}

	run.FinishedAt = m.now().UnixMilli()
	run.DurationMs = max(0, run.FinishedAt-run.StartedAt)

	if extractErr != nil {
		// Never mark an extraction failure as `succeeded`, and only advance the
		// scan cursor up to batches that actually succeeded so failed sessions
		// are retried on the next run instead of being permanently skipped.
		if extractedSessions > 0 && !maxExtractedAt.IsZero() {
			run.CursorAt = maxExtractedAt.UnixMilli()
		}
		run.Status = "failed"
		run.Phase = "extract"
		run.Error = extractErr.Error()
		note := "会话抽取失败：" + extractErr.Error()
		if extractedSessions > 0 {
			note = "部分会话抽取失败：" + extractErr.Error()
		}
		run.Summary = formatDreamSummary(run, extractedSessions, note)
		m.persistRun(ctx, run)
		return &run, extractErr
	}

	// Advance the session scan cursor cleanly:
	//  - Full batch (possible backlog remaining): advance only to the newest
	//    extracted session so older backlog is drained on subsequent runs.
	//  - Caught up (< limit): advance to `now - 5m` (the idle guard boundary),
	//    keeping active sessions eligible next time.
	//  - If sessions existed but no completeFn was wired, do not skip them.
	if len(transcripts) == 0 || completeFn != nil {
		idleWatermark := now.Add(-dreamIdleOverlap).UnixMilli()
		prevCursor := int64(0)
		if !scanSince.IsZero() {
			prevCursor = scanSince.UnixMilli()
		}
		switch {
		case len(transcripts) >= dreamMaxSessionsPerRun && !maxExtractedAt.IsZero():
			run.CursorAt = max(prevCursor, maxExtractedAt.UnixMilli())
		default:
			nextCursor := max(prevCursor, idleWatermark)
			if !maxExtractedAt.IsZero() && maxExtractedAt.UnixMilli() > nextCursor {
				nextCursor = maxExtractedAt.UnixMilli()
			}
			run.CursorAt = nextCursor
		}
	}

	run.Status = "succeeded"
	run.Phase = "done"
	run.Summary = formatDreamSummary(run, extractedSessions, "")
	m.persistRun(ctx, run)
	return &run, nil
}

func formatDreamSummary(run Run, extractedSessions int, note string) string {
	scannedPart := fmt.Sprintf("扫描 %d 个会话", run.SessionsScanned)
	if run.SessionsScanned > 0 && extractedSessions < run.SessionsScanned && note != "" {
		scannedPart = fmt.Sprintf("扫描 %d 个会话（已抽取 %d/%d）", run.SessionsScanned, extractedSessions, run.SessionsScanned)
	}
	summaryParts := []string{
		scannedPart,
		fmt.Sprintf("新增 %d", run.CreatedCount),
		fmt.Sprintf("晋升 %d", run.PromotedCount),
		fmt.Sprintf("退化 %d", run.DegradedCount),
		fmt.Sprintf("沉入阴影 %d", run.ShadowedCount),
		fmt.Sprintf("待审提案 %d", run.ProposalsCount),
	}
	base := strings.Join(summaryParts, " · ")
	if strings.TrimSpace(note) != "" {
		return base + "（" + strings.TrimSpace(note) + "）"
	}
	return base
}

type dreamCandidate struct {
	Action          string   `json:"action"` // create | update | promote_core
	TargetID        string   `json:"target_id"`
	Scope           string   `json:"scope"` // global | project
	ProjectID       string   `json:"project_id"`
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	Content         string   `json:"content"`
	Tags            []string `json:"tags"`
	Importance      float64  `json:"importance"`
	Reason          string   `json:"reason"`
	SourceSessionID string   `json:"source_session_id"`
}

func extractDreamCandidates(
	ctx context.Context,
	complete CompleteFunc,
	transcripts []SessionTranscript,
	existing []Item,
	now time.Time,
) ([]dreamCandidate, error) {
	var existingBuf strings.Builder
	count := 0
	for _, it := range existing {
		if it.Tier == TierShadow || count >= 40 {
			continue
		}
		fmt.Fprintf(&existingBuf, "- [%s] (%s/%s) %s: %s\n", it.ID, it.Tier, it.Kind, it.Title, TruncateRunes(it.Content, 120))
		count++
	}

	var convBuf strings.Builder
	for _, tr := range transcripts {
		fmt.Fprintf(&convBuf, "=== 会话 %s (project=%s, title=%s) ===\n%s\n\n",
			tr.SessionID, tr.ProjectID, tr.Title, TruncateRunes(tr.Text, 3500))
	}

	systemPrompt := fmt.Sprintf(`你是 PineCode 的 Dream 夜间记忆整理引擎。今天日期是 %s。
任务：从近期对话中提炼真正值得跨会话长期保留的高价值记忆。

优先级（从高到低）：
1. correction（用户纠错、明确禁令、踩坑教训）
2. preference（长期偏好、工作风格、语言/工具选择）
3. decision（架构决策、技术选型、关键约定）
4. workflow（可复用流程、部署/构建命令）
5. fact（稳定的环境/项目/人员事实）

硬性规则：
- 沿用用户语言（中文为主），原样保留代码标识符、命令、文件路径与库名。
- 跳过一次性临时任务状态、具体报错堆栈、已存在于现有记忆中的重复内容。
- 将“昨天/上周”等相对时间转换为绝对日期。
- 若无值得保留的新记忆，返回空数组 []。

只输出合法 JSON 数组，每项结构：
{
  "action": "create" | "update" | "promote_core",
  "target_id": "仅 update/promote_core 时填写已有记忆 ID",
  "scope": "global" | "project",
  "project_id": "scope=project 时填写对应会话的 project",
  "kind": "preference" | "correction" | "fact" | "decision" | "workflow",
  "title": "简短标题（<=24字）",
  "content": "高密度记忆正文（1-3句）",
  "tags": ["标签1", "标签2"],
  "importance": 0.5-0.95,
  "reason": "为何值得记住或修改（1句）",
  "source_session_id": "来源会话ID"
}`, now.Format("2006-01-02"))

	userPrompt := fmt.Sprintf("现有活跃记忆：\n%s\n\n近期会话片段：\n%s", existingBuf.String(), convBuf.String())
	raw, err := complete(ctx, systemPrompt, userPrompt)
	if err != nil {
		return nil, err
	}

	jsonText := extractJSONArray(raw)
	if jsonText == "" {
		return nil, nil
	}
	var out []dreamCandidate
	if err := json.Unmarshal([]byte(jsonText), &out); err != nil {
		return nil, fmt.Errorf("解析 Dream 抽取结果失败: %w", err)
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out, nil
}

func (m *Manager) applyDreamCandidates(
	ctx context.Context,
	run *Run,
	candidates []dreamCandidate,
	existing []Item,
	mergeMode string,
) []Item {
	r := redact.Default()
	nowMs := m.now().UnixMilli()
	pendingProps, _ := m.store.ListProposals(ctx, "pending", 200)

	for _, cand := range candidates {
		content := strings.TrimSpace(r.RedactString(cand.Content))
		title := strings.TrimSpace(r.RedactString(cand.Title))
		if content == "" {
			continue
		}
		if title == "" {
			title = TruncateRunes(firstLineOf(content), 40)
		}

		// Check near-duplicate against existing non-shadow memories.
		var dup *Item
		for i := range existing {
			if existing[i].Tier == TierShadow {
				continue
			}
			if LexicalScore(title+" "+content, existing[i].Title, existing[i].Content, existing[i].Tags) >= 0.85 {
				dup = &existing[i]
				break
			}
		}

		action := ProposalCreate
		targetID := strings.TrimSpace(cand.TargetID)
		switch cand.Action {
		case "update":
			if targetID != "" {
				action = ProposalUpdate
			}
		case "promote_core":
			if targetID != "" {
				action = ProposalPromoteCore
			}
		default:
			if dup != nil {
				// Reinforce existing duplicate instead of creating noise.
				dup.RecallCount++
				dup.LastRecalledAt = nowMs
				if dup.Status == StatusTentative {
					dup.Status = StatusConfirmed
					run.PromotedCount++
				}
				_ = m.store.UpsertItem(ctx, *dup)
				continue
			}
		}

		scope := ScopeGlobal
		if cand.Scope == "project" && strings.TrimSpace(cand.ProjectID) != "" {
			scope = ScopeProject
		}
		imp := clamp01(cand.Importance)
		if imp < 0.4 {
			imp = 0.65
		}
		tags := cleanTags(cand.Tags, r)

		// In `review` mode, queue human-reviewable proposals (Letta explicit mode).
		if mergeMode != "auto" || action == ProposalPromoteCore || action == ProposalUpdate {
			isDupPending := false
			for _, p := range pendingProps {
				if p.Action == action && targetID != "" && p.TargetID == targetID {
					isDupPending = true
					break
				}
				if p.Action == action && LexicalScore(title+" "+content, p.Title, p.Content, p.Tags) >= 0.85 {
					isDupPending = true
					break
				}
			}
			if isDupPending {
				continue
			}
			prop := Proposal{
				ID:              newMemoryID("prp"),
				RunID:           run.ID,
				Action:          action,
				TargetID:        targetID,
				Scope:           scope,
				ProjectID:       strings.TrimSpace(cand.ProjectID),
				Kind:            normalizeKind(Kind(cand.Kind)),
				Title:           title,
				Content:         content,
				Tags:            tags,
				Importance:      round3(imp),
				Reason:          strings.TrimSpace(r.RedactString(cand.Reason)),
				SourceSessionID: strings.TrimSpace(cand.SourceSessionID),
				Status:          "pending",
				CreatedAt:       nowMs,
			}
			if err := m.store.UpsertProposal(ctx, prop); err == nil {
				run.ProposalsCount++
				pendingProps = append(pendingProps, prop)
			}
			continue
		}

		if created, err := m.Create(ctx, CreateInput{
			Scope:           scope,
			ProjectID:       cand.ProjectID,
			Tier:            TierWorking,
			Kind:            Kind(cand.Kind),
			Status:          StatusTentative,
			Veracity:        VeracityInferred,
			Title:           title,
			Content:         content,
			Tags:            tags,
			Importance:      imp,
			SourceSessionID: cand.SourceSessionID,
		}); err == nil && created != nil {
			run.CreatedCount++
			existing = append(existing, *created)
		}
	}
	return existing
}

func extractJSONArray(raw string) string {
	start := strings.IndexByte(raw, '[')
	end := strings.LastIndexByte(raw, ']')
	if start < 0 || end <= start {
		return ""
	}
	return raw[start : end+1]
}

func normalizeTier(t Tier) Tier {
	switch t {
	case TierCore, TierWorking, TierEpisodic, TierShadow:
		return t
	default:
		return TierWorking
	}
}

func normalizeKind(k Kind) Kind {
	switch k {
	case KindPreference, KindCorrection, KindFact, KindDecision, KindWorkflow:
		return k
	default:
		return KindFact
	}
}

func normalizeVeracity(v Veracity) Veracity {
	switch v {
	case VeracityStated, VeracityConfirmed, VeracityUnknown, VeracityInferred, VeracityImported, VeracityTool, VeracityFalse:
		return v
	default:
		return VeracityStated
	}
}

func normalizeStatus(s Status) Status {
	switch s {
	case StatusTentative, StatusConfirmed, StatusConflicted, StatusArchived:
		return s
	default:
		return ""
	}
}

func cleanTags(tags []string, r *redact.Redactor) []string {
	if len(tags) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		clean := strings.TrimSpace(r.RedactString(t))
		if clean == "" {
			continue
		}
		key := strings.ToLower(clean)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, TruncateRunes(clean, 24))
		if len(out) >= 10 {
			break
		}
	}
	return out
}

func firstLineOf(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return strings.TrimSpace(s)
}

func newMemoryID(prefix string) string {
	return idgen.PrefixedULID(prefix + "_")
}
