package provider

import (
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"path/filepath"
	"strings"

	"auth/model"
)

// BalanceConfig is the non-secret account query configuration, independent of
// the inference protocol and headers. Empty storage means queries are disabled.
type BalanceConfig struct {
	Version      int     `json:"version"`
	Adapter      string  `json:"adapter"`
	Endpoint     string  `json:"endpoint,omitempty"`
	UserID       string  `json:"userID,omitempty"`
	Unit         string  `json:"unit,omitempty"`
	QuotaPerUnit float64 `json:"quotaPerUnit,omitempty"`
}

// IsAGYACP reports whether row is an ACP provider configured to run the
// Antigravity CLI (`agy`).
func IsAGYACP(row model.ProviderModel) bool {
	if row.Type != "acp" {
		return false
	}
	acp := ACP(row)
	if acp == nil {
		return false
	}
	base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.TrimSpace(acp.Command))))
	base = strings.TrimSuffix(base, ".exe")
	return base == "agy"
}

func Balance(row model.ProviderModel) (BalanceConfig, error) {
	if row.BalanceConfig == "" {
		if IsAGYACP(row) {
			return BalanceConfig{Version: 1, Adapter: "agy"}, nil
		}
		return BalanceConfig{Version: 1, Adapter: "off"}, nil
	}
	var cfg BalanceConfig
	if err := json.Unmarshal([]byte(row.BalanceConfig), &cfg); err != nil {
		return cfg, errors.New("invalid stored balance configuration")
	}
	return normalizeBalance(cfg)
}

func normalizeBalance(c BalanceConfig) (BalanceConfig, error) {
	if c.Version != 0 && c.Version != 1 {
		return c, errors.New("unsupported balance configuration version")
	}
	c.Version = 1
	switch c.Adapter {
	case "", "off":
		return BalanceConfig{Version: 1, Adapter: "off"}, nil
	case "deepseek", "glm-coding", "commandcode", "agy":
		return BalanceConfig{Version: 1, Adapter: c.Adapter}, nil
	case "newapi":
		u, err := url.Parse(strings.TrimSpace(c.Endpoint))
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return c, errors.New("balance endpoint must be an HTTPS site root without credentials, query or fragment")
		}
		c.Endpoint = strings.TrimRight(u.String(), "/")
		c.UserID = strings.TrimSpace(c.UserID)
		if strings.ContainsAny(c.UserID, "\r\n") {
			return c, errors.New("invalid balance user ID")
		}
		if c.Unit == "" {
			c.Unit = "quota"
		}
		switch c.Unit {
		case "quota":
			c.QuotaPerUnit = 1
		case "CNY", "USD", "credits":
		default:
			return c, errors.New("unsupported balance unit")
		}
		if math.IsNaN(c.QuotaPerUnit) || math.IsInf(c.QuotaPerUnit, 0) || c.QuotaPerUnit <= 0 || c.QuotaPerUnit > 1e12 {
			return c, errors.New("quota per unit must be positive and at most 1e12")
		}
		return c, nil
	default:
		return c, errors.New("unsupported balance adapter")
	}
}

func balanceUpdate(stored model.ProviderModel, typ string, cfg *BalanceConfig, token *string) (string, string, error) {
	if typ != "openai" && typ != "deepseek" && typ != "acp" {
		return "", "", nil
	}
	old, err := Balance(stored)
	if err != nil && cfg == nil {
		return "", "", err
	}
	next := old
	if cfg != nil {
		next, err = normalizeBalance(*cfg)
		if err != nil {
			return "", "", err
		}
	}
	if typ == "acp" && next.Adapter != "off" && next.Adapter != "agy" {
		return "", "", errors.New("ACP providers only support the agy balance adapter")
	}
	if next.Adapter == "off" {
		if typ == "acp" && cfg != nil {
			// Persist explicit "off" for ACP providers so auto-detection for
			// agy does not re-enable it after the user disables it.
			raw, err := json.Marshal(BalanceConfig{Version: 1, Adapter: "off"})
			if err != nil {
				return "", "", err
			}
			return string(raw), "", nil
		}
		return "", "", nil
	}
	secret := stored.BalanceToken
	if next.Adapter != old.Adapter {
		secret = ""
	}
	if next.Adapter == "newapi" && old.Adapter == "newapi" && next.Endpoint != old.Endpoint && (token == nil || strings.TrimSpace(*token) == "") {
		return "", "", errors.New("changing the balance endpoint requires a new access token")
	}
	if token != nil {
		secret = strings.TrimSpace(*token)
	}
	if strings.ContainsAny(secret, "\r\n") {
		return "", "", errors.New("invalid balance access token")
	}
	if next.Adapter == "deepseek" || next.Adapter == "agy" {
		secret = ""
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return "", "", err
	}
	return string(raw), secret, nil
}
