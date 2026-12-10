package llm

import (
	"os/exec"
	"strings"
)

// LocalACPAgent describes a known ACP-capable CLI agent detected on the local
// machine's PATH so the UI can offer one-click provider configuration.
type LocalACPAgent struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Command       string   `json:"command"`
	ResolvedPath  string   `json:"resolvedPath"`
	Args          []string `json:"args"`
	AuthMethod    string   `json:"authMethod,omitempty"`
	PlanMode      string   `json:"planMode,omitempty"`
	Description   string   `json:"description,omitempty"`
	SupportsSteer bool     `json:"supportsSteer,omitempty"`
}

type acpKnownAgentPreset struct {
	id            string
	name          string
	binaries      []string
	args          []string
	authMethod    string
	planMode      string
	description   string
	supportsSteer bool
}

var acpKnownPresets = []acpKnownAgentPreset{
	{
		id:            "antigravity",
		name:          "Antigravity",
		binaries:      []string{"agy"},
		args:          []string{"acp"},
		authMethod:    "oauth-personal",
		planMode:      "plan",
		description:   "Google Antigravity CLI ACP server",
		supportsSteer: true,
	},
	{
		id:          "claude-agent-acp",
		name:        "Claude Code (ACP)",
		binaries:    []string{"claude-agent-acp", "claude-code-acp"},
		args:        []string{},
		planMode:    "plan",
		description: "Claude Code ACP adapter",
	},
	{
		id:          "codex-acp",
		name:        "Codex (ACP)",
		binaries:    []string{"codex-acp"},
		args:        []string{},
		planMode:    "read-only",
		description: "OpenAI Codex ACP adapter",
	},
	{
		id:          "opencode",
		name:        "OpenCode (ACP)",
		binaries:    []string{"opencode"},
		args:        []string{"acp"},
		planMode:    "plan",
		description: "OpenCode ACP mode",
	},
	{
		id:          "kimi",
		name:        "Kimi CLI (ACP)",
		binaries:    []string{"kimi"},
		args:        []string{"acp"},
		description: "Moonshot Kimi CLI ACP mode",
	},
	{
		id:          "copilot",
		name:        "GitHub Copilot (ACP)",
		binaries:    []string{"copilot"},
		args:        []string{"--acp"},
		description: "GitHub Copilot CLI ACP mode",
	},
	{
		id:          "devin",
		name:        "Devin CLI (ACP)",
		binaries:    []string{"devin"},
		args:        []string{"acp"},
		description: "Cognition Devin CLI ACP mode",
	},
}

// acpLookPath is replaceable in tests.
var acpLookPath = exec.LookPath

// DetectLocalACPAgents scans PATH for well-known ACP-speaking CLI binaries and
// returns ready-to-use provider presets for every installed agent found.
func DetectLocalACPAgents() []LocalACPAgent {
	out := make([]LocalACPAgent, 0, len(acpKnownPresets))
	for _, preset := range acpKnownPresets {
		for _, bin := range preset.binaries {
			resolved, err := acpLookPath(bin)
			if err != nil || strings.TrimSpace(resolved) == "" {
				continue
			}
			args := make([]string, len(preset.args))
			copy(args, preset.args)
			out = append(out, LocalACPAgent{
				ID:            preset.id,
				Name:          preset.name,
				Command:       bin,
				ResolvedPath:  resolved,
				Args:          args,
				AuthMethod:    preset.authMethod,
				PlanMode:      preset.planMode,
				Description:   preset.description,
				SupportsSteer: preset.supportsSteer,
			})
			break
		}
	}
	return out
}
