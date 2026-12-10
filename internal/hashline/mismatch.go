package hashline

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	mismatchContextLinesCount = 2
	seenLineRevealCap         = 40
	seenLineRevealMaxColumns  = 512
)

type linePair struct {
	old int
	new int
}

type mismatchDetails struct {
	path             string
	expectedTag      string
	actualTag        string
	fileLines        []string
	anchorLines      []int
	movedAnchors     []linePair
	changedAnchors   []linePair
	removedAnchors   []linePair
	hashRecognized   bool
	anchorsRelocated bool
	tagOriginPaths   []string
}

func anchoredContextLineNumbers(centers []int, lineCount int) []int {
	set := make(map[int]bool)
	for _, line := range centers {
		if line < 1 || line > lineCount {
			continue
		}
		lo := line - mismatchContextLinesCount
		if lo < 1 {
			lo = 1
		}
		hi := line + mismatchContextLinesCount
		if hi > lineCount {
			hi = lineCount
		}
		for n := lo; n <= hi; n++ {
			set[n] = true
		}
	}
	out := make([]int, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

func mismatchContextLines(anchorLines []int, estimates []linePair, lineCount int) []int {
	centers := make([]int, 0, len(anchorLines)+len(estimates))
	centers = append(centers, anchorLines...)
	for _, est := range estimates {
		centers = append(centers, est.new)
	}
	return anchoredContextLineNumbers(centers, lineCount)
}

func formatContextRows(displayLines []int, marked []int, fileLines []string) []string {
	markSet := make(map[int]bool, len(marked))
	for _, line := range marked {
		markSet[line] = true
	}
	var rows []string
	prev := 0
	for _, lineNo := range displayLines {
		if prev > 0 && lineNo > prev+1 {
			rows = append(rows, "...")
		}
		prev = lineNo
		marker := " "
		if markSet[lineNo] {
			marker = "*"
		}
		text := ""
		if lineNo >= 1 && lineNo <= len(fileLines) {
			text = fileLines[lineNo-1]
		}
		rows = append(rows, fmt.Sprintf("%s%d:%s", marker, lineNo, text))
	}
	return rows
}

func formatMismatchMessage(d mismatchDetails) (string, []int) {
	estimates := make([]linePair, 0, len(d.changedAnchors)+len(d.removedAnchors))
	estimates = append(estimates, d.changedAnchors...)
	estimates = append(estimates, d.removedAnchors...)

	displayLines := mismatchContextLines(d.anchorLines, estimates, len(d.fileLines))
	contextRows := formatContextRows(displayLines, d.anchorLines, d.fileLines)
	offerResend := len(contextRows) > 0 && len(d.tagOriginPaths) == 0

	var lines []string
	if d.hashRecognized {
		lines = append(lines, fmt.Sprintf("Edit rejected for %s: file changed between read and edit.", d.path))
		if d.anchorsRelocated {
			lines = append(lines, fmt.Sprintf(
				"Section is bound to #%s, but the current file hashes to #%s. If a prior edit in this session modified this file, copy the [%s#%s] header from that edit's response; otherwise re-read the file with `read` to refresh the tag before retrying.",
				d.expectedTag, d.actualTag, d.path, d.actualTag,
			))
		} else {
			lines = append(lines, currentTagAdvice(d.actualTag, offerResend))
		}
		if len(d.movedAnchors) > 0 {
			lines = append(lines, fmt.Sprintf(
				"Lines moved since #%s: %s. The rows below use the current numbers; anchors at the old numbers now name other lines.",
				d.expectedTag, formatMoves(d.movedAnchors),
			))
		}
		if len(d.changedAnchors) > 0 {
			lines = append(lines, formatEstimates("Changed", d.expectedTag, d.changedAnchors))
		}
		if len(d.removedAnchors) > 0 {
			lines = append(lines, formatEstimates("Removed", d.expectedTag, d.removedAnchors))
		}
	} else {
		if d.expectedTag == "" {
			lines = append(lines, fmt.Sprintf("Edit rejected for %s: the header needs this file's current tag, #%s.", d.path, d.actualTag))
		} else {
			lines = append(lines, fmt.Sprintf("Edit rejected for %s: hash #%s is not from this session.", d.path, d.expectedTag))
		}
		for _, origin := range d.tagOriginPaths {
			lines = append(lines, fmt.Sprintf("Hash #%s was issued in this session for %s.", d.expectedTag, origin))
		}
		lines = append(lines, currentTagAdvice(d.actualTag, offerResend))
	}

	if len(contextRows) > 0 {
		lines = append(lines, "")
		lines = append(lines, contextRows...)
	}
	return strings.Join(lines, "\n"), displayLines
}

func currentTagAdvice(actualTag string, offerResend bool) string {
	if offerResend {
		return fmt.Sprintf(
			"The current file hashes to #%s. If the rows below are the ones you mean, resend the edit under #%s; otherwise re-read the file with `read` and copy its [path#tag] header verbatim.",
			actualTag, actualTag,
		)
	}
	return fmt.Sprintf("The current file hashes to #%s. Re-read the file with `read` and copy its [path#tag] header verbatim.", actualTag)
}

func tagFromOtherFileError(path, tag string, origins []string) *Error {
	return &Error{
		Kind: KindOtherFileTag,
		Msg: fmt.Sprintf(
			"Edit rejected for %s: hash #%s was issued in this session for %s (identical content shares a tag). Nothing was applied. To edit the file you read, put its path in the header; to edit %s, read it first.",
			path, tag, strings.Join(origins, ", "), path,
		),
	}
}

func formatEstimates(label, expectedTag string, anchors []linePair) string {
	authoredSet := make(map[int]bool)
	nearestSet := make(map[int]bool)
	var authored, nearest []int
	for _, a := range anchors {
		if !authoredSet[a.old] {
			authoredSet[a.old] = true
			authored = append(authored, a.old)
		}
		if !nearestSet[a.new] {
			nearestSet[a.new] = true
			nearest = append(nearest, a.new)
		}
	}
	sort.Ints(authored)
	sort.Ints(nearest)
	rowWord := "rows"
	if len(nearest) == 1 {
		rowWord = "row"
	}
	return fmt.Sprintf(
		"%s since #%s: line %s (nearest current %s %s). Check what now stands there before anchoring an edit on it.",
		label, expectedTag, formatLineRuns(authored), rowWord, formatLineRuns(nearest),
	)
}

func formatLineRuns(lines []int) string {
	if len(lines) == 0 {
		return ""
	}
	var parts []string
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && lines[j] == lines[j-1]+1 {
			j++
		}
		if lines[i] == lines[j-1] {
			parts = append(parts, strconv.Itoa(lines[i]))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", lines[i], lines[j-1]))
		}
		i = j
	}
	return strings.Join(parts, ", ")
}

func formatMoves(moves []linePair) string {
	sorted := append([]linePair(nil), moves...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].old != sorted[j].old {
			return sorted[i].old < sorted[j].old
		}
		return sorted[i].new < sorted[j].new
	})
	var parts []string
	for i := 0; i < len(sorted); {
		j := i + 1
		for j < len(sorted) && sorted[j].old == sorted[j-1].old+1 && sorted[j].new == sorted[j-1].new+1 {
			j++
		}
		if j-i == 1 {
			parts = append(parts, fmt.Sprintf("%d→%d", sorted[i].old, sorted[i].new))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d→%d-%d", sorted[i].old, sorted[j-1].old, sorted[i].new, sorted[j-1].new))
		}
		i = j
	}
	return strings.Join(parts, ", ")
}

func noChangeDiagnostic(path string) string {
	return fmt.Sprintf(
		"Edits to %s parsed and applied cleanly, but produced no change: your body row(s) are byte-identical to the file at the targeted lines. The bug is somewhere else — re-read the file before issuing another edit. Do NOT widen the payload or add lines; verify the anchor first.",
		path,
	)
}

func noChangeLoopDiagnostic(path string, count int) string {
	return fmt.Sprintf(
		"STOP. Edits to %s have been a byte-identical no-op %d times in a row — the patch body matches the file at the targeted lines and the soft hint did not break the cycle. Cease re-issuing this payload. Either the intended change is already on disk (move on), or your anchor is wrong (re-read the file with `read` to observe the current line numbers and tag, then author a different edit). This exact payload will keep being rejected until it changes.",
		path, count,
	)
}

func unseenLinesRevealMessage(path, currentTag string, unseen []int, fileLines []string, wide bool) (string, []int) {
	if wide {
		return fmt.Sprintf(
			"Edit rejected for %s: unseen line(s) %s exceed %d columns and cannot be safely revealed inline. Re-read those lines with `:raw` before editing.",
			path, formatLineRuns(unseen), seenLineRevealMaxColumns,
		), nil
	}
	limit := len(unseen)
	truncated := false
	if limit > seenLineRevealCap {
		limit = seenLineRevealCap
		truncated = true
	}
	shown := unseen[:limit]
	var b strings.Builder
	fmt.Fprintf(&b, "Edit rejected for %s: lines %s were not in what the last read displayed.", path, formatLineRuns(unseen))
	if truncated {
		fmt.Fprintf(&b, " Showing the first %d of %d unseen lines; re-read that range with `read` before retrying.\n\n", limit, len(unseen))
	} else if currentTag != "" {
		fmt.Fprintf(&b, " Here are those lines; verify them and resend your edit under [%s#%s]:\n\n", path, currentTag)
	} else {
		fmt.Fprintf(&b, " Here are those lines; verify them and resend your edit:\n\n")
	}
	for i, lineNo := range shown {
		text := ""
		if lineNo >= 1 && lineNo <= len(fileLines) {
			text = fileLines[lineNo-1]
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d:%s", lineNo, text)
	}
	if truncated {
		return b.String(), nil
	}
	return b.String(), shown
}
