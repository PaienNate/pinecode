// Package history exposes read-only tools for searching and inspecting past
// session transcripts so the agent can recall prior design decisions, bug
// investigations, and user preferences on demand.
package history

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"auth/internal/workspace/tooling"
)

const (
	defaultSearchLimit = 8
	maxSearchLimit     = 20
	defaultReadBefore  = 3
	defaultReadAfter   = 5
	maxReadWindow      = 20
)

// SessionSearchTool searches past conversations via the server's FTS5 index.
func SessionSearchTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "session_search",
			Description: "Search past conversation transcripts in this workspace (or across all projects) to recall prior decisions, fixes, or context. " +
				"Returns matching session IDs, entry IDs, and snippets. Follow up with session_read to inspect surrounding turns.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search keywords or phrase to match in prior sessions.",
					},
					"role": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "user", "assistant"},
						"description": "Filter matches by speaker role (default: all).",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"project", "all"},
						"description": "Search only the current project (default) or all projects.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of hits to return (default 8, max 20).",
					},
					"include_current": map[string]any{
						"type":        "boolean",
						"description": "Whether to include matches from the current session (default: false).",
					},
				},
				"required": []string{"query"},
			},
		},
		RequiresPermission: false,
		Execute:            executeSessionSearch,
	}
}

// SessionReadTool reads a bounded window of messages from a past session.
func SessionReadTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "session_read",
			Description: "Read a bounded window of messages from a past session transcript (identified via session_search). " +
				"When around_entry_id is omitted, returns the most recent turns of that session.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{
						"type":        "string",
						"description": "Target session ID returned by session_search.",
					},
					"around_entry_id": map[string]any{
						"type":        "string",
						"description": "Optional entry ID to anchor the window around.",
					},
					"before": map[string]any{
						"type":        "integer",
						"description": "Number of entries before the anchor to include (default 3).",
					},
					"after": map[string]any{
						"type":        "integer",
						"description": "Number of entries after the anchor to include (default 5).",
					},
				},
				"required": []string{"session_id"},
			},
		},
		RequiresPermission: false,
		Execute:            executeSessionRead,
	}
}

type searchArgs struct {
	Query          string `json:"query"`
	Role           string `json:"role"`
	Scope          string `json:"scope"`
	Limit          int    `json:"limit"`
	IncludeCurrent bool   `json:"include_current"`
}

func executeSessionSearch(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	if env == nil || env.SearchSessions == nil {
		return "", errors.New("session_search is unavailable in this environment")
	}
	args, err := tooling.ParseArgs[searchArgs](argsJSON)
	if err != nil {
		return "", err
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return "", errors.New("session_search: query is required")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	scope := strings.ToLower(strings.TrimSpace(args.Scope))
	if scope != "all" {
		scope = "project"
	}
	role := strings.ToLower(strings.TrimSpace(args.Role))
	if role != "user" && role != "assistant" {
		role = "all"
	}

	hits, err := env.SearchSessions(ctx, tooling.SessionSearchRequest{
		Query:          query,
		Role:           role,
		Scope:          scope,
		Limit:          limit,
		IncludeCurrent: args.IncludeCurrent,
	})
	if err != nil {
		return "", fmt.Errorf("session_search: %w", err)
	}
	if len(hits) == 0 {
		return fmt.Sprintf("No matching prior session entries found for %q (scope=%s).", query, scope), nil
	}

	env.SetDetail("hits", len(hits))
	var b strings.Builder
	fmt.Fprintf(&b, "Found %d match(es) for %q (scope=%s):\n", len(hits), query, scope)
	for i, hit := range hits {
		ts := ""
		if hit.CreatedAt > 0 {
			ts = time.UnixMilli(hit.CreatedAt).UTC().Format("2006-01-02 15:04Z")
		}
		title := strings.TrimSpace(hit.SessionTitle)
		if title == "" {
			title = "(untitled)"
		}
		fmt.Fprintf(&b, "\n%d. session_id=%s", i+1, hit.SessionID)
		if hit.EntryID != "" {
			fmt.Fprintf(&b, " entry_id=%s", hit.EntryID)
		}
		if hit.Role != "" {
			fmt.Fprintf(&b, " role=%s", hit.Role)
		}
		if ts != "" {
			fmt.Fprintf(&b, " at=%s", ts)
		}
		fmt.Fprintf(&b, " title=%q", title)
		if hit.ProjectName != "" && scope == "all" {
			fmt.Fprintf(&b, " project=%q", hit.ProjectName)
		}
		if snippet := strings.TrimSpace(hit.Snippet); snippet != "" {
			fmt.Fprintf(&b, "\n   %s", snippet)
		}
	}
	return b.String(), nil
}

type readArgs struct {
	SessionID     string `json:"session_id"`
	AroundEntryID string `json:"around_entry_id"`
	Before        *int   `json:"before"`
	After         *int   `json:"after"`
}

func executeSessionRead(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	if env == nil || env.ReadSession == nil {
		return "", errors.New("session_read is unavailable in this environment")
	}
	args, err := tooling.ParseArgs[readArgs](argsJSON)
	if err != nil {
		return "", err
	}
	targetID := strings.TrimSpace(args.SessionID)
	if targetID == "" {
		return "", errors.New("session_read: session_id is required")
	}
	before := defaultReadBefore
	if args.Before != nil {
		before = *args.Before
	}
	after := defaultReadAfter
	if args.After != nil {
		after = *args.After
	}
	if before < 0 {
		before = 0
	}
	if after < 0 {
		after = 0
	}
	if before+after+1 > maxReadWindow {
		if before > maxReadWindow/2 {
			before = maxReadWindow / 2
		}
		after = maxReadWindow - before - 1
	}

	res, err := env.ReadSession(ctx, tooling.SessionReadRequest{
		SessionID:     targetID,
		AroundEntryID: strings.TrimSpace(args.AroundEntryID),
		Before:        before,
		After:         after,
	})
	if err != nil {
		return "", fmt.Errorf("session_read: %w", err)
	}
	if len(res.Entries) == 0 {
		return fmt.Sprintf("Session %s has no readable message entries.", targetID), nil
	}

	env.SetDetail("entries", len(res.Entries))
	title := strings.TrimSpace(res.SessionTitle)
	if title == "" {
		title = "(untitled)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Session %s (%q) — showing %d of %d message(s):\n", res.SessionID, title, len(res.Entries), res.TotalEntries)
	for _, entry := range res.Entries {
		ts := ""
		if entry.CreatedAt > 0 {
			ts = " " + time.UnixMilli(entry.CreatedAt).UTC().Format("2006-01-02 15:04Z")
		}
		fmt.Fprintf(&b, "\n[%s | %s%s]\n%s\n", entry.Role, entry.EntryID, ts, strings.TrimSpace(entry.Text))
	}
	return strings.TrimRight(b.String(), "\n"), nil
}
