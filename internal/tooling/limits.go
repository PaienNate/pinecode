package tooling

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// hardMaxLimitedOutputBytes is the byte safety ceiling applied whenever a line
// limit is enabled. It prevents a single minified/base64 line from bypassing the
// guard. Disabled line limits remain fully unlimited.
const hardMaxLimitedOutputBytes = 64 * 1024

// Built-in default per-tool line ceilings applied to tool results and errors
// before they enter the model's context. Each positive limit also engages
// hardMaxLimitedOutputBytes so single-line blobs cannot slip past a line cap.
const (
	DefaultOutputLimitRead      = 1000
	DefaultOutputLimitGrep      = 200
	DefaultOutputLimitGlob      = 300
	DefaultOutputLimitList      = 400
	DefaultOutputLimitShell     = 500
	DefaultOutputLimitWebFetch  = 800
	DefaultOutputLimitWebSearch = 200
	DefaultOutputLimitDefault   = 1000
)

// DefaultOutputLineLimits returns a fresh copy of the default per-tool line
// limits for production tool environments. The empty-string key carries the
// fallback ceiling for unlisted tools (including LSP and MCP tools).
func DefaultOutputLineLimits() map[string]int {
	return map[string]int{
		"read":      DefaultOutputLimitRead,
		"grep":      DefaultOutputLimitGrep,
		"glob":      DefaultOutputLimitGlob,
		"list":      DefaultOutputLimitList,
		"shell":     DefaultOutputLimitShell,
		"webfetch":  DefaultOutputLimitWebFetch,
		"websearch": DefaultOutputLimitWebSearch,
		"":          DefaultOutputLimitDefault,
	}
}

// TruncateLines caps out to at most maxLines lines and, while that limit is
// enabled, to hardMaxLimitedOutputBytes. When it truncates it appends a marker
// naming the config knob (hint) and how much was dropped, so the model knows the
// result is partial and how to fetch the rest. maxLines <= 0 means unlimited.
func TruncateLines(out string, maxLines int, hint string) string {
	if maxLines <= 0 || out == "" {
		return out
	}
	// Count lines without allocating a full split when the output is short.
	total := strings.Count(out, "\n") + 1
	// A trailing newline means the last "line" is empty; do not count it.
	if strings.HasSuffix(out, "\n") {
		total--
	}

	lineCut := len(out)
	if total > maxLines {
		// Keep the first maxLines lines.
		lineCut = 0
		for range maxLines {
			nl := strings.IndexByte(out[lineCut:], '\n')
			if nl < 0 {
				lineCut = len(out)
				break
			}
			lineCut += nl + 1
		}
	}

	byteCut := len(out)
	if len(out) > hardMaxLimitedOutputBytes {
		byteCut = safeBytePrefix(out, hardMaxLimitedOutputBytes)
	}

	cut := lineCut
	truncatedByBytes := byteCut < cut
	if truncatedByBytes {
		cut = byteCut
	}
	if cut >= len(out) {
		return out
	}

	head := strings.TrimRight(out[:cut], "\r\n")
	var marker string
	if truncatedByBytes {
		marker = fmt.Sprintf("[output truncated: showing first %d of %d bytes", len(head), len(out))
	} else {
		marker = fmt.Sprintf("[output truncated: showing first %d of %d lines", maxLines, total)
	}
	if strings.TrimSpace(hint) != "" {
		marker += " (" + strings.TrimSpace(hint) + ")"
	}
	marker += "]"
	return head + "\n" + marker
}

// safeBytePrefix returns a cut point no larger than max that does not split a
// valid UTF-8 rune. When a newline is reasonably close to the ceiling, it cuts
// there instead so ordinary multi-line output does not end in a partial record.
func safeBytePrefix(out string, limit int) int {
	if limit <= 0 || len(out) <= limit {
		return len(out)
	}
	cut := limit
	if nl := strings.LastIndexByte(out[:cut], '\n'); nl >= cut/2 {
		cut = nl + 1
	}
	// Bound the backwards walk to at most utf8.UTFMax-1 bytes so invalid
	// non-UTF-8 continuation byte runs cannot collapse cut down to 0.
	start := cut
	for cut > 0 && cut < len(out) && start-cut < utf8.UTFMax-1 && !utf8.RuneStart(out[cut]) {
		cut--
	}
	return cut
}

// SafeUTF8Prefix returns a byte offset no larger than limit that never splits a
// UTF-8 rune. When a newline sits in the second half of the budget, it cuts at
// that line boundary instead so multi-line output does not end mid-line.
func SafeUTF8Prefix(out string, limit int) int {
	return safeBytePrefix(out, limit)
}

// outputLimitHint names how the model can narrow a truncated result for a tool.
func outputLimitHint(tool string) string {
	switch tool {
	case "read":
		return "use offset/limit to read further"
	case "grep":
		return "narrow the pattern or path"
	case "glob":
		return "narrow the pattern or path"
	case "list":
		return "target a subdirectory or smaller depth"
	case "shell", "run_command", "ssh_run_command":
		return "filter or pipe the command output, e.g. with head/tail/grep"
	case "webfetch":
		return "fetch a more specific page or section"
	case "websearch":
		return "narrow the query"
	default:
		return "narrow the query or parameters"
	}
}

// ApplyOutputLimit truncates a tool result to the per-tool line ceiling carried by
// env. It is a no-op when env is nil, carries no limits, or the tool's limit is 0
// (unlimited). Used by the registry for built-ins and by the agent for MCP calls.
func ApplyOutputLimit(out, tool string, env *Env) string {
	if env == nil {
		return out
	}
	limit := env.OutputLineLimit(tool)
	if limit <= 0 {
		return out
	}
	return TruncateLines(out, limit, outputLimitHint(tool))
}

type outputLimitedError struct {
	cause error
	text  string
}

func (e *outputLimitedError) Error() string { return e.text }
func (e *outputLimitedError) Unwrap() error { return e.cause }

// ApplyOutputLimitError applies the same output ceiling to a tool error while
// retaining its original cause for errors.Is/errors.As.
func ApplyOutputLimitError(err error, tool string, env *Env) error {
	if err == nil {
		return nil
	}
	text := ApplyOutputLimit(err.Error(), tool, env)
	if text == err.Error() {
		return err
	}
	return &outputLimitedError{cause: err, text: text}
}
