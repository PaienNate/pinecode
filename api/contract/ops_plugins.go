package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterPlugin mounts the Agent Capability Plugin management operations.
func RegisterPlugin(api huma.API, h Handler) {
	huma.Register(api, PluginListOp, wrap[PluginListRequest, PluginListResponse]("plugin.list", h))
	huma.Register(api, PluginInspectOp, wrap[PluginInspectRequest, PluginInspectResponse]("plugin.inspect", h))
	huma.Register(api, PluginInstallOp, wrap[PluginInstallRequest, PluginInstallResponse]("plugin.install", h))
	huma.Register(api, PluginEnableOp, wrap[PluginToggleRequest, PluginToggleResponse]("plugin.enable", h))
	huma.Register(api, PluginDisableOp, wrap[PluginToggleRequest, PluginToggleResponse]("plugin.disable", h))
	huma.Register(api, PluginRemoveOp, wrap[PluginRemoveRequest, PluginRemoveResponse]("plugin.remove", h))
}

// AgentPluginInfo describes one discovered or installed Agent Capability Plugin.
type AgentPluginInfo struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	DisplayName            string   `json:"displayName"`
	Version                string   `json:"version,omitempty"`
	Description            string   `json:"description,omitempty"`
	Author                 string   `json:"author,omitempty"`
	Homepage               string   `json:"homepage,omitempty"`
	Repository             string   `json:"repository,omitempty"`
	License                string   `json:"license,omitempty"`
	Category               string   `json:"category,omitempty"`
	Keywords               []string `json:"keywords,omitempty"`
	Format                 string   `json:"format" enum:"claude,codex,agent"`
	Scope                  string   `json:"scope" enum:"global,project"`
	Origin                 string   `json:"origin" enum:"managed,external"`
	RootDir                string   `json:"rootDir"`
	ManifestPath           string   `json:"manifestPath"`
	Enabled                bool     `json:"enabled"`
	Removable              bool     `json:"removable"`
	RequiresExplicitEnable bool     `json:"requiresExplicitEnable,omitempty"`
	Skills                 []string `json:"skills"`
	Commands               []string `json:"commands"`
	MCPServers             []string `json:"mcpServers"`
	HookCount              int      `json:"hookCount"`
	Problems               []string `json:"problems,omitempty"`
}

// AgentPluginMarketplaceItem describes one plugin entry in a marketplace.json catalog.
type AgentPluginMarketplaceItem struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	Source      string `json:"source"`
	Category    string `json:"category,omitempty"`
	Format      string `json:"format,omitempty"`
}

// AgentPluginInspectData describes a candidate install source before installing.
type AgentPluginInspectData struct {
	Source                 string                       `json:"source"`
	Kind                   string                       `json:"kind" enum:"plugin,marketplace"`
	Plugin                 *AgentPluginInfo             `json:"plugin,omitempty"`
	MarketplaceName        string                       `json:"marketplaceName,omitempty"`
	MarketplaceDescription string                       `json:"marketplaceDescription,omitempty"`
	Plugins                []AgentPluginMarketplaceItem `json:"plugins"`
}

// PluginListRequest is the request for GET /api/plugin.
type PluginListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// PluginListResponseBody is the response body for plugin.list.
type PluginListResponseBody struct {
	Data       []AgentPluginInfo `json:"data"`
	ManagedDir string            `json:"managedDir"`
}

// PluginListResponse is the 200 response for plugin.list.
type PluginListResponse struct {
	Body PluginListResponseBody
}

var PluginListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/plugin",
	OperationID: "plugin.list",
	Summary:     "List Agent Capability Plugins",
	Tags:        []string{"plugin"},
}

// PluginInspectRequestBody is the request body for POST /api/plugin/inspect.
type PluginInspectRequestBody struct {
	Source string `json:"source" required:"true"`
}

// PluginInspectRequest is the request for POST /api/plugin/inspect.
type PluginInspectRequest struct {
	Body PluginInspectRequestBody
}

// PluginInspectResponseBody is the response body for plugin.inspect.
type PluginInspectResponseBody struct {
	Data AgentPluginInspectData `json:"data"`
}

// PluginInspectResponse is the 200 response for plugin.inspect.
type PluginInspectResponse struct {
	Body PluginInspectResponseBody
}

var PluginInspectOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/plugin/inspect",
	OperationID: "plugin.inspect",
	Summary:     "Inspect a plugin or marketplace source before installing",
	Tags:        []string{"plugin"},
}

// PluginInstallRequestBody is the request body for POST /api/plugin/install.
type PluginInstallRequestBody struct {
	Source     string `json:"source" required:"true"`
	PluginName string `json:"pluginName,omitempty"`
	Overwrite  bool   `json:"overwrite,omitempty"`
}

// PluginInstallRequest is the request for POST /api/plugin/install.
type PluginInstallRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Body              PluginInstallRequestBody
}

// PluginInstallResponseBody is the response body for plugin.install.
type PluginInstallResponseBody struct {
	Data AgentPluginInfo `json:"data"`
}

// PluginInstallResponse is the 200 response for plugin.install.
type PluginInstallResponse struct {
	Body PluginInstallResponseBody
}

var PluginInstallOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/plugin/install",
	OperationID: "plugin.install",
	Summary:     "Install an Agent Capability Plugin from a local path, archive, or Git URL",
	Tags:        []string{"plugin"},
}

// PluginToggleRequest is the request for enable/disable operations.
type PluginToggleRequest struct {
	PluginID          string `path:"pluginID" required:"true"`
	LocationDirectory string `query:"location[directory]"`
}

// PluginToggleResponseBody is the response body for plugin.enable / plugin.disable.
type PluginToggleResponseBody struct {
	Data AgentPluginInfo `json:"data"`
}

// PluginToggleResponse is the 200 response for plugin.enable / plugin.disable.
type PluginToggleResponse struct {
	Body PluginToggleResponseBody
}

var PluginEnableOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/plugin/{pluginID}/enable",
	OperationID: "plugin.enable",
	Summary:     "Enable an Agent Capability Plugin",
	Tags:        []string{"plugin"},
}

var PluginDisableOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/plugin/{pluginID}/disable",
	OperationID: "plugin.disable",
	Summary:     "Disable an Agent Capability Plugin",
	Tags:        []string{"plugin"},
}

// PluginRemoveRequest is the request for DELETE /api/plugin/{pluginID}.
type PluginRemoveRequest struct {
	PluginID          string `path:"pluginID" required:"true"`
	LocationDirectory string `query:"location[directory]"`
}

// PluginRemoveResponse is the empty 200 response for plugin.remove.
type PluginRemoveResponse struct{}

var PluginRemoveOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/plugin/{pluginID}",
	OperationID: "plugin.remove",
	Summary:     "Uninstall a managed Agent Capability Plugin",
	Tags:        []string{"plugin"},
}
