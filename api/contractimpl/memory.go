package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"auth/api/contract"
	"auth/internal/core/memory"
	"auth/internal/llm"
	"auth/internal/llm/statistics"
	"auth/model"
	"auth/service/provider"
	"auth/utils"
)

func memoryConfigFromApp() memory.Config {
	m := agentConfig().Memory
	return memory.Config{
		Enabled:              m.IsEnabled(),
		CoreTokenBudget:      m.EffectiveCoreTokenBudget(),
		AutoRecall:           m.AutoRecallEnabled(),
		DreamEnabled:         m.DreamEnabled,
		DreamIntervalHours:   m.EffectiveDreamIntervalHours(),
		DreamMinSessions:     m.EffectiveDreamMinSessions(),
		DreamMergeMode:       m.EffectiveDreamMergeMode(),
		DreamModel:           strings.TrimSpace(m.DreamModel),
		EmbeddingEnabled:     m.EmbeddingEnabled,
		EmbeddingURL:         strings.TrimSpace(m.EmbeddingURL),
		EmbeddingAPIKey:      strings.TrimSpace(m.EmbeddingAPIKey),
		HasEmbeddingAPIKey:   strings.TrimSpace(m.EmbeddingAPIKey) != "",
		EmbeddingModel:       strings.TrimSpace(m.EmbeddingModel),
		EmbeddingQueryPrefix: m.EmbeddingQueryPrefix,
		EmbeddingDim:         m.EmbeddingDim,
	}
}

func publicMemoryConfig() memory.Config {
	cfg := memoryConfigFromApp()
	// Never echo raw API key back over HTTP; UI uses HasEmbeddingAPIKey.
	cfg.EmbeddingAPIKey = ""
	return cfg
}

func newMemoryManager(d Deps) *memory.Manager {
	var store memory.Store
	if d.DB != nil {
		store = model.NewMemoryStoreWithDB(d.DB)
	} else {
		store = model.NewMemoryStore()
	}
	mgr := memory.NewManager(store, memoryConfigFromApp)
	mgr.SetDreamProviders(d.dreamCompleteFunc(), d.dreamSessionFeedFunc())
	mgr.SetEmbedUsageHook(d.recordMemoryEmbedUsage)
	return mgr
}

func embeddingProviderName(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "embedding"
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(host, "siliconflow"):
		return "siliconflow"
	case strings.Contains(host, "dashscope") || strings.Contains(host, "aliyuncs"):
		return "dashscope"
	case strings.Contains(host, "openai.com"):
		return "openai"
	case host == "127.0.0.1" || host == "localhost" || host == "::1":
		if u.Port() == "11434" {
			return "ollama"
		}
		return "local-embedding"
	default:
		return host
	}
}

func (d Deps) recordMemoryEmbedUsage(ctx context.Context, u memory.EmbedUsage) {
	if d.Statistics == nil {
		return
	}
	prov := embeddingProviderName(u.BaseURL)
	statsCtx, rec := statistics.Begin(ctx, d.Statistics, statistics.Event{
		Provider: prov,
		Model:    u.Model,
		Source:   "memory-embedding",
		Requests: 1,
	}, func(err error) { log.Printf("record memory-embedding statistics: %v", err) })
	defer rec.Finish()

	dur := u.DurationMS
	status := u.StatusCode
	if status == 0 && u.ErrorMessage == "" {
		status = http.StatusOK
	}
	var inPtr *int64
	if u.InputTokens > 0 {
		v := u.InputTokens
		inPtr = &v
	}
	statistics.RecordCallWithMetrics(statsCtx, statistics.CallMetrics{
		Provider:     prov,
		Model:        u.Model,
		Input:        inPtr,
		DurationMS:   &dur,
		StatusCode:   status,
		ErrorMessage: u.ErrorMessage,
	})
}

func recordBackgroundCompleteUsage(
	ctx context.Context,
	store *statistics.Store,
	base statistics.Event,
	reasoning string,
	started time.Time,
	resp *llm.Response,
	callErr error,
) {
	if store == nil {
		return
	}
	if base.Requests == 0 {
		base.Requests = 1
	}
	statsCtx, rec := statistics.Begin(ctx, store, base, func(err error) {
		log.Printf("record %s statistics: %v", base.Source, err)
	})
	defer rec.Finish()

	dur := time.Since(started).Milliseconds()
	m := statistics.CallMetrics{
		Provider:   base.Provider,
		Model:      base.Model,
		Reasoning:  reasoning,
		DurationMS: &dur,
		StatusCode: http.StatusOK,
	}
	if resp != nil {
		if resp.Model != "" {
			m.Model = resp.Model
		}
		if resp.InputTokens > 0 || resp.UsageKnown {
			v := int64(resp.InputTokens)
			m.Input = &v
		}
		if resp.OutputTokens > 0 || resp.UsageKnown {
			v := int64(resp.OutputTokens)
			m.Output = &v
		}
		if resp.CachedInputTokens > 0 {
			v := int64(resp.CachedInputTokens)
			m.Cached = &v
		}
		if resp.CacheWriteInputTokens > 0 {
			v := int64(resp.CacheWriteInputTokens)
			m.CacheCreation = &v
		}
	}
	if callErr != nil {
		m.StatusCode = http.StatusInternalServerError
		m.ErrorMessage = callErr.Error()
	}
	statistics.RecordCallWithMetrics(statsCtx, m)
}

func (d Deps) dreamCompleteFunc() memory.CompleteFunc {
	return func(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
		db, err := d.db()
		if err != nil {
			return "", err
		}
		rows, err := provider.List(db)
		if err != nil {
			return "", err
		}
		cfg := agentConfig()

		var selected model.ProviderModel
		var modelID, variant string
		dreamModel := strings.TrimSpace(cfg.Memory.DreamModel)
		if dreamModel == "" {
			dreamModel = strings.TrimSpace(cfg.Agents["title"].Model)
		}
		if dreamModel != "" {
			var ref string
			ref, variant, _ = strings.Cut(dreamModel, "#")
			selected, modelID, err = resolveTeamModel(rows, ref)
		}
		if dreamModel == "" || err != nil || !selected.Enabled || selected.Type == "acp" {
			var ok bool
			selected, modelID, ok = pickNonACPProviderModel(rows)
			if !ok {
				return "", errors.New("未找到可用的非 ACP 模型供应商用于 Dream 整理")
			}
			variant = ""
		}

		settings, _ := cfg.ModelSettingsFor(modelReference(selected, modelID))
		if variant != "" && variant != "inherit" {
			settings.ReasoningDefault = variant
		}
		p, err := llm.NewProvider(providerInputFromRow(selected, modelID, settings))
		if err != nil {
			return "", err
		}
		callCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		started := time.Now()
		resp, err := p.Complete(callCtx, []llm.Message{
			{Role: llm.RoleSystem, Content: systemPrompt},
			{Role: llm.RoleUser, Content: userPrompt},
		}, nil)
		recordBackgroundCompleteUsage(ctx, d.Statistics, statistics.Event{
			Provider: selected.Name,
			Model:    modelID,
			Source:   "memory-dream",
			Requests: 1,
		}, variant, started, resp, err)
		if err != nil {
			return "", err
		}
		if resp == nil {
			return "", errors.New("梦境模型未返回响应")
		}
		return resp.Content, nil
	}
}

func (d Deps) dreamSessionFeedFunc() memory.SessionFeedFunc {
	return func(ctx context.Context, since time.Time, limit int) ([]memory.SessionTranscript, error) {
		db, err := d.db()
		if err != nil {
			return nil, err
		}
		if limit <= 0 {
			limit = 10
		}
		// Only inspect sessions that have been idle for at least 5 minutes so we
		// never summarize an actively streaming conversation. Scan oldest-first
		// so a large backlog drains cleanly across runs without skipping history.
		idleCutoff := time.Now().Add(-5 * time.Minute).UnixMilli()
		pageSize := max(limit*2, 24)
		const maxScanRows = 500

		out := make([]memory.SessionTranscript, 0, limit)
		for offset := 0; len(out) < limit && offset < maxScanRows; offset += pageSize {
			q := db.WithContext(ctx).Model(&model.SessionModel{}).
				Where("parent_id = '' AND time_archived = 0 AND time_updated <= ?", idleCutoff)
			if !since.IsZero() {
				q = q.Where("time_updated > ?", since.UnixMilli())
			}
			var sessions []model.SessionModel
			if err := q.Order("time_updated ASC").Offset(offset).Limit(pageSize).Find(&sessions).Error; err != nil {
				return nil, err
			}
			if len(sessions) == 0 {
				break
			}
			for _, sess := range sessions {
				if len(out) >= limit {
					break
				}
				var entries []model.SessionEntryModel
				if err := db.WithContext(ctx).
					Where("session_id = ? AND type = ?", sess.ID, "message").
					Order("seq ASC").Limit(60).Find(&entries).Error; err != nil {
					continue
				}
				var b strings.Builder
				for _, e := range entries {
					role, text := extractEntryRoleAndText(e.Data)
					if text == "" {
						continue
					}
					b.WriteString(role)
					b.WriteString(": ")
					b.WriteString(memory.TruncateRunes(text, 600))
					b.WriteByte('\n')
				}
				if b.Len() == 0 {
					continue
				}
				out = append(out, memory.SessionTranscript{
					SessionID: sess.ID,
					ProjectID: sess.ProjectID,
					Title:     sess.Title,
					UpdatedAt: time.UnixMilli(sess.TimeUpdated),
					Text:      b.String(),
				})
			}
			if len(sessions) < pageSize {
				break
			}
		}
		return out, nil
	}
}

func extractEntryRoleAndText(raw string) (string, string) {
	if strings.TrimSpace(raw) == "" {
		return "", ""
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return "", ""
	}
	if nested, ok := payload["message"].(map[string]any); ok && nested != nil {
		payload = nested
	}
	role, _ := payload["role"].(string)
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "user":
		role = "User"
	case "assistant":
		role = "Assistant"
	default:
		return "", ""
	}
	var parts []string
	if s, ok := payload["text"].(string); ok && strings.TrimSpace(s) != "" {
		parts = append(parts, strings.TrimSpace(s))
	}
	if s, ok := payload["content"].(string); ok && strings.TrimSpace(s) != "" {
		parts = append(parts, strings.TrimSpace(s))
	}
	if content, ok := payload["content"].([]any); ok {
		for _, item := range content {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if typ, _ := m["type"].(string); typ == "text" {
				if t, _ := m["text"].(string); strings.TrimSpace(t) != "" {
					parts = append(parts, strings.TrimSpace(t))
				}
			}
		}
	}
	return role, strings.Join(parts, "\n")
}

func (d Deps) memoryOverview(ctx context.Context, req *contract.MemoryOverviewRequest) (*contract.MemoryOverviewResponse, error) {
	projectID := ""
	if req != nil {
		projectID = strings.TrimSpace(req.ProjectID)
	}
	stats, err := d.Memory.Stats(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return &contract.MemoryOverviewResponse{
		Body: contract.MemoryOverviewBody{
			Stats:   stats,
			Config:  publicMemoryConfig(),
			Presets: memory.EmbeddingPresets(),
		},
	}, nil
}

func (d Deps) memoryConfigUpdate(ctx context.Context, req *contract.MemoryConfigUpdateRequest) (*contract.MemoryOverviewResponse, error) {
	cfg := utils.Current()
	m := &cfg.Agent.Memory
	b := req.Body
	if b.Enabled != nil {
		v := *b.Enabled
		m.Enabled = &v
	}
	if b.CoreTokenBudget != nil {
		m.CoreTokenBudget = *b.CoreTokenBudget
	}
	if b.AutoRecall != nil {
		v := *b.AutoRecall
		m.AutoRecall = &v
	}
	if b.DreamEnabled != nil {
		m.DreamEnabled = *b.DreamEnabled
	}
	if b.DreamIntervalHours != nil {
		m.DreamIntervalHours = *b.DreamIntervalHours
	}
	if b.DreamMinSessions != nil {
		m.DreamMinSessions = *b.DreamMinSessions
	}
	if b.DreamMergeMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*b.DreamMergeMode))
		if mode != "auto" && mode != "review" {
			return nil, humaBadRequest("无效的 Dream 合并模式（仅支持 review / auto）")
		}
		m.DreamMergeMode = mode
	}
	if b.DreamModel != nil {
		m.DreamModel = strings.TrimSpace(*b.DreamModel)
	}
	if b.EmbeddingEnabled != nil {
		m.EmbeddingEnabled = *b.EmbeddingEnabled
	}
	if b.EmbeddingURL != nil {
		m.EmbeddingURL = strings.TrimSpace(*b.EmbeddingURL)
	}
	if b.EmbeddingAPIKey != nil {
		trimmed := strings.TrimSpace(*b.EmbeddingAPIKey)
		// Only overwrite when non-empty, or clear explicitly via "__clear__".
		if trimmed == "__clear__" {
			m.EmbeddingAPIKey = ""
		} else if trimmed != "" {
			m.EmbeddingAPIKey = trimmed
		}
	}
	if b.EmbeddingModel != nil {
		m.EmbeddingModel = strings.TrimSpace(*b.EmbeddingModel)
	}
	if b.EmbeddingQueryPrefix != nil {
		m.EmbeddingQueryPrefix = *b.EmbeddingQueryPrefix
	}
	if b.EmbeddingDim != nil {
		if *b.EmbeddingDim < 0 {
			m.EmbeddingDim = 0
		} else {
			m.EmbeddingDim = *b.EmbeddingDim
		}
	}

	if err := utils.WriteConfig(cfg); err != nil {
		return nil, err
	}
	return d.memoryOverview(ctx, nil)
}

func (d Deps) memoryItemList(ctx context.Context, req *contract.MemoryItemListRequest) (*contract.MemoryItemListResponse, error) {
	items, err := d.Memory.List(ctx, memory.ListFilter{
		Scope:     memory.Scope(req.Scope),
		ProjectID: strings.TrimSpace(req.ProjectID),
		Tier:      memory.Tier(req.Tier),
		Kind:      memory.Kind(req.Kind),
		Status:    memory.Status(req.Status),
		Query:     req.Query,
		Sort:      req.Sort,
		Limit:     req.Limit,
		Offset:    req.Offset,
	})
	if err != nil {
		return nil, err
	}
	out := &contract.MemoryItemListResponse{}
	out.Body.Items = items
	return out, nil
}

func (d Deps) memoryItemCreate(ctx context.Context, req *contract.MemoryItemCreateRequest) (*contract.MemoryItemResponse, error) {
	created, err := d.Memory.Create(ctx, memory.CreateInput{
		Scope:      memory.Scope(req.Body.Scope),
		ProjectID:  req.Body.ProjectID,
		Tier:       memory.Tier(req.Body.Tier),
		Kind:       memory.Kind(req.Body.Kind),
		Status:     memory.StatusConfirmed,
		Veracity:   memory.VeracityStated,
		Pinned:     req.Body.Pinned,
		Title:      req.Body.Title,
		Content:    req.Body.Content,
		Tags:       req.Body.Tags,
		Importance: req.Body.Importance,
	})
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.MemoryItemResponse{Body: *created}, nil
}

func (d Deps) memoryItemUpdate(ctx context.Context, req *contract.MemoryItemUpdateRequest) (*contract.MemoryItemResponse, error) {
	var in memory.UpdateInput
	if req.Body.Scope != nil {
		s := memory.Scope(*req.Body.Scope)
		in.Scope = &s
	}
	in.ProjectID = req.Body.ProjectID
	if req.Body.Tier != nil {
		t := memory.Tier(*req.Body.Tier)
		in.Tier = &t
	}
	if req.Body.Kind != nil {
		k := memory.Kind(*req.Body.Kind)
		in.Kind = &k
	}
	if req.Body.Status != nil {
		st := memory.Status(*req.Body.Status)
		in.Status = &st
	}
	if req.Body.Veracity != nil {
		v := memory.Veracity(*req.Body.Veracity)
		in.Veracity = &v
	}
	in.Pinned = req.Body.Pinned
	in.Title = req.Body.Title
	in.Content = req.Body.Content
	in.Tags = req.Body.Tags
	in.Importance = req.Body.Importance

	updated, err := d.Memory.Update(ctx, req.ItemID, in)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.MemoryItemResponse{Body: *updated}, nil
}

func (d Deps) memoryItemWeight(ctx context.Context, req *contract.MemoryItemWeightRequest) (*contract.MemoryItemResponse, error) {
	updated, err := d.Memory.AdjustWeight(ctx, req.ItemID, req.Body.Delta)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.MemoryItemResponse{Body: *updated}, nil
}

func (d Deps) memoryItemArchive(ctx context.Context, req *contract.MemoryItemArchiveRequest) (*contract.MemoryItemResponse, error) {
	archived, err := d.Memory.ArchiveToShadow(ctx, req.ItemID, req.Body.Reason, req.Body.ReplacementID)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.MemoryItemResponse{Body: *archived}, nil
}

func (d Deps) memoryItemRestore(ctx context.Context, req *contract.MemoryItemIDRequest) (*contract.MemoryItemResponse, error) {
	restored, err := d.Memory.RestoreFromShadow(ctx, req.ItemID)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.MemoryItemResponse{Body: *restored}, nil
}

func (d Deps) memoryItemDelete(ctx context.Context, req *contract.MemoryItemIDRequest) (*contract.MemoryEmptyResponse, error) {
	if err := d.Memory.Delete(ctx, req.ItemID); err != nil {
		return nil, err
	}
	return &contract.MemoryEmptyResponse{}, nil
}

func (d Deps) memoryDreamRun(ctx context.Context) (*contract.MemoryDreamRunResponse, error) {
	run, err := d.Memory.RunDream(ctx, "manual", true)
	if err != nil {
		if run != nil {
			// Return the persisted failed run so UI refreshes logs and displays
			// the structured failure status/error instead of a generic 400.
			return &contract.MemoryDreamRunResponse{Body: *run}, nil //nolint:nilerr // failed run is returned in response body
		}
		return nil, humaBadRequest(err.Error())
	}
	if run == nil {
		return &contract.MemoryDreamRunResponse{}, nil
	}
	return &contract.MemoryDreamRunResponse{Body: *run}, nil
}

func (d Deps) memoryDreamRuns(ctx context.Context, req *contract.MemoryDreamRunsRequest) (*contract.MemoryDreamRunsResponse, error) {
	runs, err := d.Memory.ListRuns(ctx, req.Limit)
	if err != nil {
		return nil, err
	}
	out := &contract.MemoryDreamRunsResponse{}
	out.Body.Runs = runs
	return out, nil
}

func (d Deps) memoryDreamProposals(ctx context.Context, req *contract.MemoryDreamProposalsRequest) (*contract.MemoryDreamProposalsResponse, error) {
	proposals, err := d.Memory.ListProposals(ctx, req.Status, req.Limit)
	if err != nil {
		return nil, err
	}
	out := &contract.MemoryDreamProposalsResponse{}
	out.Body.Proposals = proposals
	return out, nil
}

func (d Deps) memoryProposalApprove(ctx context.Context, req *contract.MemoryProposalIDRequest) (*contract.MemoryProposalApproveResponse, error) {
	prop, item, err := d.Memory.ApproveProposal(ctx, req.ProposalID)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	out := &contract.MemoryProposalApproveResponse{}
	out.Body.Proposal = *prop
	out.Body.Item = item
	return out, nil
}

func (d Deps) memoryProposalReject(ctx context.Context, req *contract.MemoryProposalIDRequest) (*contract.MemoryProposalResponse, error) {
	prop, err := d.Memory.RejectProposal(ctx, req.ProposalID)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.MemoryProposalResponse{Body: *prop}, nil
}

func (d Deps) memoryEmbeddingTest(ctx context.Context, req *contract.MemoryEmbeddingTestRequest) (*contract.MemoryEmbeddingTestResponse, error) {
	out := &contract.MemoryEmbeddingTestResponse{}
	dim, latencyMs, err := d.Memory.TestEmbedding(
		ctx,
		req.Body.URL,
		req.Body.APIKey,
		req.Body.Model,
		req.Body.QueryPrefix,
		req.Body.Dim,
	)
	if err != nil {
		out.Body.OK = false
		out.Body.Error = err.Error()
		// Probe endpoint reports connectivity failures in the response body (OK=false) rather than HTTP 500.
		return out, nil //nolint:nilerr // structured probe error returned to UI
	}
	out.Body.OK = true
	out.Body.Dim = dim
	out.Body.LatencyMs = latencyMs
	return out, nil
}

func (d Deps) memoryEmbeddingRebuild(ctx context.Context) (*contract.MemoryEmbeddingRebuildResponse, error) {
	updated, err := d.Memory.RebuildEmbeddings(ctx)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	out := &contract.MemoryEmbeddingRebuildResponse{}
	out.Body.Updated = updated
	return out, nil
}
