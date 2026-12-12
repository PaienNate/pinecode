package fs

import (
	"strconv"
	"strings"

	"auth/internal/workspace/hashline"
	"auth/internal/workspace/tooling"
)

// anchorGrepOutput rewrites `path:line:content` records into anchored sections.
//
// It runs on both search engines, which is why it is a post-processor rather
// than part of either one: the system ripgrep and the built-in walker already
// agree on the record shape, and anchoring them here keeps the two from
// drifting.
//
// The payoff is that a line a search turned up can be edited without reading
// the file first — the search showed that line, and the store records exactly
// what was shown.
func anchorGrepOutput(records, sessionID string) string {
	if strings.TrimSpace(records) == "" {
		return records
	}

	type hit struct {
		number  int
		content string
	}
	order := []string{}
	byPath := map[string][]hit{}

	for _, row := range strings.Split(records, "\n") {
		path, number, content, ok := splitRecord(row)
		if !ok {
			// A row the engines do not agree on is passed through untouched
			// rather than dropped.
			order = append(order, "\x00"+row)
			continue
		}
		if _, seen := byPath[path]; !seen {
			order = append(order, path)
		}
		byPath[path] = append(byPath[path], hit{number: number, content: content})
	}

	var out strings.Builder
	for _, entry := range order {
		if strings.HasPrefix(entry, "\x00") {
			out.WriteString(strings.TrimPrefix(entry, "\x00"))
			out.WriteByte('\n')
			continue
		}

		hits := byPath[entry]
		lines := make([]int, 0, len(hits))
		for _, h := range hits {
			lines = append(lines, h.number)
		}

		// A file the search could not re-read keeps its unanchored rows rather
		// than claiming a tag it cannot back.
		text, err := readTextFile(entry)
		if err != nil {
			for _, h := range hits {
				out.WriteString(entry + ":" + strconv.Itoa(h.number) + ":" + h.content + "\n")
			}
			continue
		}

		key, err := canonicalPath(entry)
		if err != nil {
			for _, h := range hits {
				out.WriteString(entry + ":" + strconv.Itoa(h.number) + ":" + h.content + "\n")
			}
			continue
		}
		tag := hashline.ForSession(sessionID).Record(key, text, spansOf(lines))
		out.WriteString(hashline.Header(entry, tag))
		out.WriteByte('\n')
		for _, h := range hits {
			out.WriteString(strconv.Itoa(h.number) + ":" + h.content + "\n")
		}
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// splitRecord reads `path:line:content`, taking the first `:<digits>:` as the
// separator so a path that itself holds a colon still works.
func splitRecord(row string) (string, int, string, bool) {
	for i := range len(row) {
		if row[i] != ':' {
			continue
		}
		j := i + 1
		for j < len(row) && row[j] >= '0' && row[j] <= '9' {
			j++
		}
		if j == i+1 || j >= len(row) || row[j] != ':' {
			continue
		}
		number, err := strconv.Atoi(row[i+1 : j])
		if err != nil || number < 1 {
			continue
		}
		return row[:i], number, row[j+1:], true
	}
	return "", 0, "", false
}

// spansOf coalesces a sorted list of line numbers into ranges.
func spansOf(lines []int) []hashline.Span {
	if len(lines) == 0 {
		return nil
	}
	spans := []hashline.Span{{Start: lines[0], End: lines[0]}}
	for _, line := range lines[1:] {
		last := &spans[len(spans)-1]
		if line == last.End+1 {
			last.End = line
			continue
		}
		if line <= last.End {
			continue
		}
		spans = append(spans, hashline.Span{Start: line, End: line})
	}
	return spans
}

// readTextFile reads a regular text file up to readTextMaxBytes the way read
// does, so a tag computed here matches the one a read would print without
// hanging on FIFOs or loading multi-hundred-MB binaries into memory.
func readTextFile(path string) (string, error) {
	data, err := readRegularFileBounded(path, readTextMaxBytes)
	if err != nil {
		return "", err
	}
	text, err := decodeText(data)
	if err != nil {
		return "", err
	}
	return text, nil
}

// sessionID is the session a call belongs to, or "" when the surface has none.
func sessionID(env *tooling.Env) string {
	if env == nil {
		return ""
	}
	return env.SessionID
}
