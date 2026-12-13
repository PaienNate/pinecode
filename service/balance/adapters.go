package balance

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"auth/model"
	"auth/service/provider"
)

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return string(x)
	}
	return ""
}
func decimal(v any) (string, error) { return amount(text(v), "1") }

func (c *client) query(ctx context.Context, row model.ProviderModel, cfg provider.BalanceConfig) (Reading, error) {
	switch cfg.Adapter {
	case "deepseek":
		return c.deepseek(ctx, provider.EffectiveAPIKey(ctx, row), row.Proxy)
	case "newapi":
		return c.newapi(ctx, row.BalanceToken, cfg, row.Proxy)
	case "glm-coding":
		return c.glm(ctx, row.BalanceToken, row.Proxy)
	case "commandcode":
		return c.commandCode(ctx, row)
	case "agy":
		return c.agy(ctx, row)
	default:
		return Reading{}, failure("invalid_config")
	}
}
func (c *client) deepseek(ctx context.Context, key, proxy string) (Reading, error) {
	if key == "" {
		return Reading{}, failure("invalid_config")
	}
	body, err := c.getWithOptions(ctx, "https://api.deepseek.com/user/balance", map[string]string{"Authorization": "Bearer " + key}, proxy, false)
	if err != nil {
		return Reading{}, err
	}
	entries, ok := body["balance_infos"].([]any)
	if !ok || len(entries) == 0 {
		return Reading{}, failure("invalid_response")
	}
	out := Reading{Entries: make([]Entry, 0, len(entries))}
	if v, ok := body["is_available"].(bool); ok {
		out.Available = &v
	}
	for i, v := range entries {
		m := object(v)
		unit := text(m["currency"])
		if len(unit) != 3 || strings.Trim(unit, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
			return Reading{}, failure("invalid_response")
		}
		remaining, err := decimal(m["total_balance"])
		if err != nil {
			return Reading{}, err
		}
		e := Entry{ID: fmt.Sprintf("balance-%d", i), Kind: "balance", Remaining: remaining, Unit: unit}
		if v, ok := m["granted_balance"]; ok {
			e.Granted, err = decimal(v)
			if err != nil {
				return Reading{}, err
			}
		}
		if v, ok := m["topped_up_balance"]; ok {
			e.ToppedUp, err = decimal(v)
			if err != nil {
				return Reading{}, err
			}
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}
func (c *client) newapi(ctx context.Context, key string, cfg provider.BalanceConfig, proxy string) (Reading, error) {
	if key == "" {
		return Reading{}, failure("invalid_config")
	}
	headers := map[string]string{"Authorization": "Bearer " + key}
	if cfg.UserID != "" {
		headers["New-Api-User"] = cfg.UserID
	}
	body, err := c.getWithOptions(ctx, cfg.Endpoint+"/api/user/self", headers, proxy, true)
	if err != nil {
		return Reading{}, err
	}
	if body["success"] != true {
		return Reading{}, failure("invalid_response")
	}
	data := object(body["data"])
	rate := strconv.FormatFloat(cfg.QuotaPerUnit, 'f', -1, 64)
	remaining, err := amount(text(data["quota"]), rate)
	if err != nil {
		return Reading{}, err
	}
	entry := Entry{ID: "account", Kind: "balance", Remaining: remaining, Unit: cfg.Unit}
	if used, ok := data["used_quota"]; ok {
		entry.Used, err = amount(text(used), rate)
		if err != nil {
			return Reading{}, err
		}
	}
	return Reading{Entries: []Entry{entry}}, nil
}
