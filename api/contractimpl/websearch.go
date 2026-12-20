package contractimpl

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/workspace/tools"
	"auth/internal/workspace/tools/web"
)

var webSearchProbes = make(chan struct{}, 2)

func (d Deps) searchConfig() (web.SearchConfig, error) {
	if d.WebSearch == nil {
		return web.SearchConfig{}, nil
	}
	return d.WebSearch.Read()
}

func (d Deps) searchFace(face tools.Face) tools.Face {
	cfg, err := d.searchConfig()
	if err != nil {
		//nolint:sloglint // the process logger is slog's default, configured once in main
		slog.Warn("could not read web search settings")
		return face
	}
	if cfg.Enabled {
		face.WebSearch = web.WebSearchTool(cfg.Settings)
	}
	return face
}

func (d Deps) webFetchValidateIP() bool {
	cfg, err := d.searchConfig()
	if err != nil {
		//nolint:sloglint // the process logger is slog's default, configured once in main
		slog.Warn("could not read web fetch settings")
		return false
	}
	return cfg.Settings.WebFetchValidateIP
}

func webSearchView(cfg web.SearchConfig) *contract.WebSearchSettingsResponse {
	s := cfg.Settings
	available := web.KnownEngines()
	configured := map[string]bool{}
	for _, name := range available {
		if key := s.Key(name); key != nil {
			configured[name] = strings.TrimSpace(*key) != ""
		}
	}
	return &contract.WebSearchSettingsResponse{Body: contract.WebSearchSettings{
		Enabled: cfg.Enabled, Available: available, Engines: s.ResolvedEngines(), KeyConfigured: configured,
		SearXNGURL: s.SearXNGURL, EngineTimeout: int(s.EngineTimeout() / time.Second), TotalTimeout: int(s.TotalTimeout() / time.Second), MaxConcurrent: s.MaxConcurrent(),
		WebFetchValidateIP: s.WebFetchValidateIP,
	}}
}

func (d Deps) webSearchSettings() (any, error) {
	cfg, err := d.searchConfig()
	if err != nil {
		return nil, huma.Error500InternalServerError("could not read web search settings")
	}
	return webSearchView(cfg), nil
}

func (d Deps) webSearchUpdate(req *contract.WebSearchUpdateRequest) (any, error) {
	if d.WebSearch == nil {
		return nil, huma.Error503ServiceUnavailable("web search settings storage is unavailable")
	}
	cfg, err := d.WebSearch.Update(func(cfg *web.SearchConfig) error {
		s := &cfg.Settings
		p := req.Body
		if p.Enabled != nil {
			cfg.Enabled = *p.Enabled
		}
		if p.Engines != nil {
			if len(*p.Engines) == 0 || len(*p.Engines) > len(web.KnownEngines()) {
				return huma.Error400BadRequest("choose one or more web search engines")
			}
			names := make([]string, 0, len(*p.Engines))
			for _, name := range *p.Engines {
				if !slices.Contains(web.KnownEngines(), name) || slices.Contains(names, name) {
					return huma.Error400BadRequest("invalid or duplicate web search engine")
				}
				names = append(names, name)
			}
			s.Engines = names
		}
		for name, value := range p.Keys {
			key := s.Key(name)
			if key == nil || len(value) > 4096 || strings.ContainsAny(value, "\r\n") {
				return huma.Error400BadRequest("invalid engine key")
			}
			*key = strings.TrimSpace(value)
		}
		if p.SearXNGURL != nil {
			raw := strings.TrimSpace(*p.SearXNGURL)
			if raw != "" {
				u, err := url.Parse(raw)
				if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
					return huma.Error400BadRequest("SearXNG must be an HTTP(S) base URL without credentials, query or fragment")
				}
			}
			s.SearXNGURL = raw
		}
		if p.EngineTimeout != nil {
			s.EngineTimeoutSeconds = *p.EngineTimeout
		}
		if p.TotalTimeout != nil {
			s.TotalTimeoutSeconds = *p.TotalTimeout
		}
		if p.MaxConcurrent != nil {
			s.MaxConcurrentEngines = *p.MaxConcurrent
		}
		if p.WebFetchValidateIP != nil {
			s.WebFetchValidateIP = *p.WebFetchValidateIP
		}
		return nil
	})
	if err != nil {
		var e huma.StatusError
		if errors.As(err, &e) {
			return nil, e
		}
		return nil, huma.Error500InternalServerError("could not save web search settings")
	}
	contract.PublishTypedEvent("websearch.updated", map[string]any{})
	return webSearchView(cfg), nil
}

func (d Deps) webSearchTest(ctx context.Context, req *contract.WebSearchTestRequest) (any, error) {
	engines := web.KnownEngines()
	if name := req.Body.Engine; name != "" {
		if !slices.Contains(engines, name) {
			return nil, huma.Error400BadRequest("unknown web search engine")
		}
		engines = []string{name}
	}
	cfg, err := d.searchConfig()
	if err != nil {
		return nil, huma.Error500InternalServerError("could not read web search settings")
	}
	select {
	case webSearchProbes <- struct{}{}:
		defer func() { <-webSearchProbes }()
	default:
		return nil, huma.NewError(429, "too many web search diagnostics in progress")
	}
	reports := web.Probe(ctx, web.Query{Text: "golang context package", MaxResults: 5}, cfg.Settings, engines)
	out := make([]contract.WebSearchTestReport, 0, len(reports))
	for _, report := range reports {
		out = append(out, contract.WebSearchTestReport{Engine: report.Engine, Status: string(report.Status), Results: report.Results, Reason: report.Reason, TookMS: report.TookMS})
	}
	return &contract.WebSearchTestResponse{Body: out}, nil
}

func (d Deps) webSearchProviders(req *contract.WebsearchProvidersRequest) (any, error) {
	cfg, err := d.searchConfig()
	if err != nil {
		return nil, huma.Error500InternalServerError("could not read web search settings")
	}
	directory := req.LocationDirectory
	if directory == "" {
		directory = d.Directory
	}
	out := &contract.WebsearchProvidersResponse{Body: contract.WebsearchProvidersResponseBody{Data: []contract.WebSearchProvider{}, Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(directory)}}}
	if cfg.Enabled {
		for _, name := range cfg.Settings.ResolvedEngines() {
			out.Body.Data = append(out.Body.Data, contract.WebSearchProvider{ID: contract.WebSearchID(name), Name: name})
		}
	}
	return out, nil
}
