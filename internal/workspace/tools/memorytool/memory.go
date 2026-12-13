// Package memorytool exposes PineCode's transparent, weight-driven long-term
// memory engine to the agent as four focused tools: `memory_search`,
// `memory_read`, `memory_note`, and `memory_edit`.
package memorytool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"auth/internal/core/memory"
	"auth/internal/workspace/tooling"
)

// SearchTool builds `memory_search`, performing CJK + optional embedding hybrid recall.
func SearchTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "memory_search",
			Description: "Search long-term memories (supports Chinese/English mixed queries, code identifiers, and optional semantic embeddings). Results are ranked by relevance and explicit memory weight. Call `memory_read` to inspect the full text of a hit before updating it.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search keywords or natural-language question (Chinese or English).",
					},
					"include_shadow": map[string]any{
						"type":        "boolean",
						"description": "When true, also search archived/decayed shadow memories.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum results to return (default 8, max 20).",
					},
				},
			},
		},
		Execute: func(ctx context.Context, rawArgs string, env *tooling.Env) (string, error) {
			if env == nil || env.Memory == nil {
				return "", errors.New("memory engine is not enabled")
			}
			var args struct {
				Query         string `json:"query"`
				IncludeShadow bool   `json:"include_shadow"`
				Limit         int    `json:"limit"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			if args.Limit <= 0 {
				args.Limit = 8
			}
			if args.Limit > 20 {
				args.Limit = 20
			}
			hits, err := env.Memory.Recall(ctx, memory.RecallQuery{
				Query:         args.Query,
				ProjectID:     env.ProjectID,
				IncludeShadow: args.IncludeShadow,
				Limit:         args.Limit,
				RecordHit:     true,
			})
			if err != nil {
				return "", err
			}
			if env.Details != nil {
				env.Details["matches"] = len(hits)
			}
			if len(hits) == 0 {
				return fmt.Sprintf("未检索到与 %q 相关的长期记忆。", args.Query), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "找到 %d 条相关记忆（按相关度 × 综合权重排序）：\n", len(hits))
			for _, h := range hits {
				it := h.Item
				scopeLabel := "全局"
				if it.Scope == memory.ScopeProject {
					scopeLabel = "项目"
				}
				pin := ""
				if it.Pinned {
					pin = " [置顶]"
				}
				fmt.Fprintf(&b, "\n- **%s** (`%s`) | %s · %s · %s%s | 权重 %.0f%% (score=%.2f, 命中 %d 次)\n  %s\n",
					it.Title, it.ID, scopeLabel, it.Tier, it.Kind, pin,
					it.EffectiveWeight*100, h.Score, it.RecallCount,
					memory.TruncateRunes(it.Content, 240),
				)
			}
			return strings.TrimSpace(b.String()), nil
		},
	}
}

// ReadTool builds `memory_read`, returning the full memory row and reinforcing its weight.
func ReadTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "memory_read",
			Description: "Read the complete content and weight metadata of one memory by ID. Always read the full memory before replacing its text with `memory_edit`.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "Memory ID (e.g. mem_a1b2c3d4e5f6).",
					},
				},
			},
		},
		Execute: func(ctx context.Context, rawArgs string, env *tooling.Env) (string, error) {
			if env == nil || env.Memory == nil {
				return "", errors.New("memory engine is not enabled")
			}
			var args struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			it, err := env.Memory.Get(ctx, args.ID, true)
			if err != nil {
				return "", err
			}
			if it == nil {
				return "", fmt.Errorf("未找到 ID 为 %q 的记忆", args.ID)
			}
			return fmt.Sprintf(
				"---\nid: %s\nscope: %s\ntier: %s\nkind: %s\nstatus: %s\nveracity: %s\npinned: %t\nimportance: %.2f\nstrength: %.2f\neffective_weight: %.2f\nrecall_count: %d\ntags: [%s]\n---\n# %s\n\n%s",
				it.ID, it.Scope, it.Tier, it.Kind, it.Status, it.Veracity, it.Pinned,
				it.Importance, it.Strength, it.EffectiveWeight, it.RecallCount,
				strings.Join(it.Tags, ", "), it.Title, it.Content,
			), nil
		},
	}
}

// NoteTool builds `memory_note` for saving durable user preferences, decisions, or corrections immediately.
func NoteTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "memory_note",
			Description: "Save a durable long-term memory immediately (e.g. when the user explicitly asks to remember something, corrects a mistake, or establishes a lasting preference/decision). Keep memories concise, preserve code identifiers verbatim, and never store secrets.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"title", "content"},
				"properties": map[string]any{
					"title": map[string]any{
						"type":        "string",
						"description": "Short descriptive title (<= 30 chars).",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "Concise, self-contained memory text (use the user's language).",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"global", "project"},
						"description": "Whether this memory applies globally across projects or only to the current project (default: project when in a project, else global).",
					},
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"preference", "correction", "fact", "decision", "workflow"},
						"description": "Category of memory (default: fact).",
					},
					"tags": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional short tags to aid Chinese/English recall.",
					},
					"importance": map[string]any{
						"type":        "number",
						"description": "Base importance in [0.1, 1.0] (default 0.75).",
					},
					"pin": map[string]any{
						"type":        "boolean",
						"description": "Pin into Core memory (always in system prompt, immune to decay). Use sparingly for critical rules.",
					},
				},
			},
		},
		Execute: func(ctx context.Context, rawArgs string, env *tooling.Env) (string, error) {
			if env == nil || env.Memory == nil {
				return "", errors.New("memory engine is not enabled")
			}
			var args struct {
				Title      string   `json:"title"`
				Content    string   `json:"content"`
				Scope      string   `json:"scope"`
				Kind       string   `json:"kind"`
				Tags       []string `json:"tags"`
				Importance float64  `json:"importance"`
				Pin        bool     `json:"pin"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			scope := memory.ScopeGlobal
			projectID := ""
			if args.Scope == "project" || (args.Scope == "" && env.ProjectID != "") {
				if env.ProjectID != "" {
					scope = memory.ScopeProject
					projectID = env.ProjectID
				}
			}
			tier := memory.TierWorking
			if args.Pin {
				tier = memory.TierCore
			}
			imp := args.Importance
			if imp <= 0 {
				imp = 0.75
			}
			created, err := env.Memory.Create(ctx, memory.CreateInput{
				Scope:           scope,
				ProjectID:       projectID,
				Tier:            tier,
				Kind:            memory.Kind(args.Kind),
				Status:          memory.StatusConfirmed,
				Veracity:        memory.VeracityStated,
				Pinned:          args.Pin,
				Title:           args.Title,
				Content:         args.Content,
				Tags:            args.Tags,
				Importance:      imp,
				SourceSessionID: env.SessionID,
			})
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("已记录记忆 `%s`（%s · %s · 综合权重 %.0f%%）：%s",
				created.ID, created.Tier, created.Kind, created.EffectiveWeight*100, created.Title), nil
		},
	}
}

// EditTool builds `memory_edit` for updating, softly invalidating (shadowing), or restoring a memory.
func EditTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "memory_edit",
			Description: "Update, invalidate (move to shadow layer with optional replacement_id), or restore an existing long-term memory by ID. Call `memory_read` first before replacing content.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"op", "id"},
				"properties": map[string]any{
					"op": map[string]any{
						"type":        "string",
						"enum":        []string{"update", "invalidate", "restore"},
						"description": "Operation to apply.",
					},
					"id": map[string]any{
						"type":        "string",
						"description": "Target memory ID.",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Replacement title for `update`.",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "Replacement full content for `update`.",
					},
					"importance": map[string]any{
						"type":        "number",
						"description": "Updated importance in [0.0, 1.0] for `update`.",
					},
					"pin": map[string]any{
						"type":        "boolean",
						"description": "Pin or unpin the memory for `update`.",
					},
					"reason": map[string]any{
						"type":        "string",
						"description": "Reason when using `invalidate`.",
					},
					"replacement_id": map[string]any{
						"type":        "string",
						"description": "Superseding memory ID when using `invalidate`.",
					},
				},
			},
		},
		Execute: func(ctx context.Context, rawArgs string, env *tooling.Env) (string, error) {
			if env == nil || env.Memory == nil {
				return "", errors.New("memory engine is not enabled")
			}
			var args struct {
				Op            string   `json:"op"`
				ID            string   `json:"id"`
				Title         *string  `json:"title"`
				Content       *string  `json:"content"`
				Importance    *float64 `json:"importance"`
				Pin           *bool    `json:"pin"`
				Reason        string   `json:"reason"`
				ReplacementID string   `json:"replacement_id"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			switch args.Op {
			case "update":
				updated, err := env.Memory.Update(ctx, args.ID, memory.UpdateInput{
					Title:      args.Title,
					Content:    args.Content,
					Importance: args.Importance,
					Pinned:     args.Pin,
				})
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("已更新记忆 `%s`（%s · 综合权重 %.0f%%）。", updated.ID, updated.Tier, updated.EffectiveWeight*100), nil
			case "invalidate":
				archived, err := env.Memory.ArchiveToShadow(ctx, args.ID, args.Reason, args.ReplacementID)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("已将记忆 `%s` 移入阴影归档层（可随时在记忆页面复活）。", archived.ID), nil
			case "restore":
				restored, err := env.Memory.RestoreFromShadow(ctx, args.ID)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("已将记忆 `%s` 从阴影层复活至 `%s`。", restored.ID, restored.Tier), nil
			default:
				return "", fmt.Errorf("不支持的操作 op=%q（仅支持 update / invalidate / restore）", args.Op)
			}
		},
	}
}
