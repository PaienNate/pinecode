package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"strings"

	"gorm.io/gorm"

	"github.com/PaienNate/pineagent/redact"

	"auth/api/contract"
	"auth/internal/core/permission"
	"auth/internal/security/egress"
	"auth/model"
	"auth/utils"
)

func newEgressService(d Deps) *egress.Service {
	cfg := utils.Current().Egress
	return egress.NewService(cfg, d.approveEgressDomain)
}

func (d Deps) approveEgressDomain(ctx context.Context, host, port string) (egress.Decision, error) {
	if d.Runs == nil {
		return egress.DecisionDeny, errors.New("no active session available to approve network access")
	}
	// Find an active running session to surface the interactive permission prompt.
	sessionID := d.Runs.firstActiveSessionID()
	if sessionID == "" {
		return egress.DecisionDeny, errors.New("no active session available to approve network access")
	}
	db, err := d.db()
	if err != nil {
		return egress.DecisionDeny, err
	}
	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return egress.DecisionDeny, err
	}
	policy := permissionSet(db, row.ProjectID, row.Permissions)
	target := net.JoinHostPort(host, port)
	verdict := permissions.Ask(ctx, permission.Request{
		SessionID: sessionID,
		Action:    "network",
		Resources: []string{target},
		Save:      []string{host + ":*"},
		Metadata: map[string]any{
			"host": host,
			"port": port,
		},
	}, policy, false)
	if verdict == permission.Reject {
		return egress.DecisionDeny, nil
	}
	return egress.DecisionAllow, nil
}

func (d Deps) configEgressGet() (any, error) {
	return &contract.ConfigEgressGetResponse{
		Body: d.egressStateView(),
	}, nil
}

func (d Deps) configEgressUpdate(req *contract.ConfigEgressUpdateRequest) (any, error) {
	if req == nil {
		return nil, humaBadRequest("invalid egress config request")
	}
	cfg := utils.Current()
	next := cfg.Egress
	if d.Egress != nil {
		next = d.Egress.Config()
	}

	if req.Body.Enabled != nil {
		next.Enabled = *req.Body.Enabled
	}
	if req.Body.DefaultPolicy != nil {
		switch egress.Decision(strings.ToLower(strings.TrimSpace(*req.Body.DefaultPolicy))) {
		case egress.DecisionAllow, egress.DecisionAsk, egress.DecisionDeny:
			next.DefaultPolicy = egress.Decision(strings.ToLower(strings.TrimSpace(*req.Body.DefaultPolicy)))
		default:
			return nil, humaBadRequest("defaultPolicy must be allow, ask, or deny")
		}
	}
	if req.Body.DomainRules != nil {
		rules := make([]egress.DomainRule, 0, len(req.Body.DomainRules))
		for _, r := range req.Body.DomainRules {
			pat := strings.TrimSpace(r.Pattern)
			if pat == "" {
				continue
			}
			eff := egress.Decision(strings.ToLower(strings.TrimSpace(r.Effect)))
			if eff != egress.DecisionAllow && eff != egress.DecisionAsk && eff != egress.DecisionDeny {
				return nil, humaBadRequest("domain rule effect must be allow, ask, or deny")
			}
			rules = append(rules, egress.DomainRule{Pattern: pat, Effect: eff})
		}
		next.DomainRules = rules
	}
	if req.Body.Credentials != nil {
		existingSecrets := make(map[string]string, len(next.Credentials))
		for _, c := range next.Credentials {
			existingSecrets[strings.ToUpper(strings.TrimSpace(c.EnvName))] = c.Secret
		}
		creds := make([]egress.CredentialRule, 0, len(req.Body.Credentials))
		for _, in := range req.Body.Credentials {
			envName := strings.TrimSpace(in.EnvName)
			if envName == "" {
				continue
			}
			secret := strings.TrimSpace(in.Secret)
			if secret == "" {
				secret = existingSecrets[strings.ToUpper(envName)]
			}
			name := strings.TrimSpace(in.Name)
			if name == "" {
				name = envName
			}
			creds = append(creds, egress.CredentialRule{
				Name:           name,
				EnvName:        envName,
				Secret:         secret,
				AllowedHosts:   cleanStringList(in.AllowedHosts),
				AllowedMethods: cleanStringList(in.AllowedMethods),
				AllowedPaths:   cleanStringList(in.AllowedPaths),
			})
		}
		next.Credentials = creds
	}

	cfg.Egress = next
	if err := utils.WriteConfig(cfg); err != nil {
		return nil, humaBadRequest("保存出网代理配置失败：" + err.Error())
	}
	if d.Egress != nil {
		d.Egress.UpdateConfig(next)
	}
	return &contract.ConfigEgressUpdateResponse{
		Body: d.egressStateView(),
	}, nil
}

func (d Deps) egressStateView() contract.ConfigEgressState {
	cfg := utils.Current().Egress
	httpURL := ""
	socksURL := ""
	if d.Egress != nil {
		cfg = d.Egress.Config()
		httpURL = d.Egress.HTTPProxyURL()
		socksURL = d.Egress.SOCKSProxyURL()
	}
	if cfg.DefaultPolicy == "" {
		cfg.DefaultPolicy = egress.DecisionAllow
	}
	rules := make([]contract.ConfigEgressDomainRule, 0, len(cfg.DomainRules))
	for _, r := range cfg.DomainRules {
		rules = append(rules, contract.ConfigEgressDomainRule{
			Pattern: r.Pattern,
			Effect:  string(r.Effect),
		})
	}
	creds := make([]contract.ConfigEgressCredentialView, 0, len(cfg.Credentials))
	for _, c := range cfg.Credentials {
		hosts := c.AllowedHosts
		if hosts == nil {
			hosts = []string{}
		}
		creds = append(creds, contract.ConfigEgressCredentialView{
			Name:           c.Name,
			EnvName:        c.EnvName,
			HasSecret:      strings.TrimSpace(c.Secret) != "",
			SecretPreview:  maskSecretPreview(c.Secret),
			AllowedHosts:   hosts,
			AllowedMethods: c.AllowedMethods,
			AllowedPaths:   c.AllowedPaths,
		})
	}
	return contract.ConfigEgressState{
		Enabled:       cfg.Enabled,
		DefaultPolicy: string(cfg.DefaultPolicy),
		HTTPProxyURL:  httpURL,
		SOCKSProxyURL: socksURL,
		DomainRules:   rules,
		Credentials:   creds,
	}
}

func cleanStringList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func maskSecretPreview(secret string) string {
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) <= 6 {
		return "••••"
	}
	return trimmed[:3] + "••••" + trimmed[len(trimmed)-3:]
}

// syncKnownSecrets refreshes the process-wide secret redactor with active
// provider API keys and IM gateway channel credentials from db.
func syncKnownSecrets(db *gorm.DB) {
	if db == nil {
		return
	}
	var providers []model.ProviderModel
	if err := db.Find(&providers).Error; err == nil {
		entries := make([]redact.SecretEntry, 0, len(providers))
		for _, p := range providers {
			if strings.TrimSpace(p.APIKey) != "" {
				name := p.Name
				if name == "" {
					name = p.ID
				}
				entries = append(entries, redact.SecretEntry{
					Name:  "PROVIDER_" + name,
					Value: p.APIKey,
				})
			}
		}
		redact.Default().SetSource("providers", entries)
	}

	var channels []model.GatewayChannelModel
	if err := db.Find(&channels).Error; err == nil {
		entries := make([]redact.SecretEntry, 0, len(channels))
		for _, ch := range channels {
			var m map[string]any
			if strings.TrimSpace(ch.CredentialsJSON) == "" || json.Unmarshal([]byte(ch.CredentialsJSON), &m) != nil {
				continue
			}
			for k, v := range m {
				sv, ok := v.(string)
				if !ok || strings.TrimSpace(sv) == "" {
					continue
				}
				upper := strings.ToUpper(k)
				if strings.Contains(upper, "SECRET") || strings.Contains(upper, "TOKEN") || strings.Contains(upper, "KEY") {
					entries = append(entries, redact.SecretEntry{
						Name:  "GATEWAY_" + ch.Platform + "_" + k,
						Value: sv,
					})
				}
			}
		}
		redact.Default().SetSource("gateway", entries)
	} else {
		log.Printf("syncKnownSecrets: gateway table skipped: %v", err)
	}
}
