package contractimpl

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/host/agentconfig"
	"auth/internal/workspace/plugins"
)

var (
	activePluginsMu      sync.RWMutex
	activePluginsManager *plugins.Manager
)

func setActivePluginsManager(mgr *plugins.Manager) {
	activePluginsMu.Lock()
	activePluginsManager = mgr
	activePluginsMu.Unlock()
}

func getActivePluginsManager() *plugins.Manager {
	activePluginsMu.RLock()
	mgr := activePluginsManager
	activePluginsMu.RUnlock()
	if mgr != nil {
		return mgr
	}
	return plugins.NewManager(agentconfig.Home())
}

func (d Deps) pluginsManager() *plugins.Manager {
	if d.Plugins != nil {
		return d.Plugins
	}
	return getActivePluginsManager()
}

func toContractPlugin(p plugins.Plugin) contract.AgentPluginInfo {
	skillsList := p.SkillNames
	if skillsList == nil {
		skillsList = []string{}
	}
	commandsList := p.CommandNames
	if commandsList == nil {
		commandsList = []string{}
	}
	mcpNames := make([]string, 0, len(p.MCPServers))
	for _, srv := range p.MCPServers {
		mcpNames = append(mcpNames, srv.Name)
	}
	return contract.AgentPluginInfo{
		ID:                     p.ID,
		Name:                   p.Name,
		DisplayName:            p.DisplayName,
		Version:                p.Version,
		Description:            p.Description,
		Author:                 p.Author,
		Homepage:               p.Homepage,
		Repository:             p.Repository,
		License:                p.License,
		Category:               p.Category,
		Keywords:               p.Keywords,
		Format:                 string(p.Format),
		Scope:                  string(p.Scope),
		Origin:                 string(p.Origin),
		RootDir:                p.RootDir,
		ManifestPath:           p.ManifestPath,
		Enabled:                p.Enabled,
		Removable:              p.Removable,
		RequiresExplicitEnable: p.RequiresExplicitEnable,
		Skills:                 skillsList,
		Commands:               commandsList,
		MCPServers:             mcpNames,
		HookCount:              len(p.Hooks),
		Problems:               p.Problems,
	}
}

func (d Deps) notifyPluginChanged(dir string, affectedMCP []string) {
	contract.PublishTypedEvent("skill.updated", map[string]any{})
	contract.PublishTypedEvent("command.updated", map[string]any{})
	if len(affectedMCP) > 0 {
		pool := d.mcpPool()
		for _, name := range affectedMCP {
			pool.Invalidate(dir, name)
			if d.Directory != "" && d.Directory != dir {
				pool.Invalidate(d.Directory, name)
			}
			contract.PublishLocatedEvent("mcp.status.changed", dir, map[string]any{"server": name})
			contract.PublishLocatedEvent("mcp.resources.changed", dir, map[string]any{"server": name})
		}
	}
}

func (d Deps) pluginList(req *contract.PluginListRequest) (*contract.PluginListResponse, error) {
	dir, err := d.resolve(req.LocationDirectory)
	if err != nil {
		return nil, err
	}
	mgr := d.pluginsManager()
	items := mgr.List(dir)
	data := make([]contract.AgentPluginInfo, 0, len(items))
	for _, item := range items {
		data = append(data, toContractPlugin(item))
	}
	out := &contract.PluginListResponse{}
	out.Body = contract.PluginListResponseBody{
		Data:       data,
		ManagedDir: mgr.ManagedDir(),
	}
	return out, nil
}

func (d Deps) pluginInspect(ctx context.Context, req *contract.PluginInspectRequest) (*contract.PluginInspectResponse, error) {
	res, err := d.pluginsManager().Inspect(ctx, req.Body.Source)
	if err != nil {
		return nil, mapPluginError(err)
	}
	data := contract.AgentPluginInspectData{
		Source:                 res.Source,
		Kind:                   res.Kind,
		MarketplaceName:        res.MarketplaceName,
		MarketplaceDescription: res.MarketplaceDescription,
		Plugins:                make([]contract.AgentPluginMarketplaceItem, 0, len(res.Plugins)),
	}
	if res.Plugin != nil {
		info := toContractPlugin(*res.Plugin)
		data.Plugin = &info
	}
	for _, item := range res.Plugins {
		data.Plugins = append(data.Plugins, contract.AgentPluginMarketplaceItem{
			Name:        item.Name,
			DisplayName: item.DisplayName,
			Description: item.Description,
			Version:     item.Version,
			Source:      item.Source,
			Category:    item.Category,
			Format:      string(item.Format),
		})
	}
	out := &contract.PluginInspectResponse{}
	out.Body = contract.PluginInspectResponseBody{Data: data}
	return out, nil
}

func (d Deps) pluginInstall(ctx context.Context, req *contract.PluginInstallRequest) (*contract.PluginInstallResponse, error) {
	dir, err := d.resolve(req.LocationDirectory)
	if err != nil {
		return nil, err
	}
	installed, err := d.pluginsManager().Install(ctx, plugins.InstallRequest{
		Source:     req.Body.Source,
		PluginName: req.Body.PluginName,
		Overwrite:  req.Body.Overwrite,
	})
	if err != nil {
		return nil, mapPluginError(err)
	}
	info := toContractPlugin(*installed)
	d.notifyPluginChanged(dir, info.MCPServers)
	out := &contract.PluginInstallResponse{}
	out.Body = contract.PluginInstallResponseBody{Data: info}
	return out, nil
}

func (d Deps) pluginToggle(req *contract.PluginToggleRequest, enabled bool) (*contract.PluginToggleResponse, error) {
	dir, err := d.resolve(req.LocationDirectory)
	if err != nil {
		return nil, err
	}
	updated, err := d.pluginsManager().SetEnabled(dir, req.PluginID, enabled)
	if err != nil {
		return nil, mapPluginError(err)
	}
	info := toContractPlugin(*updated)
	d.notifyPluginChanged(dir, info.MCPServers)
	out := &contract.PluginToggleResponse{}
	out.Body = contract.PluginToggleResponseBody{Data: info}
	return out, nil
}

func (d Deps) pluginRemove(req *contract.PluginRemoveRequest) (*contract.PluginRemoveResponse, error) {
	dir, err := d.resolve(req.LocationDirectory)
	if err != nil {
		return nil, err
	}
	// Capture MCP names before deletion so we can invalidate their connections.
	var mcpNames []string
	for _, p := range d.pluginsManager().List(dir) {
		if p.ID == req.PluginID {
			for _, srv := range p.MCPServers {
				mcpNames = append(mcpNames, srv.Name)
			}
			break
		}
	}
	if err := d.pluginsManager().Remove(dir, req.PluginID); err != nil {
		return nil, mapPluginError(err)
	}
	d.notifyPluginChanged(dir, mcpNames)
	return &contract.PluginRemoveResponse{}, nil
}

func mapPluginError(err error) error {
	switch {
	case errors.Is(err, plugins.ErrPluginNotFound):
		return humaNotFound(err.Error())
	case errors.Is(err, plugins.ErrPluginAlreadyExists):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, plugins.ErrPluginNotRemovable):
		return huma.Error403Forbidden(err.Error())
	case errors.Is(err, plugins.ErrNotAPlugin),
		errors.Is(err, plugins.ErrInvalidManifest),
		errors.Is(err, plugins.ErrPathTraversal),
		errors.Is(err, plugins.ErrMarketplaceSelectionRequired):
		return humaBadRequest(err.Error())
	default:
		return huma.NewError(http.StatusInternalServerError, err.Error())
	}
}
