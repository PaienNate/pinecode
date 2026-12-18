package agent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	piagent "github.com/PaienNate/pineagent"
	"github.com/PaienNate/pineagent/ctxutil"
)

var defaultCodingEvictable = ctxutil.ToolSet("read", "list", "glob", "grep")

// EvictOptions aliases [ctxutil.EvictOptions].
type EvictOptions = ctxutil.EvictOptions

// EvictResults delegates to [ctxutil.EvictResults], defaulting Evictable to
// PineCode's repeatable workspace read tools ("read", "list", "glob", "grep")
// when options.Evictable is nil.
func EvictResults(messages []piagent.AgentMessage, options EvictOptions) []piagent.AgentMessage {
	if options.Evictable == nil {
		options.Evictable = defaultCodingEvictable
	}
	return ctxutil.EvictResults(messages, options)
}

// EvictStaleImages delegates to [ctxutil.EvictStaleImages].
func EvictStaleImages(messages []piagent.AgentMessage, keepRecent int) []piagent.AgentMessage {
	return ctxutil.EvictStaleImages(messages, keepRecent)
}

// ProgressiveShake delegates to [ctxutil.ProgressiveShake].
func ProgressiveShake(messages []piagent.AgentMessage, targetTokens, keepRecent int) []piagent.AgentMessage {
	return ctxutil.ProgressiveShake(messages, targetTokens, keepRecent)
}

func contentText(blocks piagent.ContentList) string {
	return ctxutil.ContentText(blocks)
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
