package contractimpl

import (
	"context"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/llm/models"
	"auth/utils"
)

func effectiveCatalogSourceURL(configured string) string {
	if s := strings.TrimSpace(configured); s != "" {
		return s
	}
	return models.SourceURL
}

func modelCatalogStatusDTO() contract.ModelCatalogStatus {
	cfg := utils.Current().Agent.ModelCatalog
	st := models.Status()
	return contract.ModelCatalogStatus{
		AutoSync:             cfg.AutoSyncEnabled(),
		SourceURL:            effectiveCatalogSourceURL(cfg.SourceURL),
		Source:               st.Source,
		ModelCount:           int64(st.ModelCount),
		EmbeddedCount:        int64(st.EmbeddedCount),
		OverrideCount:        int64(st.OverrideCount),
		DefaultContextWindow: defaultContextWindow,
		UpdatedAt:            st.UpdatedAt,
		Syncing:              st.Syncing,
		LastError:            st.LastError,
	}
}

func (d Deps) modelCatalogGet() (*contract.ModelCatalogStatusResponse, error) {
	return &contract.ModelCatalogStatusResponse{Body: modelCatalogStatusDTO()}, nil
}

func (d Deps) modelCatalogConfigUpdate(req *contract.ModelCatalogConfigUpdateRequest) (*contract.ModelCatalogStatusResponse, error) {
	if req == nil {
		return nil, humaBadRequest("invalid catalog config payload")
	}

	cfg := utils.Current()
	prevAuto := cfg.Agent.ModelCatalog.AutoSyncEnabled()
	if req.Body.AutoSync != nil {
		v := *req.Body.AutoSync
		cfg.Agent.ModelCatalog.AutoSync = &v
	}
	if req.Body.SourceURL != nil {
		raw := strings.TrimSpace(*req.Body.SourceURL)
		if raw != "" {
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, humaBadRequest("source_url must be a valid http(s) URL")
			}
		}
		cfg.Agent.ModelCatalog.SourceURL = raw
	}

	if err := utils.WriteConfig(cfg); err != nil {
		return nil, err
	}

	if cfg.Agent.ModelCatalog.AutoSyncEnabled() && !prevAuto {
		models.TriggerAsyncSyncIfNeeded(d.Lifetime, effectiveCatalogSourceURL(cfg.Agent.ModelCatalog.SourceURL), func() {
			contract.PublishTypedEvent("model.updated", map[string]any{})
		})
	}

	return &contract.ModelCatalogStatusResponse{Body: modelCatalogStatusDTO()}, nil
}

func (d Deps) modelCatalogSync(ctx context.Context) (*contract.ModelCatalogStatusResponse, error) {
	cfg := utils.Current().Agent.ModelCatalog
	if _, err := models.SyncNow(ctx, effectiveCatalogSourceURL(cfg.SourceURL)); err != nil {
		return nil, huma.Error502BadGateway("model catalog sync failed (offline fallback remains active): " + err.Error())
	}
	// Best-effort refresh of unified capability benchmarks & Command Code plan tables.
	_ = models.SyncBenchmarks(ctx)
	contract.PublishTypedEvent("model.updated", map[string]any{})
	return &contract.ModelCatalogStatusResponse{Body: modelCatalogStatusDTO()}, nil
}

func (d Deps) modelCatalogExport() (*contract.ModelCatalogExportResponse, error) {
	doc := models.Export()
	out := make(map[string]contract.ModelCatalogExportEntry, len(doc.Models))
	for id, m := range doc.Models {
		entry := contract.ModelCatalogExportEntry{
			ContextWindow: m.ContextWindow,
			MaxTokens:     m.MaxTokens,
			Multimodal:    m.Multimodal,
		}
		if m.Price != nil {
			entry.Price = &contract.ModelCatalogExportPrice{
				Input:  m.Price.Input,
				Output: m.Price.Output,
				Cached: m.Price.Cached,
			}
		}
		out[id] = entry
	}
	return &contract.ModelCatalogExportResponse{
		Body: contract.ModelCatalogExportBody{
			Version:   doc.Version,
			Source:    doc.Source,
			UpdatedAt: doc.UpdatedAt,
			Models:    out,
		},
	}, nil
}

func (d Deps) modelCatalogImport(req *contract.ModelCatalogImportRequest) (*contract.ModelCatalogStatusResponse, error) {
	if req == nil || strings.TrimSpace(req.Body.Raw) == "" {
		return nil, humaBadRequest("raw JSON catalog payload is required")
	}
	mode := strings.TrimSpace(req.Body.Mode)
	if mode == "" {
		mode = "merge"
	}
	if _, err := models.Import([]byte(req.Body.Raw), mode); err != nil {
		return nil, humaBadRequest(err.Error())
	}
	contract.PublishTypedEvent("model.updated", map[string]any{})
	return &contract.ModelCatalogStatusResponse{Body: modelCatalogStatusDTO()}, nil
}

func (d Deps) modelCatalogReset() (*contract.ModelCatalogStatusResponse, error) {
	if _, err := models.ResetCache(); err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("model.updated", map[string]any{})
	return &contract.ModelCatalogStatusResponse{Body: modelCatalogStatusDTO()}, nil
}

func (d Deps) modelBenchmarksList() (*contract.ModelBenchmarksListResponse, error) {
	items, updatedAt := models.ListBenchmarks()
	entries := make([]contract.ModelBenchmarkLeaderboardEntry, 0, len(items))
	for i, item := range items {
		entry := contract.ModelBenchmarkLeaderboardEntry{
			Rank: i + 1,
			Key:  item.Key,
			Name: item.Name,
		}
		if item.Intelligence > 0 {
			v := item.Intelligence
			entry.Intelligence = &v
		}
		if item.Coding > 0 {
			v := item.Coding
			entry.Coding = &v
		}
		if item.Summary != "" {
			s := item.Summary
			entry.Summary = &s
		}
		if item.Source != "" {
			src := item.Source
			entry.Source = &src
		}
		entries = append(entries, entry)
	}
	return &contract.ModelBenchmarksListResponse{
		Body: contract.ModelBenchmarksListBody{
			UpdatedAt: updatedAt,
			Data:      entries,
		},
	}, nil
}
