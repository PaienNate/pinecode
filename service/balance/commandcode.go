package balance

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"auth/internal/llm/models"
	"auth/model"
	"auth/service/provider"
)

const (
	commandCodeAPIBase    = "https://api.commandcode.ai"
	commandCodeCLIVersion = "1.88.5"
)

type commandCodePlan struct {
	ID       string
	Name     string
	Credits  float64
	FiveHour float64
	Weekly   float64
}

func commandCodeKnownPlans() map[string]commandCodePlan {
	return map[string]commandCodePlan{
		"individual-go":       {Name: "Go", Credits: 10, FiveHour: 3, Weekly: 6},
		"individual-go-v1":    {Name: "Go", Credits: 10, FiveHour: 3, Weekly: 6},
		"individual-goat":     {Name: "GOAT", Credits: 70, FiveHour: 14, Weekly: 35},
		"individual-pro":      {Name: "Pro", Credits: 30, FiveHour: 16, Weekly: 40},
		"individual-pro-v1":   {Name: "Pro", Credits: 80, FiveHour: 16, Weekly: 40},
		"individual-provider": {Name: "Provider", Credits: 15, FiveHour: 0, Weekly: 0},
		"individual-max":      {Name: "Max", Credits: 150, FiveHour: 45, Weekly: 90},
		"individual-ultra":    {Name: "Ultra", Credits: 300, FiveHour: 90, Weekly: 180},
		"teams-pro":           {Name: "Teams Pro", Credits: 40, FiveHour: 12, Weekly: 24},
	}
}

func lookupCommandCodePlan(planID string) (commandCodePlan, bool) {
	id := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(planID)), "_", "-")
	if id == "" {
		return commandCodePlan{}, false
	}
	plans := commandCodeKnownPlans()
	if p, ok := plans[id]; ok {
		p.ID = id
		return p, true
	}
	if idx := strings.LastIndex(id, "-v"); idx > 0 {
		suffix := id[idx+2:]
		if suffix != "" && strings.Trim(suffix, "0123456789") == "" {
			if p, ok := plans[id[:idx]]; ok {
				p.ID = id
				return p, true
			}
		}
	}
	keys := make([]string, 0, len(plans))
	for k := range plans {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		if strings.HasPrefix(id, k) {
			p := plans[k]
			p.ID = id
			return p, true
		}
	}
	return commandCodePlan{}, false
}

func resolveCommandCodeKey(ctx context.Context, row model.ProviderModel) string {
	if tok := strings.TrimSpace(row.BalanceToken); tok != "" {
		return tok
	}
	if key := strings.TrimSpace(provider.EffectiveAPIKey(ctx, row)); key != "" {
		return key
	}
	for _, envName := range []string{"COMMAND_CODE_API_KEY", "COMMANDCODE_API_KEY", "COMMAND_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			return v
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, name := range []string{"auth.json", "credentials.json"} {
			p := filepath.Join(home, ".commandcode", name)
			raw, err := os.ReadFile(p) // #nosec G304 -- reading fixed Command Code CLI credential file under user home
			if err != nil {
				continue
			}
			var parsed map[string]any
			if json.Unmarshal(raw, &parsed) != nil {
				continue
			}
			for _, field := range []string{"apiKey", "api_key", "key", "token"} {
				if s, ok := parsed[field].(string); ok && len(strings.TrimSpace(s)) > 8 {
					return strings.TrimSpace(s)
				}
			}
		}
	}
	return ""
}

func floatVal(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

func formatCredits(v float64) string {
	rounded := math.Round(v*10000) / 10000
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

func formatShortCredits(v float64) string {
	rounded := math.Round(v*100) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

func clampPercent(used, capVal float64) (usedPct, remPct float64) {
	if capVal <= 0 {
		return 0, 100
	}
	p := math.Round((used/capVal)*1000) / 10
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	rem := math.Round((100-p)*10) / 10
	if rem < 0 {
		rem = 0
	}
	return p, rem
}

func (c *client) commandCode(ctx context.Context, row model.ProviderModel) (Reading, error) {
	key := resolveCommandCodeKey(ctx, row)
	if key == "" {
		return Reading{}, failure("invalid_config")
	}

	headers := map[string]string{
		"Authorization":          "Bearer " + key,
		"x-command-code-version": commandCodeCLIVersion,
		"x-cli-environment":      "production",
	}

	// 1. Resolve account / org identity via /alpha/whoami.
	whoami, err := c.getWithOptions(ctx, commandCodeAPIBase+"/alpha/whoami", headers, row.Proxy, false)
	if err != nil {
		return Reading{}, err
	}
	orgID := text(object(whoami["org"])["id"])
	orgQuery := ""
	if orgID != "" {
		orgQuery = "?orgId=" + url.QueryEscape(orgID)
	}

	// 2. Fetch subscription and credits/windowLimits in parallel.
	var (
		subBody     map[string]any
		subErr      error
		creditsBody map[string]any
		creditsErr  error
		wg          sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		subBody, subErr = c.getWithOptions(ctx, commandCodeAPIBase+"/alpha/billing/subscriptions"+orgQuery, headers, row.Proxy, false)
	}()
	go func() {
		defer wg.Done()
		creditsBody, creditsErr = c.getWithOptions(ctx, commandCodeAPIBase+"/alpha/billing/credits"+orgQuery, headers, row.Proxy, false)
	}()
	wg.Wait()

	if creditsErr != nil && subErr != nil {
		return Reading{}, creditsErr
	}

	subData := object(subBody["data"])
	periodStart := text(subData["currentPeriodStart"])
	periodEnd := text(subData["currentPeriodEnd"])
	detectedPlanID := text(subData["planId"])

	// 3. Best-effort usage summary for current billing cycle.
	summaryURL := commandCodeAPIBase + "/alpha/usage/summary" + orgQuery
	if periodStart != "" {
		sep := "?"
		if orgQuery != "" {
			sep = "&"
		}
		summaryURL += sep + "since=" + url.QueryEscape(periodStart)
	}
	summaryBody, summaryErr := c.getWithOptions(ctx, summaryURL, headers, row.Proxy, false)

	plan, planKnown := lookupCommandCodePlan(detectedPlanID)
	planLabel := detectedPlanID
	if planKnown {
		planLabel = plan.Name
	}
	if slug := models.CommandCodePlanSlug(detectedPlanID); slug != "" && row.ID != "" {
		models.SetProviderPlan(row.ID, "commandcode", slug, planLabel)
	}

	out := Reading{
		Entries: []Entry{},
		Plan:    planLabel,
	}
	if subErr != nil || creditsErr != nil || summaryErr != nil {
		// Only record warning if credits succeeded but auxiliary call failed.
		if creditsErr != nil {
			out.Warnings = append(out.Warnings, "partial_credits")
		}
	}

	creditBlock := object(creditsBody["credits"])
	limits := object(creditsBody["windowLimits"])

	remaining, hasRemaining := floatVal(creditBlock["monthlyCredits"])
	purchased, hasPurchased := floatVal(creditBlock["purchasedCredits"])
	free, hasFree := floatVal(creditBlock["freeCredits"])
	usedFromSummary, hasUsedSummary := floatVal(summaryBody["totalMonthlyCredits"])

	belowThreshold, _ := creditBlock["belowThreshold"].(bool)
	fiveHourRaw := object(limits["fiveHour"])
	weeklyRaw := object(limits["weekly"])
	fiveHourExceeded, _ := fiveHourRaw["exceeded"].(bool)
	weeklyExceeded, _ := weeklyRaw["exceeded"].(bool)
	// Note: windowLimits.limited simply indicates that the plan has rolling
	// 5h/weekly windows enabled (true for Go/GOAT/Pro/Max/Ultra), not that the
	// account is currently throttled. Actual exhaustion is reported via
	// belowThreshold or fiveHour/weekly .exceeded.
	available := !belowThreshold && !fiveHourExceeded && !weeklyExceeded
	out.Available = &available

	var total float64
	hasTotal := false
	switch {
	case planKnown && hasRemaining:
		total = math.Max(plan.Credits, remaining+usedFromSummary)
		hasTotal = true
	case hasRemaining && hasUsedSummary:
		total = remaining + usedFromSummary
		hasTotal = true
	case hasRemaining:
		total = remaining
		hasTotal = true
	}

	var used float64
	hasUsed := false
	if hasTotal && hasRemaining {
		used = math.Max(0, total-remaining)
		hasUsed = true
	} else if hasUsedSummary {
		used = math.Max(0, usedFromSummary)
		hasUsed = true
	}

	if hasRemaining || hasPurchased || hasFree {
		entry := Entry{
			ID:        "credits",
			Kind:      "balance",
			Remaining: formatCredits(remaining),
			Unit:      "credits",
		}
		if hasUsed {
			entry.Used = formatCredits(used)
		}
		if hasFree && free > 0 {
			entry.Granted = formatCredits(free)
		}
		if hasPurchased && purchased > 0 {
			entry.ToppedUp = formatCredits(purchased)
		}
		out.Entries = append(out.Entries, entry)
	}

	// Monthly allowance bar.
	if hasTotal && total > 0 && hasUsed {
		usedPct, remPct := clampPercent(used, total)
		out.Entries = append(out.Entries, Entry{
			ID:               "monthly",
			Kind:             "window",
			Label:            fmt.Sprintf("%s / %s credits", formatShortCredits(used), formatShortCredits(total)),
			Window:           "monthly",
			UsedPercent:      usedPct,
			RemainingPercent: remPct,
			ResetsAt:         resetTime(periodEnd),
		})
	}

	// 5-hour & weekly rolling quota windows.
	appendWindow := func(id, winName string, raw map[string]any, fallbackCap float64) {
		if len(raw) == 0 {
			return
		}
		wUsed, hasWUsed := floatVal(raw["used"])
		wCap, hasWCap := floatVal(raw["cap"])
		if !hasWCap || wCap <= 0 {
			wCap = fallbackCap
		}
		if !hasWUsed && wCap <= 0 {
			return
		}
		usedPct, remPct := clampPercent(wUsed, wCap)
		label := fmt.Sprintf("%s / %s credits", formatShortCredits(wUsed), formatShortCredits(wCap))
		if wCap <= 0 {
			label = fmt.Sprintf("%s credits", formatShortCredits(wUsed))
		}
		out.Entries = append(out.Entries, Entry{
			ID:               id,
			Kind:             "window",
			Label:            label,
			Window:           winName,
			UsedPercent:      usedPct,
			RemainingPercent: remPct,
			ResetsAt:         resetTime(raw["resetAt"]),
		})
	}
	appendWindow("five-hour", "five_hour", fiveHourRaw, plan.FiveHour)
	appendWindow("weekly", "weekly", weeklyRaw, plan.Weekly)

	if len(out.Entries) == 0 {
		return Reading{}, failure("invalid_response")
	}
	return out, nil
}
