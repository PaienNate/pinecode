package contractimpl

import (
	"slices"
	"sort"
	"strings"

	"auth/api/contract"
	"auth/internal/workspace/lsp"
	"auth/utils"
)

func (d Deps) lspPool() *lsp.Pool {
	if d.LSP != nil {
		return d.LSP
	}
	return lsp.Shared()
}

// lspList reports every built-in language server along with whether its binary
// is installed on PATH, whether it is enabled in config, and whether an
// instance is currently running.
func (d Deps) lspList(req *contract.LspListRequest) (any, error) {
	dir := ""
	if req != nil && strings.TrimSpace(req.LocationDirectory) != "" {
		resolved, err := d.resolve(req.LocationDirectory)
		if err != nil {
			return nil, err
		}
		dir = resolved
	}

	pool := d.lspPool()
	cfg := utils.Current()
	// Keep the pool synchronized with the loaded config (useful in tests and
	// before any toggle has happened).
	pool.SetDisabled(cfg.Agent.LSP.Disabled)

	statuses := pool.Status(dir)
	items := make([]contract.LspServerInfo, 0, len(statuses))
	for _, s := range statuses {
		status := "ready"
		switch {
		case !s.Enabled:
			status = "disabled"
		case s.Running:
			status = "running"
		case !s.Available:
			status = "missing"
		}
		items = append(items, contract.LspServerInfo{
			ID:           s.ID,
			Command:      s.Command,
			ResolvedPath: s.ResolvedPath,
			Extensions:   s.Extensions,
			Enabled:      s.Enabled,
			Available:    s.Available,
			Running:      s.Running,
			ActiveCount:  s.ActiveCount,
			Status:       status,
		})
	}

	out := &contract.LspListResponse{}
	out.Body = contract.LspListResponseBody{Data: items}
	return out, nil
}

func (d Deps) lspEnable(req *contract.LspToggleRequest) (any, error) {
	return d.setLspEnabled(req, true)
}

func (d Deps) lspDisable(req *contract.LspToggleRequest) (any, error) {
	return d.setLspEnabled(req, false)
}

func (d Deps) setLspEnabled(req *contract.LspToggleRequest, enabled bool) (any, error) {
	if req == nil || strings.TrimSpace(req.ID) == "" {
		return nil, humaBadRequest("language server id is required")
	}
	id := strings.ToLower(strings.TrimSpace(req.ID))
	pool := d.lspPool()
	if !pool.HasSpec(id) {
		return nil, humaNotFound("no such language server: " + req.ID)
	}

	cfg := utils.Current()
	next := make([]string, 0, len(cfg.Agent.LSP.Disabled)+1)
	for _, item := range cfg.Agent.LSP.Disabled {
		norm := strings.ToLower(strings.TrimSpace(item))
		if norm == "" || norm == id {
			continue
		}
		if !slices.Contains(next, norm) {
			next = append(next, norm)
		}
	}
	if !enabled {
		next = append(next, id)
	}
	sort.Strings(next)
	cfg.Agent.LSP.Disabled = next

	if err := utils.WriteConfig(cfg); err != nil {
		return nil, err
	}
	pool.SetDisabled(next)

	contract.PublishTypedEvent("config.updated", map[string]any{})
	return &contract.LspToggleResponse{}, nil
}
