package agent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"auth/internal/core/piagent"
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

type readSpan struct {
	path   string
	offset int // 1-based; 0 means from start
	limit  int // 0 means full file / unbounded
}

func (r readSpan) covers(earlier readSpan) bool {
	if r.path == "" || r.path != earlier.path {
		return false
	}
	if r.offset <= 1 && r.limit == 0 {
		// Full read supersedes any prior read of the same file.
		return true
	}
	rStart := max(r.offset, 1)
	eStart := max(earlier.offset, 1)
	if rStart > eStart {
		return false
	}
	if r.limit == 0 {
		return true
	}
	if earlier.limit == 0 {
		return false
	}
	return rStart+r.limit >= eStart+earlier.limit
}

// EvictSupersededReads replaces earlier non-pinned `read` tool results whose
// file path and line span are completely covered by a later `read` call of the
// same file. This avoids keeping stale duplicate file contents in context
// without waiting for full compaction.
func EvictSupersededReads(messages []piagent.AgentMessage) []piagent.AgentMessage {
	if len(messages) == 0 {
		return messages
	}

	readArgsByCall := make(map[string]readSpan)
	pinned := make(map[string]bool)
	for _, msg := range messages {
		asst, ok := msg.(piagent.AssistantMessage)
		if !ok {
			continue
		}
		for _, block := range asst.Content {
			call, ok := block.(piagent.ToolCall)
			if !ok || call.ID == "" || call.Name != "read" || len(call.Arguments) == 0 {
				continue
			}
			var parsed struct {
				Path   string `json:"path"`
				Offset int    `json:"offset"`
				Limit  int    `json:"limit"`
				Keep   bool   `json:"keep"`
			}
			if json.Unmarshal(call.Arguments, &parsed) != nil {
				continue
			}
			if parsed.Keep {
				pinned[call.ID] = true
			}
			p := strings.TrimSpace(parsed.Path)
			if p == "" {
				continue
			}
			readArgsByCall[call.ID] = readSpan{
				path:   filepath.ToSlash(filepath.Clean(p)),
				offset: parsed.Offset,
				limit:  parsed.Limit,
			}
		}
	}
	if len(readArgsByCall) < 2 {
		return messages
	}

	var out []piagent.AgentMessage
	newerByPath := make(map[string][]readSpan)
	for index := len(messages) - 1; index >= 0; index-- {
		res, ok := messages[index].(piagent.ToolResultMessage)
		if !ok || res.ToolName != "read" || res.IsError {
			continue
		}
		span, known := readArgsByCall[res.ToolCallID]
		if !known {
			continue
		}
		if !pinned[res.ToolCallID] {
			superseded := false
			for _, newer := range newerByPath[span.path] {
				if newer.covers(span) {
					superseded = true
					break
				}
			}
			if superseded {
				text := contentText(res.Content)
				imgCount, _ := contentImageStats(res.Content)
				if imgCount == 0 && len(text) > 256 {
					if out == nil {
						out = append([]piagent.AgentMessage(nil), messages...)
					}
					evicted := res
					evicted.Content = piagent.ContentList{piagent.TextContent{
						Text: fmt.Sprintf("[read result for %s superseded by a newer read (%d characters omitted)]", span.path, len(text)),
					}}
					out[index] = evicted
				}
				continue
			}
		}
		newerByPath[span.path] = append(newerByPath[span.path], span)
	}

	if out == nil {
		return messages
	}
	return out
}

// ProgressiveShake performs a zero-LLM local pass that middle-elides older
// bulky tool outputs (outside the newest keepRecent tool results) when the
// estimated token count still exceeds targetTokens.
func ProgressiveShake(messages []piagent.AgentMessage, targetTokens, keepRecent int) []piagent.AgentMessage {
	if len(messages) == 0 || targetTokens <= 0 {
		return messages
	}
	if ContextTokens(messages) <= targetTokens {
		return messages
	}
	if keepRecent < 0 {
		keepRecent = 0
	}
	pinned := pinnedToolCallIDs(messages)

	// Identify indices of the newest keepRecent tool results to leave untouched.
	protected := make(map[int]bool)
	seen := 0
	for i := len(messages) - 1; i >= 0 && seen < keepRecent; i-- {
		if _, ok := messages[i].(piagent.ToolResultMessage); ok {
			protected[i] = true
			seen++
		}
	}

	const (
		minShakeBytes = 2400
		headKeepBytes = 700
		tailKeepBytes = 700
	)
	var out []piagent.AgentMessage
	for i := range messages {
		if protected[i] {
			continue
		}
		res, ok := messages[i].(piagent.ToolResultMessage)
		if !ok || pinned[res.ToolCallID] {
			continue
		}
		text := contentText(res.Content)
		if len(text) < minShakeBytes {
			continue
		}
		if out == nil {
			out = append([]piagent.AgentMessage(nil), messages...)
		}
		elided := elideHeadTailUTF8(text, headKeepBytes, tailKeepBytes)
		shaken := res
		shaken.Content = piagent.ContentList{piagent.TextContent{Text: elided}}
		out[i] = shaken
		if EstimateMessages(out) <= targetTokens {
			break
		}
	}

	if out == nil {
		return messages
	}
	return out
}

func elideHeadTailUTF8(text string, headBytes, tailBytes int) string {
	if len(text) <= headBytes+tailBytes+64 {
		return text
	}
	headEnd := headBytes
	for headEnd > 0 && !utf8.RuneStart(text[headEnd]) {
		headEnd--
	}
	tailStart := len(text) - tailBytes
	for tailStart < len(text) && !utf8.RuneStart(text[tailStart]) {
		tailStart++
	}
	if headEnd >= tailStart {
		return text
	}
	return fmt.Sprintf("%s\n\n...[%d bytes elided locally to preserve context budget]...\n\n%s",
		strings.TrimRight(text[:headEnd], "\r\n"),
		tailStart-headEnd,
		strings.TrimLeft(text[tailStart:], "\r\n"),
	)
}
