package hashline

import (
	"fmt"
	"strings"
)

// ErrorKind classifies a failure, so a caller can react without reading prose.
// The set is the reference implementation's, minus the ones only its streaming
// preview needs.
type ErrorKind string

const (
	KindMissingTag    ErrorKind = "missing_tag"
	KindUnknownTag    ErrorKind = "unknown_tag"
	KindOtherFileTag  ErrorKind = "other_file_tag"
	KindStaleTag      ErrorKind = "stale_tag"
	KindUnseenLines   ErrorKind = "unseen_lines"
	KindOutOfRange    ErrorKind = "out_of_range"
	KindOverlap       ErrorKind = "ambiguous_boundary"
	KindNoChange      ErrorKind = "no_change"
	KindNotFound      ErrorKind = "file_not_found"
	KindBadRegister   ErrorKind = "bad_register"
	KindBlockUnusable ErrorKind = "block_unusable"
)

// Error is a refused patch.
type Error struct {
	Kind ErrorKind
	Msg  string
	// Current is the path's live tag when a mismatch is the reason, so the reply
	// can hand it back and the model can retry without a re-read.
	Current string
}

func (e *Error) Error() string { return e.Msg }

func fail(kind ErrorKind, format string, args ...any) *Error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

// FileResult is what one section did.
type FileResult struct {
	Path     string
	OldTag   string
	NewTag   string
	Old      string
	New      string
	Deleted  bool
	Moved    string
	Warnings []string
}

// Apply runs a whole patch.
//
// Every section is resolved before the first write, so a syntax, anchor or
// no-op failure refuses the batch rather than leaving half of it applied. The
// caller does the writing, which keeps this package free of the filesystem and
// testable without one.
func (s *Store) Apply(patch Patch, read func(path string) (string, error)) ([]FileResult, error) {
	return s.ApplyWithCommit(patch, read, func(FileResult) (string, error) { return "", nil })
}

// ApplyWithCommit validates the entire patch, then commits and records each
// file in order. On a write failure, only the successful prefix is recorded.
//
// commit performs the write and returns the text that actually reached the file
// when it differs from FileResult.New (a formatter rewriting what was written),
// so the store records the revision a later read will see. It runs with this
// store's write lock held and must never call back into the store: returning
// the final text is how a commit reports a rewritten file.
func (s *Store) ApplyWithCommit(patch Patch, read func(path string) (string, error), commit func(FileResult) (string, error)) ([]FileResult, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	seen := make(map[string]struct{}, len(patch.Sections))
	for _, section := range patch.Sections {
		if _, ok := seen[section.Path]; ok {
			return nil, fail(KindOverlap, "%s: multiple sections target the same path", section.Path)
		}
		seen[section.Path] = struct{}{}
	}

	working := s.clone()
	results := make([]FileResult, 0, len(patch.Sections))
	clipboards := make([]map[string][]string, 0, len(patch.Sections))
	var firstNoop *noopPending
	for _, section := range patch.Sections {
		result, noop, err := working.applySection(section, read, s)
		if err != nil {
			return nil, err
		}
		if noop != nil && firstNoop == nil {
			firstNoop = noop
		}
		results = append(results, result)
		clipboards = append(clipboards, working.copyRegisters())
	}
	if firstNoop != nil {
		count := s.recordNoop(firstNoop.path, firstNoop.sig)
		if count >= 3 {
			return nil, fail(KindNoChange, "%s", noChangeLoopDiagnostic(firstNoop.path, count))
		}
		return nil, fail(KindNoChange, "%s", noChangeDiagnostic(firstNoop.path))
	}
	// The callback runs with writeMu held; marking its goroutine lets a callback
	// that reaches back into the store fail loudly instead of waiting for itself.
	owner := goroutineID()
	s.commitOwner.Store(owner)
	defer s.commitOwner.Store(0)

	for i, result := range results {
		final, err := commit(result)
		if err != nil {
			return results[:i], err
		}
		// Record what actually landed on disk, not what the patch computed: the
		// tag the reply carries has to resolve a follow-up read of the same file.
		if final != "" && final != result.New {
			result.New = final
			result.NewTag = Tag(final)
			results[i] = result
		}
		s.recordCommitted(result, clipboards[i])
	}
	return results, nil
}

func (s *Store) clone() *Store {
	s.mu.Lock()
	defer s.mu.Unlock()

	copyStore := NewStore()
	copyStore.order = append(copyStore.order, s.order...)
	for path, versions := range s.paths {
		copyStore.paths[path] = append([]version(nil), versions...)
		for i := range copyStore.paths[path] {
			copyStore.paths[path][i].seen = cloneSpans(copyStore.paths[path][i].seen)
		}
	}
	for path, tags := range s.issued {
		cloned := make(map[string]bool, len(tags))
		for tag, ok := range tags {
			cloned[tag] = ok
		}
		copyStore.issued[path] = cloned
	}
	for name, lines := range s.registers {
		copyStore.registers[name] = append([]string(nil), lines...)
	}
	return copyStore
}

func (s *Store) copyRegisters() map[string][]string {
	registers := make(map[string][]string, len(s.registers))
	for name, lines := range s.registers {
		// Capture replaces the slice rather than mutating it.
		registers[name] = lines
	}
	return registers
}

func (s *Store) recordCommitted(result FileResult, registers map[string][]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if result.Deleted {
		delete(s.paths, result.Path)
		for i, path := range s.order {
			if path == result.Path {
				s.order = append(s.order[:i], s.order[i+1:]...)
				break
			}
		}
	}
	path := result.Path
	if result.Moved != "" {
		path = result.Moved
	}
	if !result.Deleted || result.Moved != "" {
		s.recordTagLocked(path, result.NewTag, result.New, nil)
	}
	for existing := range s.noopCounts {
		if strings.HasPrefix(existing, result.Path+"\x00") {
			delete(s.noopCounts, existing)
		}
	}
	s.registers = registers
}

type noopPending struct {
	path string
	sig  string
}

// applySection resolves one file's operations.
func (s *Store) applySection(section Section, read func(string) (string, error), parent *Store) (FileResult, *noopPending, error) {
	text, err := read(section.Path)
	if err != nil {
		return FileResult{}, nil, fail(KindNotFound, "%s: %v", section.Path, err)
	}
	actualTag := Tag(text)
	fileLines := splitLines(text)

	if section.Tag == "" {
		return FileResult{}, nil, s.buildMismatchError(parent, section, text, actualTag, fileLines, "", false)
	}

	snapshot, recorded, ok := s.Lookup(section.Path, section.Tag)
	if !ok {
		origins := parent.TagOriginPaths(section.Path, section.Tag)
		if len(origins) > 0 && actualTag == section.Tag {
			return FileResult{}, nil, tagFromOtherFileError(section.Path, section.Tag, origins)
		}
		hashRecognized := len(origins) == 0 && parent.IssuedTag(section.Path, section.Tag)
		return FileResult{}, nil, s.buildMismatchError(parent, section, text, actualTag, fileLines, "", hashRecognized)
	}

	var warnings []string
	remappedOffset := 0
	// A stale tag can be recovered when the edit's complete anchor span survives
	// unchanged with matching context and uniform offset, or for content-independent
	// head/tail insertions (`PUT <1:` / `PUT >$:`).
	if recorded != text {
		if isHeadTailOnly(section.Ops) {
			warnings = append(warnings, WarnHeadTailDrift)
		} else {
			remapped, mappedSnapshot, offset, recovered := remapSection(section, recorded, text, snapshot)
			if !recovered {
				return FileResult{}, nil, s.buildMismatchError(parent, section, text, actualTag, fileLines, recorded, true)
			}
			section = remapped
			snapshot = mappedSnapshot
			remappedOffset = offset
			warnings = append(warnings, WarnRecoveryLineRemap)
		}
	}

	spans, err := s.resolve(section, fileLines, snapshot, text, parent)
	if err != nil {
		return FileResult{}, nil, err
	}

	out := text
	if len(spans) > 0 {
		out = splice(fileLines, spans, strings.HasSuffix(text, "\n"))
	}

	// Refuse a shifted recovery that breaks syntax in a file that parsed cleanly.
	if remappedOffset != 0 && parsesCleanly(section.Path, text) && !parsesCleanly(section.Path, out) {
		return FileResult{}, nil, s.buildMismatchError(parent, section, text, actualTag, fileLines, recorded, true)
	}

	result := FileResult{
		Path:     section.Path,
		OldTag:   section.Tag,
		Old:      text,
		New:      out,
		Warnings: warnings,
	}

	// A move is a write plus a delete; a remove is just the delete. Both are
	// recorded as an empty revision so a later paste against the old path is
	// refused rather than silently reading the vanished file.
	for _, op := range section.Ops {
		switch op.Kind {
		case OpRem:
			result.Deleted = true
			result.New = ""
		case OpMove:
			result.Deleted = true
			result.Moved = op.Dest
		case OpPut, OpCut:
		}
	}

	if !result.Deleted && out == text && len(section.Ops) > 0 {
		// Defer recording the no-op until the whole batch validates so an error
		// in another section never increments the no-op counter.
		return result, &noopPending{path: section.Path, sig: sectionSignature(section)}, nil
	}

	result.NewTag = Tag(result.New)
	return result, nil, nil
}

func (s *Store) buildMismatchError(
	parent *Store,
	section Section,
	currentText, actualTag string,
	fileLines []string,
	previousText string,
	hashRecognized bool,
) *Error {
	authoredAnchors := sectionAnchors(section.Ops)
	var (
		anchorLines    []int
		movedAnchors   []linePair
		changedAnchors []linePair
		removedAnchors []linePair
	)
	if previousText != "" {
		relocs := relocateLines(previousText, currentText, authoredAnchors)
		for i, authored := range authoredAnchors {
			reloc := relocs[i]
			switch reloc.kind {
			case relocExact:
				anchorLines = append(anchorLines, reloc.line)
				if reloc.line != authored {
					movedAnchors = append(movedAnchors, linePair{old: authored, new: reloc.line})
				}
			case relocChanged:
				changedAnchors = append(changedAnchors, linePair{old: authored, new: reloc.line})
			case relocRemoved:
				removedAnchors = append(removedAnchors, linePair{old: authored, new: reloc.line})
			}
		}
	} else {
		anchorLines = authoredAnchors
	}

	var origins []string
	if section.Tag != "" && !hashRecognized {
		origins = parent.TagOriginPaths(section.Path, section.Tag)
	}

	details := mismatchDetails{
		path:             section.Path,
		expectedTag:      section.Tag,
		actualTag:        actualTag,
		fileLines:        fileLines,
		anchorLines:      anchorLines,
		movedAnchors:     movedAnchors,
		changedAnchors:   changedAnchors,
		removedAnchors:   removedAnchors,
		hashRecognized:   hashRecognized,
		anchorsRelocated: previousText != "",
		tagOriginPaths:   origins,
	}
	msg, displayedLines := formatMismatchMessage(details)

	// Record reply provenance so the model can retry under #actualTag for the
	// displayed rows without re-reading — except when the tag belongs to another
	// file (wrong-tree write guard).
	if len(origins) == 0 {
		parent.RecordReplyProvenance(section.Path, actualTag, currentText, displayedLines)
	}

	kind := KindUnknownTag
	switch {
	case hashRecognized:
		kind = KindStaleTag
	case section.Tag == "":
		kind = KindMissingTag
	case len(origins) > 0:
		kind = KindOtherFileTag
	}
	return &Error{Kind: kind, Msg: msg, Current: actualTag}
}

func sectionSignature(section Section) string {
	var b strings.Builder
	b.WriteString(section.Tag)
	for _, op := range section.Ops {
		fmt.Fprintf(&b, "|%d:%d:%d:%t:%t:%t:%t:%s:%s:", op.Kind, op.Start, op.End, op.Block, op.Before, op.After, op.Append, op.Register, op.Dest)
		b.WriteString(strings.Join(op.Body, "\n"))
	}
	return b.String()
}

// remapSection maps authored line numbers through unchanged rows with neighbor
// validation, enclosing syntax-context preservation, and authored-line aim
// protection. Stale file ops (REM/MV) and broadened seen spans are refused.
func remapSection(section Section, oldText, currentText string, snapshot Snapshot) (Section, Snapshot, int, bool) {
	oldLines, currentLines := splitLines(oldText), splitLines(currentText)
	lineMap := buildLineMap(oldText, currentText)
	if !validateRecoveryContext(oldLines, currentLines, lineMap, section.Ops) {
		return Section{}, Snapshot{}, 0, false
	}

	delta := 0
	deltaSet := false
	mapLine := func(line int) (int, bool) {
		mapped, ok := lineMap[line]
		if !ok {
			return 0, false
		}
		shift := mapped - line
		if deltaSet && shift != delta {
			return 0, false
		}
		delta, deltaSet = shift, true
		return mapped, true
	}

	copySection := section
	copySection.Ops = append([]Op(nil), section.Ops...)
	for i := range copySection.Ops {
		op := &copySection.Ops[i]
		switch op.Kind {
		case OpPut, OpCut:
			if op.Append {
				continue
			}
			if op.Before || op.After || op.Block {
				mapped, ok := mapLine(op.Start)
				if !ok {
					return Section{}, Snapshot{}, 0, false
				}
				op.Start = mapped
				continue
			}
			end := op.End
			if end == 0 {
				end = op.Start
			}
			first, ok := mapLine(op.Start)
			if !ok {
				return Section{}, Snapshot{}, 0, false
			}
			last := first
			for line := op.Start + 1; line <= end; line++ {
				mapped, ok := mapLine(line)
				if !ok || mapped != first+(line-op.Start) {
					return Section{}, Snapshot{}, 0, false
				}
				last = mapped
			}
			op.Start, op.End = first, last
		case OpRem, OpMove:
			return Section{}, Snapshot{}, 0, false
		}
	}

	if !deltaSet {
		return Section{}, Snapshot{}, 0, false
	}

	if !contextPreserved(oldText, currentText, section.Path, section.Ops, copySection.Ops) {
		return Section{}, Snapshot{}, 0, false
	}
	if delta != 0 && aimedAtAuthoredLines(currentText, section.Ops, delta) {
		return Section{}, Snapshot{}, 0, false
	}

	seen := make([]Span, 0, len(snapshot.Seen))
	for _, sp := range snapshot.Seen {
		start, ok := lineMap[sp.Start]
		if !ok {
			return Section{}, Snapshot{}, 0, false
		}
		end, ok := lineMap[sp.End]
		if !ok {
			return Section{}, Snapshot{}, 0, false
		}
		if end-start != sp.End-sp.Start {
			return Section{}, Snapshot{}, 0, false
		}
		seen = append(seen, Span{Start: start, End: end})
	}
	return copySection, Snapshot{Tag: snapshot.Tag, Seen: seen, Restricted: snapshot.Restricted}, delta, true
}

func lineCounts(lines []string) map[string]int {
	counts := make(map[string]int, len(lines))
	for _, line := range lines {
		counts[line]++
	}
	return counts
}

// span is one replacement: inclusive original lines start..end become lines.
// An insertion carries start == end+1.
type span struct {
	start int
	end   int
	lines []string
}

// resolve turns a section's operations into non-overlapping spans.
func (s *Store) resolve(section Section, lines []string, snapshot Snapshot, fullText string, parent *Store) ([]span, error) {
	total := len(lines)
	var spans []span

	for _, op := range section.Ops {
		switch op.Kind {
		case OpRem, OpMove:
			continue
		case OpCut:
			first, last, err := s.bounds(section.Path, lines, op)
			if err != nil {
				return nil, err
			}
			if err := s.checkSeen(section.Path, snapshot, first, last, lines, fullText, parent); err != nil {
				return nil, err
			}
			name := op.Register
			s.Capture(name, append([]string(nil), lines[first-1:last]...))
			spans = append(spans, span{start: first, end: last})
		case OpPut:
			body := op.Body
			if op.paste || op.Register != "" {
				pasted, ok := s.Paste(op.Register)
				if !ok {
					return nil, fail(KindBadRegister, "%s: no register named %q", section.Path, op.Register)
				}
				body = pasted
			}
			switch {
			case op.Append:
				spans = append(spans, span{start: total + 1, end: total, lines: body})
			case op.Before || op.After:
				anchor := op.Start
				if anchor > total {
					return nil, fail(KindOutOfRange, "%s: line %d is past the end (%d lines)", section.Path, anchor, total)
				}
				if err := s.checkSeen(section.Path, snapshot, anchor, anchor, lines, fullText, parent); err != nil {
					return nil, err
				}
				at := anchor - 1
				if op.After {
					at = anchor
					if op.Block {
						_, end, err := s.bounds(section.Path, lines, op)
						if err != nil {
							return nil, err
						}
						at = end
					}
				}
				spans = append(spans, span{start: at + 1, end: at, lines: body})
			default:
				first, last, err := s.bounds(section.Path, lines, op)
				if err != nil {
					return nil, err
				}
				if err := s.checkSeen(section.Path, snapshot, first, last, lines, fullText, parent); err != nil {
					return nil, err
				}
				spans = append(spans, span{start: first, end: last, lines: body})
			}
		}
	}

	return orderSpans(spans, section.Path)
}

// bounds resolves an operation's line range, following a block anchor when the
// locator carried one.
func (s *Store) bounds(path string, lines []string, op Op) (int, int, error) {
	total := len(lines)
	if op.Start < 1 || op.Start > total {
		return 0, 0, fail(KindOutOfRange, "%s: line %d is outside the file (%d lines)", path, op.Start, total)
	}

	if !op.Block {
		last := op.End
		if last == 0 {
			last = op.Start
		}
		if last > total {
			return 0, 0, fail(KindOutOfRange, "%s: line %d is outside the file (%d lines)", path, last, total)
		}
		return op.Start, last, nil
	}

	end, ok := BlockEnd(path, strings.Join(lines, "\n"), op.Start)
	if !ok {
		return 0, 0, fail(KindBlockUnusable,
			"%s: line %d is not the opener of a multi-line block; use an explicit range instead", path, op.Start)
	}
	if end > total {
		end = total
	}
	return op.Start, end, nil
}

// checkSeen refuses an edit to a line the model was never shown, revealing up
// to seenLineRevealCap lines inline (and marking them seen when untruncated)
// or asking for `:raw` when a line exceeds seenLineRevealMaxColumns.
func (s *Store) checkSeen(path string, snapshot Snapshot, first, last int, fileLines []string, fullText string, parent *Store) error {
	if s.Covers(snapshot, first, last) {
		return nil
	}
	var unseen []int
	wide := false
	for line := first; line <= last; line++ {
		if s.Covers(snapshot, line, line) {
			continue
		}
		unseen = append(unseen, line)
		if line >= 1 && line <= len(fileLines) && len([]rune(fileLines[line-1])) > seenLineRevealMaxColumns {
			wide = true
		}
	}
	actualTag := Tag(fullText)
	reportTag := ""
	if actualTag != snapshot.Tag {
		reportTag = actualTag
	}
	msg, revealed := unseenLinesRevealMessage(path, reportTag, unseen, fileLines, wide)
	if len(revealed) > 0 && parent != nil {
		// Always bind revealed current-text line numbers to the current text's tag,
		// never to a stale snapshot tag whose stored text has different line numbers.
		parent.RecordReplyProvenance(path, actualTag, fullText, revealed)
	}
	refused := fail(KindUnseenLines, "%s", msg)
	if reportTag != "" {
		refused.Current = actualTag
	}
	return refused
}

// orderSpans sorts spans and refuses overlapping ones.
//
// Overlap is refused rather than merged because the model's own line numbers
// are then ambiguous, and a silent merge is the kind of bug that only shows up
// in the diff.
func orderSpans(spans []span, path string) ([]span, error) {
	if len(spans) < 2 {
		return spans, nil
	}
	// Insertion sort: a section holds a handful of operations at most.
	// Tie-break on end ascending so a gap insertion (end == start-1) precedes a
	// replacement starting on the same line regardless of op order in the patch.
	for i := 1; i < len(spans); i++ {
		for j := i; j > 0 && (spans[j].start < spans[j-1].start || (spans[j].start == spans[j-1].start && spans[j].end < spans[j-1].end)); j-- {
			spans[j], spans[j-1] = spans[j-1], spans[j]
		}
	}
	for i := 1; i < len(spans); i++ {
		if spans[i].start <= spans[i-1].end {
			return nil, fail(KindOverlap, "%s: spans %d..%d and %d..%d overlap",
				path, spans[i-1].start, spans[i-1].end, spans[i].start, spans[i].end)
		}
	}
	return spans, nil
}

// splice applies spans to lines, bottom-up so the earlier numbers stay valid.
func splice(lines []string, spans []span, trailingNewline bool) string {
	out := append([]string(nil), lines...)
	for i := len(spans) - 1; i >= 0; i-- {
		sp := spans[i]
		head := out[:sp.start-1]
		tail := out[min(sp.end, len(out)):]
		next := make([]string, 0, len(head)+len(sp.lines)+len(tail))
		next = append(next, head...)
		next = append(next, sp.lines...)
		next = append(next, tail...)
		out = next
	}
	return joinLines(out, trailingNewline)
}

// splitLines splits without inventing a trailing empty line, so line numbers
// match what a read displayed.
func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// joinLines re-joins, keeping a trailing newline only when the original had one.
func joinLines(lines []string, trailingNewline bool) string {
	if len(lines) == 0 {
		return ""
	}
	out := strings.Join(lines, "\n")
	if trailingNewline {
		out += "\n"
	}
	return out
}
