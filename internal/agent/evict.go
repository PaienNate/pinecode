package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"auth/internal/piagent"
)

// rereadableTools are the tools whose result can be fetched again by repeating
// the call, and therefore the only ones whose text may be dropped from a
// request.
//
// `shell` and any MCP tool are deliberately absent: a command or a remote
// server may not give the same answer twice, or may have changed something by
// running, so replacing its output would withhold what cannot be recovered.
var rereadableTools = map[string]bool{
	"read": true,
	"list": true,
	"glob": true,
	"grep": true,
}

// EvictOptions bounds what eviction keeps.
type EvictOptions struct {
	// KeepRecent is how many of the newest rereadable results stay intact.
	KeepRecent int
	// MinBytes is the size at or below which a result is never worth a
	// placeholder.
	MinBytes int
}

// EvictResults rewrites superseded tool results into short placeholders.
//
// This is a projection over the slice sent to the model: the stored transcript
// is never touched, and the caller's slice is not modified. The pairing stays
// valid because role, tool call id and position of every message are kept; only
// the text of an old result shrinks.
//
// It returns messages itself when nothing was evicted, so a caller can tell
// whether the projection changed anything by comparing the two slices.
func EvictResults(messages []piagent.AgentMessage, options EvictOptions) []piagent.AgentMessage {
	if len(messages) == 0 {
		return messages
	}
	if options.KeepRecent <= 0 {
		options.KeepRecent = DefaultEvictKeepRecent
	}
	if options.MinBytes <= 0 {
		options.MinBytes = DefaultEvictMinBytes
	}

	// Collect tool call IDs explicitly pinned with `"keep": true` so eviction
	// respects the contract advertised in read/grep schemas.
	pinned := pinnedToolCallIDs(messages)

	// Walk backwards so the newest results are the ones that survive.
	var out []piagent.AgentMessage
	kept := 0
	for index := len(messages) - 1; index >= 0; index-- {
		result, ok := messages[index].(piagent.ToolResultMessage)
		if !ok || !rereadableTools[result.ToolName] {
			continue
		}
		if pinned[result.ToolCallID] {
			continue
		}

		kept++
		if kept <= options.KeepRecent {
			continue
		}

		text := contentText(result.Content)
		if len(text) <= options.MinBytes {
			continue
		}

		if out == nil {
			out = append([]piagent.AgentMessage(nil), messages...)
		}
		evicted := result
		evicted.Content = piagent.ContentList{piagent.TextContent{
			Text: fmt.Sprintf(
				"[%s result omitted: %d characters. The call can be repeated if the content is needed again.]",
				result.ToolName, len(text),
			),
		}}
		out[index] = evicted
	}

	if out == nil {
		return messages
	}

	return out
}

// pinnedToolCallIDs returns the set of tool call IDs whose arguments set
// `"keep": true`.
func pinnedToolCallIDs(messages []piagent.AgentMessage) map[string]bool {
	var pinned map[string]bool
	for _, msg := range messages {
		assistant, ok := msg.(piagent.AssistantMessage)
		if !ok {
			continue
		}
		for _, block := range assistant.Content {
			call, ok := block.(piagent.ToolCall)
			if !ok || call.ID == "" || len(call.Arguments) == 0 {
				continue
			}
			var args struct {
				Keep bool `json:"keep"`
			}
			if json.Unmarshal(call.Arguments, &args) == nil && args.Keep {
				if pinned == nil {
					pinned = map[string]bool{}
				}
				pinned[call.ID] = true
			}
		}
	}
	return pinned
}

// contentText is the readable text of a block list.
func contentText(blocks piagent.ContentList) string {
	var b strings.Builder
	for _, block := range blocks {
		if text, ok := block.(piagent.TextContent); ok {
			b.WriteString(text.Text)
		}
	}

	return b.String()
}
