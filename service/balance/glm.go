package balance

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

func resetTime(v any) *time.Time {
	raw := text(v)
	if raw == "" {
		return nil
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if n <= 0 {
			return nil
		}
		if n < 100000000000 {
			n *= 1000
		}
		at := time.UnixMilli(n).UTC()
		if at.Year() < 1970 || at.Year() > 9999 {
			return nil
		}
		return &at
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return nil
	}
	at = at.UTC()
	return &at
}
func (c *client) glm(ctx context.Context, token, proxy string) (Reading, error) {
	if token == "" {
		return Reading{}, failure("invalid_config")
	}
	body, err := c.getWithOptions(ctx, "https://open.bigmodel.cn/api/monitor/usage/quota/limit", map[string]string{"Authorization": token}, proxy, false)
	if err != nil {
		return Reading{}, err
	}
	if body["success"] == false {
		return Reading{}, failure("invalid_response")
	}
	data := object(body["data"])
	limits, ok := data["limits"].([]any)
	if !ok {
		return Reading{}, failure("invalid_response")
	}
	out := Reading{Entries: []Entry{}, Plan: text(data["level"])}
	for i, v := range limits {
		item := object(v)
		typ := strings.ToUpper(text(item["type"]))
		if typ != "TOKENS_LIMIT" && typ != "CREDIT_LIMIT" {
			continue
		}
		used, err := strconv.ParseFloat(text(item["percentage"]), 64)
		if err != nil || math.IsNaN(used) || math.IsInf(used, 0) || used < 0 {
			out.Warnings = append(out.Warnings, "invalid_window")
			continue
		}
		unit := text(item["unit"])
		window := "unknown"
		switch unit {
		case "3":
			window = "five_hour"
		case "6":
			window = "weekly"
		}
		out.Entries = append(out.Entries, Entry{ID: fmt.Sprintf("%s-%s-%d", typ, unit, i), Kind: "window", Label: typ, Window: window, SourceUnit: unit, UsedPercent: used, RemainingPercent: math.Max(0, 100-used), ResetsAt: resetTime(item["nextResetTime"])})
	}
	if len(out.Entries) == 0 {
		return Reading{}, failure("no_windows")
	}
	return out, nil
}
