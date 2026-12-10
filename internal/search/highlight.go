package search

import (
	"sort"
	"strings"
	"unicode"
)

type runeSpan struct {
	start int
	end   int
}

// HighlightText returns structured highlight segments covering the full text
// (typically used for session titles).
func HighlightText(text, query string) []HighlightSegment {
	if text == "" {
		return []HighlightSegment{}
	}
	runes := []rune(text)
	spans := findMatchSpans(runes, query)
	if len(spans) == 0 {
		return []HighlightSegment{{Text: text, Match: false}}
	}
	return buildSegments(runes, spans, 0, len(runes), false, false)
}

// BuildSnippet picks the highest-density matching window of text (up to
// maxRunes runes) and returns structured highlight segments with ellipsis when
// trimmed.
func BuildSnippet(text, query string, maxRunes int) []HighlightSegment {
	if maxRunes <= 0 {
		maxRunes = 180
	}
	collapsed := collapseSnippetWhitespace(text)
	if collapsed == "" {
		return []HighlightSegment{}
	}
	runes := []rune(collapsed)
	spans := findMatchSpans(runes, query)

	if len(spans) == 0 {
		if len(runes) <= maxRunes {
			return []HighlightSegment{{Text: collapsed, Match: false}}
		}
		return []HighlightSegment{{Text: string(runes[:maxRunes]) + "…", Match: false}}
	}

	// Choose the best window start: maximise number of matched runes inside
	// [winStart, winStart+maxRunes), preferring earlier windows on ties.
	bestStart := 0
	bestScore := -1
	leadContext := maxRunes / 3
	if leadContext > 56 {
		leadContext = 56
	}
	for i, sp := range spans {
		winStart := sp.start - leadContext
		if winStart < 0 {
			winStart = 0
		}
		winEnd := winStart + maxRunes
		if winEnd > len(runes) {
			winEnd = len(runes)
			winStart = max(0, winEnd-maxRunes)
		}
		score := 0
		for j := i; j < len(spans); j++ {
			if spans[j].start >= winEnd {
				break
			}
			overlapStart := max(spans[j].start, winStart)
			overlapEnd := min(spans[j].end, winEnd)
			if overlapEnd > overlapStart {
				score += overlapEnd - overlapStart
			}
		}
		if score > bestScore {
			bestScore = score
			bestStart = winStart
		}
	}

	winEnd := min(len(runes), bestStart+maxRunes)
	prefixEllipsis := bestStart > 0
	suffixEllipsis := winEnd < len(runes)
	return buildSegments(runes, spans, bestStart, winEnd, prefixEllipsis, suffixEllipsis)
}

func collapseSnippetWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// extractQueryTerms extracts search terms suitable for client-facing highlight
// matching: full whitespace-delimited phrases plus sub-tokens and CJK bigrams
// so both exact phrases and partial CJK matches highlight cleanly.
func extractQueryTerms(query string) [][]rune {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	seen := make(map[string]struct{})
	out := make([][]rune, 0, 8)
	add := func(term string) {
		lower := strings.ToLower(strings.TrimSpace(term))
		if lower == "" {
			return
		}
		if _, ok := seen[lower]; ok {
			return
		}
		seen[lower] = struct{}{}
		out = append(out, []rune(lower))
	}

	fields := strings.Fields(q)
	for _, f := range fields {
		add(f)
		// Also split punctuation-joined identifiers (e.g., "session.message.list")
		// and CJK vs Latin runs so highlights still land even if punctuation differs.
		parts := splitHighlightSubtokens(f)
		for _, p := range parts {
			add(p)
			// For longer CJK chunks (3+ chars), also add bigrams as fallback so
			// partial matches still show why a document ranked.
			pr := []rune(p)
			if len(pr) >= 3 && isAllCJK(pr) {
				for i := 0; i+1 < len(pr); i++ {
					add(string(pr[i : i+2]))
				}
			}
		}
	}

	// Prefer longer terms first so full phrase matches take precedence over bigrams.
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return string(out[i]) < string(out[j])
	})
	return out
}

func splitHighlightSubtokens(s string) []string {
	var out []string
	var cur []rune
	curKind := 0 // 1 = CJK, 2 = alnum
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = cur[:0]
		}
		curKind = 0
	}
	for _, r := range s {
		kind := 0
		switch {
		case isCJKRune(r):
			kind = 1
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			kind = 2
		default:
			flush()
			continue
		}
		if curKind != 0 && curKind != kind {
			flush()
		}
		curKind = kind
		cur = append(cur, r)
	}
	flush()
	return out
}

func isCJKRune(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

func isAllCJK(rs []rune) bool {
	for _, r := range rs {
		if !isCJKRune(r) {
			return false
		}
	}
	return len(rs) > 0
}

func findMatchSpans(runes []rune, query string) []runeSpan {
	terms := extractQueryTerms(query)
	if len(terms) == 0 || len(runes) == 0 {
		return nil
	}

	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}

	var spans []runeSpan
	// First try primary terms (the whitespace-separated words / subtokens) before
	// falling back to CJK bigrams, so exact phrase matches aren't cluttered by
	// stray 2-char sub-matches elsewhere if the whole term matches.
	primary := extractPrimaryTerms(query)
	for _, term := range primary {
		spans = append(spans, findExactRuneMatches(lower, term)...)
	}
	if len(spans) == 0 {
		for _, term := range terms {
			spans = append(spans, findExactRuneMatches(lower, term)...)
		}
	}
	if len(spans) == 0 {
		return nil
	}
	return mergeSpans(spans)
}

func extractPrimaryTerms(query string) [][]rune {
	seen := make(map[string]struct{})
	var out [][]rune
	for _, f := range strings.Fields(strings.TrimSpace(query)) {
		lf := strings.ToLower(f)
		if _, ok := seen[lf]; !ok {
			seen[lf] = struct{}{}
			out = append(out, []rune(lf))
		}
		for _, sub := range splitHighlightSubtokens(f) {
			ls := strings.ToLower(sub)
			if len([]rune(ls)) < 2 && !isCJKRune([]rune(ls)[0]) {
				continue
			}
			if _, ok := seen[ls]; !ok {
				seen[ls] = struct{}{}
				out = append(out, []rune(ls))
			}
		}
	}
	return out
}

func findExactRuneMatches(haystack, needle []rune) []runeSpan {
	n := len(needle)
	if n == 0 || n > len(haystack) {
		return nil
	}
	var out []runeSpan
	for i := 0; i <= len(haystack)-n; i++ {
		match := true
		for j := 0; j < n; j++ {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			out = append(out, runeSpan{start: i, end: i + n})
			i += n - 1
		}
	}
	return out
}

func mergeSpans(spans []runeSpan) []runeSpan {
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end > spans[j].end
	})
	merged := make([]runeSpan, 0, len(spans))
	for _, sp := range spans {
		if len(merged) == 0 || sp.start > merged[len(merged)-1].end {
			merged = append(merged, sp)
		} else if sp.end > merged[len(merged)-1].end {
			merged[len(merged)-1].end = sp.end
		}
	}
	return merged
}

func buildSegments(runes []rune, spans []runeSpan, winStart, winEnd int, prefixEllipsis, suffixEllipsis bool) []HighlightSegment {
	segs := make([]HighlightSegment, 0, 8)
	appendSeg := func(text string, matched bool) {
		if text == "" {
			return
		}
		if len(segs) > 0 && segs[len(segs)-1].Match == matched {
			segs[len(segs)-1].Text += text
			return
		}
		segs = append(segs, HighlightSegment{Text: text, Match: matched})
	}

	if prefixEllipsis {
		appendSeg("…", false)
	}
	cursor := winStart
	for _, sp := range spans {
		if sp.end <= winStart {
			continue
		}
		if sp.start >= winEnd {
			break
		}
		s := max(sp.start, winStart)
		e := min(sp.end, winEnd)
		if s > cursor {
			appendSeg(string(runes[cursor:s]), false)
		}
		if e > s {
			appendSeg(string(runes[s:e]), true)
		}
		cursor = e
	}
	if cursor < winEnd {
		appendSeg(string(runes[cursor:winEnd]), false)
	}
	if suffixEllipsis {
		appendSeg("…", false)
	}
	return segs
}
