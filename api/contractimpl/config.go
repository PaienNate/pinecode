package contractimpl

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"auth/api/contract"
	"auth/internal/agentconfig"
	"auth/internal/desktop"
	"auth/internal/servetray"
	"auth/utils"
)

// configFilePath is the one configuration file this server reads.
//
// The server and the agent share it: the web settings live at the top level and
// the agent's under `agent:`. Nothing else is read, so what this returns is what
// `config.get` reports.
const configFilePath = "./data/config.yaml"

// loginShellsFile is the host's list of shells that may be a login shell.
const loginShellsFile = "/etc/shells"

// terminalShells are shells a command may run in even though they are not
// registered as login shells.
var terminalShells = []string{"/bin/fish", "/usr/bin/fish", "/bin/nu", "/usr/bin/nu", "/usr/bin/pwsh"}

// configShells lists the shells a reader may pick.
//
// `acceptable` says whether the host would accept it as a login shell; the UI
// shows the rest as terminal-only, because a shell the host does not accept for
// login still runs a command fine.
func (d Deps) configShells(in any) (any, error) {
	out := &contract.ConfigShellsResponse{}
	out.Body = availableShells()

	return out, nil
}

// configBrowsers lists detected Chromium-family browsers available for desktop
// app-window mode on this host.
func (d Deps) configBrowsers() (any, error) {
	detected := desktop.DetectBrowsers()
	out := &contract.ConfigBrowsersResponse{
		Body: make([]contract.ConfigBrowserOption, 0, len(detected)),
	}
	for _, b := range detected {
		out.Body = append(out.Body, contract.ConfigBrowserOption{
			Name: b.Name,
			Path: b.Path,
		})
	}
	return out, nil
}

// availableShells reads the host's shells and keeps the ones that exist.
func availableShells() []contract.ConfigShellOption {
	seen := map[string]bool{}
	options := make([]contract.ConfigShellOption, 0, 8)

	add := func(path string, acceptable bool) {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			return
		}
		info, err := os.Stat(path) //nolint:gosec // path comes from the operator's own config
		if err != nil || info.IsDir() {
			return
		}
		seen[path] = true
		options = append(options, contract.ConfigShellOption{
			Name:       filepath.Base(path),
			Path:       path,
			Acceptable: acceptable,
		})
	}

	if raw, err := os.ReadFile(loginShellsFile); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			add(line, true)
		}
	}
	for _, path := range terminalShells {
		add(path, false)
	}
	// The shell the session would run with is always offered, so a configured
	// path outside /etc/shells is not silently dropped from the picker.
	add(strings.TrimSpace(agentConfig().Shell.Command), false)

	sort.Slice(options, func(i, j int) bool {
		if options[i].Acceptable != options[j].Acceptable {
			return options[i].Acceptable
		}

		return options[i].Path < options[j].Path
	})

	return options
}

// configGet reports the configuration in effect.
//
// The UI renders these values as its settings, so every field here is one a
// reader may change. A key this server does not honour is left out rather than
// reported as a default: a switch that does nothing is worse than no switch.
func (d Deps) configGet() (any, error) {
	cfg := utils.Current()
	agent := cfg.Agent

	out := &contract.ConfigGetResponse{}
	out.Body = make([]contract.ConfigEntry, 0, 1)

	exp := &contract.ConfigInfoEncodedExperimental{
		Todo: boolPtr(true),
	}
	if agent.Experimental.MaxCostUSD > 0 {
		capUSD := agent.Experimental.MaxCostUSD
		exp.MaxCostUSD = &capUSD
	}
	info := contract.ConfigInfoEncoded{
		Skills:       agent.Skills,
		Instructions: agent.Instructions,
		Experimental: exp,
		Desktop: &contract.ConfigInfoEncodedDesktop{
			Enabled: cfg.Desktop.Enabled,
			Browser: variantPtr(cfg.Desktop.Browser),
		},
	}

	if shell := strings.TrimSpace(agent.Shell.Command); shell != "" {
		info.Shell = &shell
	}

	if strings.TrimSpace(agent.Model.ID) != "" || strings.TrimSpace(agent.Model.ProviderID) != "" {
		info.Model = contract.ModelRef{
			ID:         agent.Model.ID,
			ProviderID: contract.ProviderID(agent.Model.ProviderID),
			Variant:    variantPtr(agent.Model.Variant),
		}
	}

	if rules := agent.Ruleset(); len(rules) > 0 {
		ruleset := make(contract.PermissionRuleset, 0, len(rules))
		for _, rule := range rules {
			ruleset = append(ruleset, contract.PermissionRule{
				Action:   rule.Action,
				Resource: rule.Resource,
				Effect:   contract.PermissionEffect(rule.Effect),
			})
		}
		info.Permissions = &ruleset
	}

	if auto := agent.Compaction.Auto; auto != nil {
		info.Compaction = &contract.ConfigInfoEncodedCompaction{Auto: auto}
	}

	// The settings pages read the title model back from here, so an agent entry
	// that names a model is reported as one.
	if len(agent.Agents) > 0 {
		agents := make(map[string]contract.ConfigAgentEncoded, len(agent.Agents))
		for name, entry := range agent.Agents {
			encoded := contract.ConfigAgentEncoded{}
			if entry.Description != "" {
				description := entry.Description
				encoded.Description = &description
			}
			if entry.Model != "" {
				encoded.Model = entry.Model
			}
			agents[name] = encoded
		}
		info.Agents = agents
	}

	// Report built-in language servers in info.LSP so config readers see the
	// effective enabled/disabled set alongside extensions.
	if statuses := d.lspPool().Status(""); len(statuses) > 0 {
		lspMap := make(map[string]contract.ConfigLSPServerEncoded, len(statuses))
		for _, s := range statuses {
			cmd := make([]string, 0, 1+len(s.Args))
			cmd = append(cmd, s.Command)
			cmd = append(cmd, s.Args...)
			entry := contract.ConfigLSPServerEncoded{
				Command:    cmd,
				Extensions: s.Extensions,
			}
			if agent.LSP.IsDisabled(s.ID) {
				off := true
				entry.Disabled = &off
			}
			lspMap[s.ID] = entry
		}
		info.LSP = lspMap
	}

	path, err := filepath.Abs(configFilePath)
	if err == nil {
		absolute := contract.AbsolutePath(path)
		out.Body = append(out.Body, contract.ConfigEntry{Value: contract.ConfigDocumentEncoded{
			Type: "document",
			Path: &absolute,
			Info: info,
		}})
	} else {
		out.Body = append(out.Body, contract.ConfigEntry{Value: contract.ConfigDocumentEncoded{
			Type: "document",
			Info: info,
		}})
	}

	return out, nil
}

// experimentalConfigUpdate applies a patch to ./data/config.yaml.
//
// A patch names one side: the general settings page sends `shell` alone and the
// model page sends `agents` alone. Inside the named side a null clears the value,
// which is what those pages send when a field is emptied.
func (d Deps) experimentalConfigUpdate(in any) (any, error) {
	req, ok := in.(*contract.ExperimentalConfigUpdateRequest)
	if !ok {
		return nil, humaBadRequest("invalid config patch")
	}

	cfg := utils.Current()
	changed := false

	if req.Body.Agents != nil {
		entry := cfg.Agent.Agents["title"]
		if req.Body.Agents.Title != nil && req.Body.Agents.Title.Model != nil {
			entry.Model = strings.TrimSpace(string(*req.Body.Agents.Title.Model))
		} else {
			entry.Model = ""
		}
		if cfg.Agent.Agents == nil {
			cfg.Agent.Agents = map[string]agentconfig.Agent{}
		}
		cfg.Agent.Agents["title"] = entry
		changed = true
	}

	if req.Body.Shell != nil {
		cfg.Agent.Shell.Command = strings.TrimSpace(*req.Body.Shell)
		changed = true
	}

	if req.Body.MaxCostUSD != nil {
		val := *req.Body.MaxCostUSD
		if val < 0 {
			val = 0
		}
		cfg.Agent.Experimental.MaxCostUSD = val
		changed = true
	}

	desktopChanged := false
	if req.Body.Desktop != nil {
		if req.Body.Desktop.Browser != nil {
			browser := strings.TrimSpace(*req.Body.Desktop.Browser)
			if browser != "" {
				if _, err := desktop.ResolveBrowser(browser); err != nil {
					return nil, humaBadRequest("无效的浏览器路径或命令：" + err.Error())
				}
			}
			cfg.Desktop.Browser = browser
			changed = true
		}
		if req.Body.Desktop.Enabled != nil {
			cfg.Desktop.Enabled = *req.Body.Desktop.Enabled
			changed = true
			desktopChanged = true
		}
	}

	if !changed {
		return &contract.ExperimentalConfigUpdateResponse{}, nil
	}

	if err := utils.WriteConfig(cfg); err != nil {
		return nil, err
	}
	if desktopChanged {
		servetray.SyncDesktopMode(cfg.Desktop.Enabled)
	}

	// The write is the whole reload: every reader takes the values from the one
	// struct this process keeps, so the next turn already runs with them.
	contract.PublishTypedEvent("config.updated", map[string]any{})

	return &contract.ExperimentalConfigUpdateResponse{}, nil
}

// variantPtr keeps an unset variant out of the payload.
func variantPtr(value string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

// agentConfig is the agent section in effect, for the handlers that act on it.
func agentConfig() agentconfig.Config {
	return utils.Current().Agent
}

func (d Deps) locationReload() (any, error) {
	if err := utils.ReloadRuntimeConfig(); err != nil {
		return nil, humaBadRequest("configuration could not be reloaded")
	}
	d.mcpPool().Close()
	d.lspPool().SetDisabled(utils.Current().Agent.LSP.Disabled)
	for _, event := range []string{"config.updated", "model.updated", "agent.updated", "command.updated", "skill.updated"} {
		contract.PublishTypedEvent(event, map[string]any{})
	}
	contract.PublishLocatedEvent("mcp.status.changed", d.Directory, map[string]any{})
	contract.PublishLocatedEvent("mcp.resources.changed", d.Directory, map[string]any{})
	return &contract.LocationReloadResponse{}, nil
}
