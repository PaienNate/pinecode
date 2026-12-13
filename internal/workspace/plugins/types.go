// Package plugins discovers, installs, and manages declarative Agent Capability
// Plugins compatible with Claude Code (.claude-plugin/plugin.json) and OpenAI
// Codex / Agent Plugins (.codex-plugin/plugin.json and root plugin.json).
//
// Plugins are purely declarative bundles of skills, slash commands, MCP servers,
// and lifecycle hooks. No JavaScript runtime or install-time script execution is
// ever performed.
package plugins

import (
	"auth/internal/core/hooks"
	"auth/internal/workspace/mcp"
)

// Format identifies which manifest schema a plugin uses.
type Format string

const (
	// FormatClaude is a Claude Code plugin (.claude-plugin/plugin.json).
	FormatClaude Format = "claude"
	// FormatCodex is an OpenAI Codex plugin (.codex-plugin/plugin.json).
	FormatCodex Format = "codex"
	// FormatAgent is a root-level OpenAI Agent Plugin (plugin.json).
	FormatAgent Format = "agent"
)

// Scope identifies whether a plugin is user-wide or bound to one project.
type Scope string

const (
	// ScopeGlobal applies across all workspaces.
	ScopeGlobal Scope = "global"
	// ScopeProject comes from the active project workspace.
	ScopeProject Scope = "project"
)

// Origin identifies whether PineCode manages the plugin files on disk.
type Origin string

const (
	// OriginManaged means the plugin is installed under <pinecode home>/plugins/.
	OriginManaged Origin = "managed"
	// OriginExternal means the plugin was auto-discovered in an external tool
	// directory (~/.claude/plugins, ~/.codex/plugins, ~/.agents/plugins) or the
	// project workspace, and is never deleted by PineCode.
	OriginExternal Origin = "external"
)

// Plugin is one discovered or installed Agent Capability Plugin.
type Plugin struct {
	ID                     string
	Name                   string
	DisplayName            string
	Version                string
	Description            string
	Author                 string
	Homepage               string
	Repository             string
	License                string
	Keywords               []string
	Category               string
	Format                 Format
	Scope                  Scope
	Origin                 Origin
	RootDir                string
	ManifestPath           string
	Enabled                bool
	Removable              bool
	RequiresExplicitEnable bool

	SkillRoots   []string
	SkillNames   []string
	CommandRoots []string
	CommandNames []string
	MCPServers   []mcp.Declaration
	Hooks        []hooks.Config
	Problems     []string
}

// MarketplacePlugin describes one entry listed inside a marketplace.json catalog.
type MarketplacePlugin struct {
	Name        string
	DisplayName string
	Description string
	Version     string
	Source      string
	Category    string
	Format      Format
}

// InspectResult summarizes a candidate install source before installation.
type InspectResult struct {
	Source                 string
	Kind                   string // "plugin" or "marketplace"
	Plugin                 *Plugin
	MarketplaceName        string
	MarketplaceDescription string
	Plugins                []MarketplacePlugin
}

// InstallRequest describes where to install a managed plugin from.
type InstallRequest struct {
	// Source is a local directory, .zip/.tar.gz/.tgz archive, Git URL, or
	// "github:owner/repo" shorthand.
	Source string
	// PluginName selects one entry when Source is a marketplace catalog.
	PluginName string
	// Overwrite replaces an existing managed plugin with the same name.
	Overwrite bool
}
