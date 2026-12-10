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
		imgCount, imgBytes := contentImageStats(result.Content)
		if imgCount == 0 && len(text) <= options.MinBytes {
			continue
		}

		if out == nil {
			out = append([]piagent.AgentMessage(nil), messages...)
		}
		evicted := result
		var note string
		if imgCount > 0 {
			note = fmt.Sprintf(
				"[%s result omitted: %d characters, %d image(s) (%d bytes). The call can be repeated if the content is needed again.]",
				result.ToolName, len(text), imgCount, imgBytes,
			)
		} else {
			note = fmt.Sprintf(
				"[%s result omitted: %d characters. The call can be repeated if the content is needed again.]",
				result.ToolName, len(text),
			)
		}
		evicted.Content = piagent.ContentList{piagent.TextContent{Text: note}}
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

// EvictStaleImages strips ImageContent blocks from older ToolResultMessages
// (keeping the newest keepRecent image-bearing tool results intact) so base64
// images from read/MCP tools cannot accumulate across turns and trigger HTTP 413
// request_too_large errors while leaving text history untouched for prompt caching.
func EvictStaleImages(messages []piagent.AgentMessage, keepRecent int) []piagent.AgentMessage {
	if len(messages) == 0 {
		return messages
	}
	if keepRecent < 0 {
		keepRecent = 0
	}
	var out []piagent.AgentMessage
	kept := 0
	for index := len(messages) - 1; index >= 0; index-- {
		result, ok := messages[index].(piagent.ToolResultMessage)
		if !ok {
			continue
		}
		imgCount, imgBytes := contentImageStats(result.Content)
		if imgCount == 0 {
			continue
		}
		kept++
		if kept <= keepRecent {
			continue
		}
		if out == nil {
			out = append([]piagent.AgentMessage(nil), messages...)
		}
		filtered := make(piagent.ContentList, 0, len(result.Content))
		for _, block := range result.Content {
			if _, isImg := block.(piagent.ImageContent); isImg {
				continue
			}
			filtered = append(filtered, block)
		}
		filtered = append(filtered, piagent.TextContent{
			Text: fmt.Sprintf("[%s: %d earlier image(s) omitted (%d bytes) to stay within request payload limits; repeat the tool call if needed]",
				result.ToolName, imgCount, imgBytes),
		})
		evicted := result
		evicted.Content = filtered
		out[index] = evicted
	}
	if out == nil {
		return messages
	}
	return out
}

func contentImageStats(blocks piagent.ContentList) (count, bytes int) {
	for _, block := range blocks {
		if img, ok := block.(piagent.ImageContent); ok {
			count++
			bytes += len(img.Data)
		}
	}
	return count, bytes
}

// contentText is the readable text of a block list, including inlined file
// resources so compaction transcripts do not silently drop attached files.
func contentText(blocks piagent.ContentList) string {
	var b strings.Builder
	for _, block := range blocks {
		switch part := block.(type) {
		case piagent.TextContent:
			b.WriteString(part.Text)
		case piagent.ResourceContent:
			label := strings.TrimSpace(part.Name)
			if label == "" {
				label = strings.TrimSpace(part.URI)
			}
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			if label != "" {
				fmt.Fprintf(&b, "[file: %s]\n", label)
			}
			b.WriteString(part.Text)
		}
	}

	return b.String()
}
