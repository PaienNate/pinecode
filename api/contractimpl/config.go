package contractimpl

import (
	"path/filepath"
	"strings"

	"auth/api/contract"
	"auth/internal/agentconfig"
	"auth/utils"
)

// configFilePath is the one configuration file this server reads.
//
// The server and the agent share it: the web settings live at the top level and
// the agent's under `agent:`. Nothing else is read, so what this returns is what
// `config.get` reports.
const configFilePath = "./data/config.yaml"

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

	info := contract.ConfigInfoEncoded{
		Skills:       agent.Skills,
		Instructions: agent.Instructions,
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
