package hashline

import (
	"sort"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
)

// Recovery warnings (matching upstream messages.rs).
const (
	WarnRecoveryLineRemap = "Recovered by remapping stale line anchors to unchanged current lines (file changed since the tagged read). Verify the diff matches your intent."
	WarnHeadTailDrift     = "Applied the `PUT <1:`/`PUT >$:` edit despite a stale snapshot tag (file changed since your read) — head/tail position is content-independent. Re-read if the drift was unexpected."
)

type unchangedRun struct {
	old   int
	new   int
	count int
}

// unchangedRuns returns ascending untouched runs from previous -> current and
// current's line count.
func unchangedRuns(previous, current string) ([]unchangedRun, int) {
	oldLines := splitLines(previous)
	currentLines := splitLines(current)
	matcher := difflib.NewMatcher(oldLines, currentLines)
	var runs []unchangedRun
	for _, op := range matcher.GetOpCodes() {
		if op.Tag != 'e' {
			continue
		}
		count := op.I2 - op.I1
		if count > 0 {
			runs = append(runs, unchangedRun{
				old:   op.I1 + 1,
				new:   op.J1 + 1,
				count: count,
			})
		}
	}
	return runs, len(currentLines)
}

func buildLineMap(previous, current string) map[int]int {
	runs, _ := unchangedRuns(previous, current)
	out := make(map[int]int)
	for _, run := range runs {
		for offset := range run.count {
			out[run.old+offset] = run.new + offset
		}
	}
	return out
}

type relocKind int

const (
	relocExact relocKind = iota
	relocChanged
	relocRemoved
)

type relocation struct {
	kind relocKind
	line int
}

// relocateLines maps line numbers authored against previous to their positions
// in current (Exact if untouched, Changed if rewritten in place, Removed if
// deleted and bracketed by an untouched neighbor).
func relocateLines(previous, current string, lines []int) []relocation {
	runs, lineCount := unchangedRuns(previous, current)
	out := make([]relocation, len(lines))
	for i, line := range lines {
		if line == 0 {
			out[i] = relocation{kind: relocExact, line: 0}
			continue
		}
		idx := sort.Search(len(runs), func(j int) bool {
			return runs[j].old+runs[j].count > line
		})
		if idx < len(runs) && runs[idx].old <= line {
			out[i] = relocation{kind: relocExact, line: runs[idx].new + (line - runs[idx].old)}
			continue
		}
		var above, below *unchangedRun
		if idx > 0 {
			above = &runs[idx-1]
		}
		if idx < len(runs) {
			below = &runs[idx]
		}
		var nearest *unchangedRun
		switch {
		case above != nil && below != nil:
			if line-(above.old+above.count-1) > below.old-line {
				nearest = below
			} else {
				nearest = above
			}
		case above != nil:
			nearest = above
		case below != nil:
			nearest = below
		default:
			out[i] = relocation{kind: relocChanged, line: line}
			continue
		}
		offset := nearest.new - nearest.old
		lo := 1
		if above != nil {
			lo = above.new + above.count
		}
		hi := lineCount
		if below != nil {
			hi = below.new - 1
		}
		removed := lo > hi
		if removed {
			lo, hi = hi, lo
		}
		est := line + offset
		if est < lo {
			est = lo
		}
		if est > hi {
			est = hi
		}
		maxLine := lineCount
		if maxLine < 1 {
			maxLine = 1
		}
		if est < 1 {
			est = 1
		}
		if est > maxLine {
			est = maxLine
		}
		if removed {
			out[i] = relocation{kind: relocRemoved, line: est}
		} else {
			out[i] = relocation{kind: relocChanged, line: est}
		}
	}
	return out
}

func sectionAnchors(ops []Op) []int {
	seen := make(map[int]bool)
	var out []int
	add := func(line int) {
		if line > 0 && !seen[line] {
			seen[line] = true
			out = append(out, line)
		}
	}
	for _, op := range ops {
		switch op.Kind {
		case OpPut, OpCut:
			if op.Append {
				continue
			}
			if op.Before || op.After || op.Block {
				add(op.Start)
				continue
			}
			end := op.End
			if end == 0 {
				end = op.Start
			}
			for line := op.Start; line <= end; line++ {
				add(line)
			}
		case OpRem, OpMove:
		}
	}
	sort.Ints(out)
	return out
}

// isHeadTailOnly reports whether every op in ops is a content-independent
// head (`PUT <1:`) or tail (`PUT >$:`) insertion.
func isHeadTailOnly(ops []Op) bool {
	if len(ops) == 0 {
		return false
	}
	for _, op := range ops {
		if op.Kind != OpPut || op.paste || op.Register != "" {
			return false
		}
		isHead := op.Before && op.Start == 1
		isTail := op.Append
		if !isHead && !isTail {
			return false
		}
	}
	return true
}

type anchorNeighbor struct {
	before int // 0 if none
	after  int // 0 if none
}

func computeAnchorNeighbors(anchors []int, lineCount int) map[int]anchorNeighbor {
	out := make(map[int]anchorNeighbor, len(anchors))
	for i := 0; i < len(anchors); {
		j := i + 1
		for j < len(anchors) && anchors[j] == anchors[j-1]+1 {
			j++
		}
		start, end := anchors[i], anchors[j-1]
		before := 0
		if start > 1 {
			before = start - 1
		}
		after := 0
		if end < lineCount {
			after = end + 1
		}
		for k := i; k < j; k++ {
			out[anchors[k]] = anchorNeighbor{before: before, after: after}
		}
		i = j
	}
	return out
}

// validateRecoveryContext matches upstream recovery.rs validate_context:
// unique lines require at least one untouched neighbor at the same offset;
// duplicated lines require every existing neighbor at the same offset.
func validateRecoveryContext(oldLines, currentLines []string, lineMap map[int]int, ops []Op) bool {
	anchors := sectionAnchors(ops)
	if len(anchors) == 0 {
		return false
	}
	oldCounts := lineCounts(oldLines)
	curCounts := lineCounts(currentLines)
	neighbors := computeAnchorNeighbors(anchors, len(oldLines))

	for _, line := range anchors {
		mapped, ok := lineMap[line]
		if !ok || line < 1 || line > len(oldLines) || mapped < 1 || mapped > len(currentLines) {
			return false
		}
		nb := neighbors[line]
		oldVal := oldLines[line-1]
		curVal := currentLines[mapped-1]
		if oldCounts[oldVal] == 1 && curCounts[curVal] == 1 {
			offset := mapped - line
			beforeOK := nb.before > 0 && lineMap[nb.before] == nb.before+offset
			afterOK := nb.after > 0 && lineMap[nb.after] == nb.after+offset
			if !beforeOK && !afterOK && (nb.before > 0 || nb.after > 0) {
				return false
			}
		} else {
			checked := false
			if nb.before > 0 {
				checked = true
				if m, exists := lineMap[nb.before]; !exists || m != mapped-(line-nb.before) {
					return false
				}
			}
			if nb.after > 0 {
				checked = true
				if m, exists := lineMap[nb.after]; !exists || m != mapped+(nb.after-line) {
					return false
				}
			}
			if !checked {
				return false
			}
		}
	}
	return true
}

type contextPair struct {
	kind   string
	opener string
}

func enclosingContext(lines []string, path, text string, line int) []contextPair {
	chain := nodeChain(path, text, line)
	if len(chain) == 0 {
		return nil
	}
	out := make([]contextPair, 0, len(chain))
	for _, span := range chain {
		if span.startLine < 1 || span.startLine > len(lines) {
			continue
		}
		out = append(out, contextPair{
			kind:   span.kind,
			opener: strings.TrimSpace(lines[span.startLine-1]),
		})
	}
	return out
}

func contextEqual(a, b []contextPair) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// contextPreserved checks that every remapped anchor still sits in the same
// enclosing syntax constructs (kind + trimmed opener text) it was authored in.
func contextPreserved(previous, current, path string, authored, remapped []Op) bool {
	if path == "" || languageFor(path) == nil {
		return true
	}
	prevLines := splitLines(previous)
	curLines := splitLines(current)
	type pair struct{ old, new int }
	checked := make(map[pair]bool)

	checkEdge := func(oldLine, newLine int) bool {
		if oldLine < 1 || newLine < 1 {
			return true
		}
		p := pair{oldLine, newLine}
		if checked[p] {
			return true
		}
		checked[p] = true
		return contextEqual(
			enclosingContext(prevLines, path, previous, oldLine),
			enclosingContext(curLines, path, current, newLine),
		)
	}

	for i := range authored {
		a, r := authored[i], remapped[i]
		if a.Kind != OpPut && a.Kind != OpCut {
			continue
		}
		if a.Append {
			continue
		}
		if !checkEdge(a.Start, r.Start) {
			return false
		}
		aEnd, rEnd := a.End, r.End
		if aEnd == 0 {
			aEnd = a.Start
		}
		if rEnd == 0 {
			rEnd = r.Start
		}
		if !a.Before && !a.After && !a.Block && aEnd != a.Start {
			if !checkEdge(aEnd, rEnd) {
				return false
			}
		}
	}
	return true
}

const (
	authoredLinesFloor  = 0.5
	authoredLinesMargin = 0.3
	keptShareMinChars   = 8
	keptShareBudget     = 1 << 23
)

func identifiesLine(line string) bool {
	return len([]rune(strings.TrimSpace(line))) >= keptShareMinChars
}

func keptShare(window, body []string, verbatim map[string]bool, budget *int) (float64, bool) {
	if len(window) == 0 {
		return 0, false
	}
	winChars := 0
	for _, l := range window {
		winChars += len([]rune(strings.TrimSpace(l)))
	}
	bodyChars := 0
	for _, b := range body {
		bodyChars += len([]rune(b))
	}
	cost := winChars * bodyChars
	if cost > *budget {
		return 0, false
	}
	*budget -= cost
	total := 0.0
	for _, raw := range window {
		line := strings.TrimSpace(raw)
		if !identifiesLine(line) {
			continue
		}
		if verbatim[line] {
			total += 1.0
			continue
		}
		best := 0.0
		for _, row := range body {
			if sim := lineSimilarity(line, row); sim > best {
				best = sim
			}
		}
		total += best
	}
	return total / float64(len(window)), true
}

// aimedAtAuthoredLines detects when the model paired an old tag with line
// numbers taken from an untagged view of the current file: the replacement body
// keeps much more of the current lines at the authored numbers than at the
// remapped target lines.
func aimedAtAuthoredLines(current string, authored []Op, offset int) bool {
	if offset == 0 {
		return false
	}
	lines := splitLines(current)
	window := func(start, end, shift int) []string {
		out := make([]string, 0, end-start+1)
		for l := start; l <= end; l++ {
			idx := l + shift - 1
			if idx >= 0 && idx < len(lines) {
				out = append(out, lines[idx])
			} else {
				out = append(out, "")
			}
		}
		return out
	}

	budget := keptShareBudget
	for _, op := range authored {
		if op.Kind != OpPut || op.paste || op.Register != "" || op.Before || op.After || op.Append || op.Block {
			continue
		}
		var body []string
		verbatim := make(map[string]bool)
		for _, row := range op.Body {
			if trimmed := strings.TrimSpace(row); trimmed != "" {
				body = append(body, trimmed)
				verbatim[trimmed] = true
			}
		}
		if len(body) == 0 {
			continue
		}
		end := op.End
		if end == 0 {
			end = op.Start
		}
		target := window(op.Start, end, offset)
		hasIdent := false
		for _, l := range target {
			if identifiesLine(l) {
				hasIdent = true
				break
			}
		}
		if !hasIdent {
			continue
		}
		kept, ok := keptShare(window(op.Start, end, 0), body, verbatim, &budget)
		if !ok {
			return false
		}
		if kept < authoredLinesFloor {
			continue
		}
		targetKept, ok := keptShare(target, body, verbatim, &budget)
		if !ok {
			return false
		}
		if kept > targetKept+authoredLinesMargin {
			return true
		}
	}
	return false
}

// lineSimilarity computes 1 - normalized Levenshtein distance between two strings.
func lineSimilarity(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	maxLen := len(ra)
	if len(rb) > maxLen {
		maxLen = len(rb)
	}
	if maxLen == 0 {
		return 1.0
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return 1.0 - float64(prev[len(rb)])/float64(maxLen)
}
