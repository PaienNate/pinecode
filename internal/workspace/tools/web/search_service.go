package web

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// SearchRow is one merged result as the model receives it.
type SearchRow struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
}

// SearchOutput is the tool's answer. Engines is not optional: it is what makes
// an empty result list readable, by saying whether the engines were healthy.
type SearchOutput struct {
	Query   string      `json:"query"`
	Page    int         `json:"page"`
	Engines []Report    `json:"engines"`
	Results []SearchRow `json:"results"`
	Hint    string      `json:"hint,omitempty"`
}

// Probe runs selected engines without reading or writing the search cache.
func Probe(ctx context.Context, q Query, settings Settings, names []string) []Report {
	settings.CacheTTLSeconds = -1
	runs := runEngines(ctx, names, normalizeQuery(q), settings)
	reports := make([]Report, 0, len(runs))
	for _, run := range runs {
		reports = append(reports, run.report)
	}
	return reports
}

func normalizeQuery(q Query) Query {
	q.Text = strings.TrimSpace(q.Text)
	if q.Page < 1 {
		q.Page = 1
	}
	if q.MaxResults <= 0 {
		q.MaxResults = 15
	}
	if q.MaxResults > 25 {
		q.MaxResults = 25
	}
	return q
}

// Search aggregates the configured engines in preference order.
func Search(ctx context.Context, query Query, settings Settings) (SearchOutput, error) {
	query = normalizeQuery(query)
	q, page, maxRes := query.Text, query.Page, query.MaxResults
	if q == "" || len(q) > 4000 {
		return SearchOutput{}, errors.New("search query must contain 1–4000 bytes")
	}
	runs := runEngines(ctx, settings.ResolvedEngines(), query, settings)
	seen := make(map[string]bool)
	rows := make([]SearchRow, 0, maxRes)
	reports := make([]Report, 0, len(runs))
	healthy := 0
	canPaginate := false
	for i := range runs {
		run := &runs[i]
		kept := 0
		for _, r := range run.rows {
			target := strings.TrimSpace(r.URL)
			parsed, err := url.Parse(target)
			if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
				continue
			}
			key := dedupKey(target)
			if seen[key] {
				continue
			}
			seen[key] = true
			if len(rows) >= maxRes {
				continue
			}
			kept++
			rows = append(rows, SearchRow{
				Title:       strings.TrimSpace(r.Title),
				URL:         target,
				Description: clipSnippet(r.Snippet, settings.SnippetLimit()),
				Source:      run.name,
			})
		}
		// The report counts what this engine contributed to the merged answer,
		// not what it parsed: a row another engine already supplied is not a
		// second result, and saying otherwise makes the counts unreadable.
		if run.report.Status == OutcomeOK {
			run.report.Results = kept
			healthy++
		}
		if run.report.Status == OutcomeEmpty {
			healthy++
		}
		if supportsPagination(run.name) && run.report.Status == OutcomeOK && len(run.rows) > 0 {
			canPaginate = true
		}
		reports = append(reports, run.report)
	}

	out := SearchOutput{Query: q, Page: page, Engines: reports, Results: rows}
	switch {
	case len(rows) == 0:
		if len(blockedEngines(runs)) > 0 {
			out.Hint = "Available engines found no results, but this search is incomplete because other engines were unavailable. Do not conclude the subject does not exist."
		} else {
			out.Hint = "Every engine answered, and none of them had anything under these words. Search again with different wording rather than repeating this query."
		}
	case len(rows) >= maxRes:
		if canPaginate {
			out.Hint = "More results are available: call websearch again with page incremented, or narrow the query."
		} else {
			out.Hint = "The configured engines do not support pagination; narrow the query for other results."
		}
	}
	if blockedNames := blockedEngines(runs); len(blockedNames) > 0 {
		out.Hint = strings.TrimSpace(out.Hint + " Engines unavailable for this call: " + strings.Join(blockedNames, ", ") + ".")
	}

	if healthy == 0 {
		return out, fmt.Errorf("all search engines unavailable (%s)", describeFailures(runs))
	}
	return out, nil
}

// supportsPagination reports whether an engine can answer a later page. The
// OpenCode-compatible APIs and DeepSeek answer one result set per query, so a
// turn asking for page 2 must narrow the query instead of repeating page 1.
func supportsPagination(name string) bool {
	switch name {
	case EngineBrave, EngineBing, EngineDDG, EngineGoogle, EngineSearXNG:
		return true
	default:
		return false
	}
}

// describeFailures renders one line per engine for the all-blocked error.
func describeFailures(runs []engineRun) string {
	parts := make([]string, 0, len(runs))
	for _, r := range runs {
		reason := r.report.Reason
		if reason == "" {
			reason = string(r.report.Status)
		}
		parts = append(parts, r.name+": "+reason)
	}
	return strings.Join(parts, "; ")
}

// blockedEngines names the engines that contributed nothing because something
// stood in the way, so a partial answer still says what it is missing.
func blockedEngines(runs []engineRun) []string {
	var out []string
	for _, r := range runs {
		if r.report.Status == OutcomeBlocked || r.report.Status == OutcomeError {
			out = append(out, r.name)
		}
	}
	return out
}
