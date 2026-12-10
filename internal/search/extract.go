package search

import (
	"encoding/json"
	"strings"
)

// ExtractMessageText extracts plain searchable conversation text from a raw
// session_entry.data JSON payload.
//
// Only user prompts and assistant visible text replies are indexed: tool calls,
// tool results, thinking/reasoning blocks, and synthetic goal turns are skipped.
func ExtractMessageText(raw string) (role string, text string, ok bool) {
	if raw == "" {
		return "", "", false
	}
	// Fast path: skip huge toolResult payloads without decoding the JSON.
	if strings.Contains(raw, `"role":"toolResult"`) ||
		strings.Contains(raw, `"role": "toolResult"`) ||
		strings.Contains(raw, `"role":"tool_result"`) ||
		strings.Contains(raw, `"role": "tool_result"`) {
		return "", "", false
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return "", "", false
	}

	r, _ := payload["role"].(string)
	switch r {
	case "user":
		// Skip synthetic goal prompts; they are system-generated directives, not user speech.
		if _, isGoal := payload["goal_turn"].(map[string]any); isGoal {
			return "", "", false
		}
		if pp, ok := payload["promptPayload"].(map[string]any); ok {
			if t, ok := pp["text"].(string); ok {
				if clean := normalizeText(t); clean != "" {
					return "user", clean, true
				}
			}
		}
		if clean := normalizeText(flattenUserContent(payload["content"])); clean != "" {
			return "user", clean, true
		}
		return "", "", false

	case "assistant":
		if clean := normalizeText(flattenAssistantTextOnly(payload["content"])); clean != "" {
			return "assistant", clean, true
		}
		return "", "", false

	default:
		return "", "", false
	}
}

// flattenUserContent extracts visible text from a user message's content field
// (either a plain string or an array of content parts with type == "text").
func flattenUserContent(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, item := range c {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			t, _ := part["type"].(string)
			if t != "" && t != "text" && t != "input_text" {
				continue
			}
			if s, ok := part["text"].(string); ok && s != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(s)
			}
		}
		return b.String()
	default:
		return ""
	}
}

// flattenAssistantTextOnly extracts ONLY visible assistant text replies,
// explicitly ignoring thinking, reasoning, toolCall, tool_call, and tool parts.
func flattenAssistantTextOnly(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, item := range c {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if t, _ := part["type"].(string); t != "text" {
				continue
			}
			if s, ok := part["text"].(string); ok && s != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(s)
			}
		}
		return b.String()
	default:
		return ""
	}
}

func normalizeText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return s
}
