package balance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"

	"auth/internal/host/platform"
	"auth/model"
	"auth/service/provider"
)

// runAGYUsage is overridable in tests so unit tests never require a live CLI.
var runAGYUsage = execAGYUsage

type agyUsagePayload struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []agyUsageGroup `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

type agyUsageGroup struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Buckets     []agyUsageBucket `json:"buckets"`
}

type agyUsageBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time"`
}

func execAGYUsage(ctx context.Context, cmdName string, env []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, cmdName, "usage", "--json")
	platform.HideWindow(cmd)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errText := strings.ToLower(stderr.String() + " " + stdout.String())
		if strings.Contains(errText, "login") || strings.Contains(errText, "auth") || strings.Contains(errText, "unauthenticated") || strings.Contains(errText, "401") {
			return nil, failure("unauthorized")
		}
		return nil, failure("unavailable")
	}
	return stdout.Bytes(), nil
}

func agyCommandEnv(row model.ProviderModel) (string, []string) {
	cmdName := "agy"
	envMap := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	if acp := provider.ACP(row); acp != nil {
		if c := strings.TrimSpace(acp.Command); c != "" {
			cmdName = c
		}
		for k, v := range acp.Env {
			if strings.TrimSpace(k) != "" {
				envMap[k] = v
			}
		}
	}
	if proxy := strings.TrimSpace(row.Proxy); proxy != "" {
		envMap["HTTP_PROXY"] = proxy
		envMap["HTTPS_PROXY"] = proxy
		envMap["ALL_PROXY"] = proxy
		envMap["http_proxy"] = proxy
		envMap["https_proxy"] = proxy
		envMap["all_proxy"] = proxy
	}
	env := make([]string, 0, len(envMap))
	for k, v := range envMap {
		env = append(env, k+"="+v)
	}
	return cmdName, env
}

func (c *client) agy(ctx context.Context, row model.ProviderModel) (Reading, error) {
	cmdName, env := agyCommandEnv(row)
	raw, err := runAGYUsage(ctx, cmdName, env)
	if err != nil {
		return Reading{}, err
	}
	return parseAGYUsage(raw)
}

func parseAGYUsage(raw []byte) (Reading, error) {
	trimmed := bytes.TrimSpace(raw)
	if idx := bytes.IndexByte(trimmed, '{'); idx > 0 {
		trimmed = trimmed[idx:]
	}
	if len(trimmed) == 0 {
		return Reading{}, failure("invalid_response")
	}
	var payload agyUsagePayload
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return Reading{}, failure("invalid_response")
	}
	if payload.Status != "" && !strings.EqualFold(payload.Status, "SUCCESS") {
		return Reading{}, failure("unavailable")
	}
	if len(payload.Command.Data.Groups) == 0 {
		return Reading{}, failure("no_windows")
	}

	out := Reading{
		Entries: make([]Entry, 0, len(payload.Command.Data.Groups)*2),
		Plan:    "Antigravity (agy)",
	}
	for gi, group := range payload.Command.Data.Groups {
		label := strings.TrimSpace(group.Name)
		// Present 5-hour window ahead of weekly window within each group.
		ordered := make([]agyUsageBucket, 0, len(group.Buckets))
		for _, b := range group.Buckets {
			if normalizeAGYWindow(b.Window) == "five_hour" {
				ordered = append(ordered, b)
			}
		}
		for _, b := range group.Buckets {
			if normalizeAGYWindow(b.Window) != "five_hour" {
				ordered = append(ordered, b)
			}
		}
		for bi, bucket := range ordered {
			frac := bucket.RemainingFraction
			if math.IsNaN(frac) || math.IsInf(frac, 0) {
				out.Warnings = append(out.Warnings, "invalid_window")
				continue
			}
			if frac < 0 {
				frac = 0
			} else if frac > 1 {
				frac = 1
			}
			remaining := math.Round(frac*1000) / 10
			used := math.Round((100-remaining)*10) / 10
			if used < 0 {
				used = 0
			}
			id := strings.TrimSpace(bucket.ID)
			if id == "" {
				id = fmt.Sprintf("agy-%d-%d", gi, bi)
			}
			out.Entries = append(out.Entries, Entry{
				ID:               id,
				Kind:             "window",
				Label:            label,
				Window:           normalizeAGYWindow(bucket.Window),
				SourceUnit:       bucket.Window,
				UsedPercent:      used,
				RemainingPercent: remaining,
				ResetsAt:         resetTime(bucket.ResetTime),
			})
		}
	}
	if len(out.Entries) == 0 {
		return Reading{}, failure("no_windows")
	}
	return out, nil
}

func normalizeAGYWindow(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "5h", "five_hour", "5_hour":
		return "five_hour"
	case "weekly", "7d", "week":
		return "weekly"
	default:
		return "unknown"
	}
}
