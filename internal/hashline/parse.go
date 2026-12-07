package hashline

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// The wire language. A patch is one or more sections, each naming a path and
// the revision it was authored against:
//
//	*** Begin Patch
//	[src/a.go#1A2B]
//	PUT 4.=4:
//	+new line
//	CUT 9.=9
//	*** End Patch
//
// The envelope is optional; the reference implementation accepts a bare body of
// sections too, and so does this.

const maxExpandedRangeLines = 100_000

// Model-facing parser warnings (matching upstream messages.rs).
const (
	WarnBareBodyAutoPiped    = "Auto-prefixed bare body row(s) with `+`. Body rows must be `+TEXT` literal lines."
	WarnMinusBulletAutoPiped = "Auto-prefixed bare `- ` bullet row(s) as literal content. `-` rows never remove lines — the range does that; always prefix literal body rows with `+`: `+- item`."
	WarnDiffOldRowsIgnored   = "Ignored unified-diff `-old` row(s); the range already removes old content, so only `+new` rows were kept."
	WarnEmptyPutAutoCut      = "Interpreted an empty `PUT` body as deletion. Use `CUT N.=M` or `CUT N*` for bodyless deletes."
	WarnCutColonIgnored      = "Ignored a trailing `:` on bodyless `CUT`. Prefer `CUT N.=M` / `CUT N*` without a colon."
	WarnSnapshotRowsAutoPut  = "Recovered top-level `N:TEXT` snapshot row(s) as single-line `PUT N.=N:` replacements. Use explicit `PUT` headers for reliable edits."
	WarnBareRangeAutoPut     = "Recovered a bare `N.=M:` header as `PUT N.=M:`. Prefix replacement ranges with `PUT`."
	WarnReadMetadataIgnored  = "Ignored copied read-output elision row(s). Re-read elided ranges before editing them."
)

const (
	msgMinusRowRejected   = "`-` rows are not valid; the range already names the lines being changed. For Markdown bullets or other literal `-` lines, prefix the literal row with `+`: `+- item`."
	msgEmptyInsert        = "`PUT <N:` / `PUT >N:` promises body rows and got none. Write `+TEXT` rows, or drop the `:` to paste a register (`PUT >N` = anonymous, `PUT >N @name` = named)."
	msgCutTakesNoBody     = "`CUT` takes no body rows."
	msgRegisterPutNoBody  = "register `PUT` takes no body rows."
	msgColonlessPutNoBody = "`PUT` without `:` is clipboard-backed and takes no body rows. Add `:` to write literal `+TEXT` rows."
	msgColonOnRegisterPut = "register `PUT` never takes `:`."
	msgColonlessSpanPut   = "Colonless `PUT` is clipboard-backed, and span targets need a named register (`PUT 5.=9 @name`); the anonymous register pastes only at gaps (`PUT >40`). To write literal content, add `:` and `+TEXT` body rows."
	msgFileOpTakesNoBody  = "`REM` / `MV` takes no body rows."
)

// OpKind is what one operation does.
type OpKind int

const (
	// OpPut writes body lines at a locator.
	OpPut OpKind = iota
	// OpCut removes the located lines and captures them.
	OpCut
	// OpRem deletes the whole file.
	OpRem
	// OpMove writes the edited file to Dest and deletes the source.
	OpMove
)

// Op is one operation inside a section.
type Op struct {
	Kind OpKind

	// Start and End are 1-based inclusive line numbers of the original
	// revision. A range op carries both; a block op carries only Start and sets
	// Block; a gap op carries only Start and sets Before or After.
	Start int
	End   int
	// Block anchors on the syntax block whose opener is Start.
	Block bool
	// Before and After place a body or paste into the gap beside Start.
	Before bool
	After  bool
	// Append is `>$`: the end of the file.
	Append bool
	// Body is the final content, already stripped of its `+` prefix.
	Body []string
	// Register names a capture or a paste source.
	Register          string
	paste             bool
	recoveredSnapshot bool
	hasColon          bool
	emptyPutDelete    bool
	lineNo            int
	// Dest is OpMove's destination.
	Dest string
}

// Section is one file's operations, authored against one revision.
type Section struct {
	Path string
	Tag  string
	Ops  []Op
}

// Patch is a whole payload.
type Patch struct {
	Sections []Section
	Warnings []string
}

// ParseError names a malformed payload, with the line that broke it.
type ParseError struct {
	Line int
	Msg  string
}

func (e *ParseError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("hashline line %d: %s", e.Line, e.Msg)
	}
	return "hashline: " + e.Msg
}

type payloadRow struct {
	text   string
	lineNo int
	bare   bool
	minus  bool
}

type pendingOp struct {
	op             Op
	payloads       []payloadRow
	deferredBlanks []payloadRow
}

// Parse reads a payload into sections, returning any non-fatal recovery
// warnings alongside the parsed patch.
func Parse(input string) (Patch, error) {
	var patch Patch
	var section *Section
	var pending *pendingOp

	warnOnce := func(warning string) {
		for _, existing := range patch.Warnings {
			if existing == warning {
				return
			}
		}
		patch.Warnings = append(patch.Warnings, warning)
	}

	flushPending := func() error {
		if pending == nil || section == nil {
			pending = nil
			return nil
		}
		cur := pending
		pending = nil

		rows, err := resolveMinusRows(cur.payloads, warnOnce)
		if err != nil {
			return err
		}
		stripUniformBarePrefixes(rows)

		op := cur.op
		if len(rows) > 0 {
			op.Body = make([]string, len(rows))
			for i, r := range rows {
				op.Body[i] = r.text
			}
		}

		if op.Kind == OpPut && !op.paste && op.Register == "" && len(op.Body) == 0 {
			if op.Before || op.After || op.Append {
				return &ParseError{Line: op.lineNo, Msg: msgEmptyInsert}
			}
			// Empty span or block `PUT N.=M:` / `PUT N*:` is recovered as deletion.
			op.emptyPutDelete = true
			warnOnce(WarnEmptyPutAutoCut)
		}

		section.Ops = append(section.Ops, op)
		return nil
	}

	bodylessError := func(op Op) string {
		switch op.Kind {
		case OpCut:
			return msgCutTakesNoBody
		case OpRem, OpMove:
			return msgFileOpTakesNoBody
		case OpPut:
			if op.Register != "" {
				return msgRegisterPutNoBody
			}
			if !op.hasColon {
				return msgColonlessPutNoBody
			}
		}
		return ""
	}

	lines := strings.Split(strings.ReplaceAll(input, "\r\n", "\n"), "\n")
	for i, raw := range lines {
		lineNo := i + 1

		// Explicit `+TEXT` literal body row.
		if strings.HasPrefix(raw, "+") {
			if pending == nil {
				if section != nil && (hasFileOp(section.Ops, OpRem) || hasFileOp(section.Ops, OpMove)) {
					return patch, &ParseError{Line: lineNo, Msg: msgFileOpTakesNoBody}
				}
				return patch, &ParseError{Line: lineNo, Msg: fmt.Sprintf("payload line has no preceding hunk header. Got %s.", strconv.Quote(raw))}
			}
			if msg := bodylessError(pending.op); msg != "" {
				return patch, &ParseError{Line: lineNo, Msg: msg}
			}
			pending.payloads = append(pending.payloads, pending.deferredBlanks...)
			pending.deferredBlanks = nil
			text := decodeBody(raw)
			if isValidHunkHeaderText(text) {
				patch.Warnings = append(patch.Warnings, fmt.Sprintf("line %d: literal payload %s is itself a valid hunk header; if you intended an operation, remove the leading `+`.", lineNo, strconv.Quote(text)))
			}
			pending.payloads = append(pending.payloads, payloadRow{
				text:   text,
				lineNo: lineNo,
				bare:   false,
				minus:  false,
			})
			continue
		}

		line := strings.TrimRight(raw, " \t")
		trimmed := strings.TrimSpace(line)

		// Blank line: preserve inside an open body if more body rows follow.
		if trimmed == "" {
			if pending != nil && bodylessError(pending.op) == "" && len(pending.payloads) > 0 {
				pending.deferredBlanks = append(pending.deferredBlanks, payloadRow{
					text:   "",
					lineNo: lineNo,
					bare:   true,
				})
			}
			continue
		}

		// Envelope sentinels.
		switch trimmed {
		case "*** Begin Patch":
			continue
		case "*** End Patch", "*** Abort":
			if err := flushPending(); err != nil {
				return patch, err
			}
			goto done
		}

		// Contamination from apply_patch / unified diff / bare line numbers.
		if msg, contaminated := contaminationMessage(trimmed); contaminated {
			return patch, &ParseError{Line: lineNo, Msg: msg}
		}
		if strings.HasPrefix(trimmed, "***") {
			return patch, &ParseError{Line: lineNo, Msg: "unexpected envelope row " + trimmed}
		}

		// File section header `[path#TAG]`.
		if strings.HasPrefix(trimmed, "[") {
			if parsed, err := parseHeader(trimmed, lineNo); err == nil {
				if err := flushPending(); err != nil {
					return patch, err
				}
				patch.Sections = append(patch.Sections, parsed)
				section = &patch.Sections[len(patch.Sections)-1]
				continue
			} else if pending == nil || bodylessError(pending.op) != "" {
				if isReadMetadataLine(trimmed) {
					warnOnce(WarnReadMetadataIgnored)
					continue
				}
				return patch, err
			}
			// Inside a body-accepting PUT: fall through so e.g. JSON `[1, 2]` can be
			// accepted as a bare body line unless it is header-shaped.
		}

		// Try parsing as an operation header (`PUT`/`CUT`/`REM`/`MV`).
		if parsedOp, cutColon, err := parseOp(trimmed, lineNo); err == nil {
			if section == nil {
				return patch, &ParseError{Line: lineNo, Msg: "an operation before any [path#TAG] header"}
			}
			if err := flushPending(); err != nil {
				return patch, err
			}
			if cutColon {
				warnOnce(WarnCutColonIgnored)
			}
			if parsedOp.Kind == OpRem || parsedOp.Kind == OpMove {
				section.Ops = append(section.Ops, parsedOp)
				continue
			}
			pending = &pendingOp{op: parsedOp}
			continue
		} else if isHeaderShaped(trimmed) {
			if section == nil {
				return patch, &ParseError{Line: lineNo, Msg: "an operation before any [path#TAG] header"}
			}
			inHunk := pending != nil && bodylessError(pending.op) == ""
			return patch, &ParseError{Line: lineNo, Msg: malformedHeaderRowMessage(trimmed, inHunk, err)}
		}

		// Inside an open op: either reject bodyless op or accept bare body row.
		if pending != nil {
			if msg := bodylessError(pending.op); msg != "" {
				// A bodyless op (like `CUT 1`) followed by a bare range or snapshot row
				// is only allowed if flushed; in upstream `CUT 2\n+x` and `CUT 2\nfoo`
				// both report `CUT` takes no body rows.
				return patch, &ParseError{Line: lineNo, Msg: msg}
			}
			if isHeaderShaped(trimmed) {
				return patch, &ParseError{Line: lineNo, Msg: malformedHeaderRowMessage(trimmed, true, nil)}
			}
			minus := strings.HasPrefix(strings.TrimLeft(raw, " \t"), "-")
			if !minus {
				warnOnce(WarnBareBodyAutoPiped)
			}
			pending.payloads = append(pending.payloads, pending.deferredBlanks...)
			pending.deferredBlanks = nil
			pending.payloads = append(pending.payloads, payloadRow{
				text:   raw,
				lineNo: lineNo,
				bare:   true,
				minus:  minus,
			})
			continue
		}

		if section == nil {
			return patch, &ParseError{Line: lineNo, Msg: "an operation before any [path#TAG] header"}
		}

		if isReadMetadataLine(trimmed) {
			warnOnce(WarnReadMetadataIgnored)
			continue
		}

		// Bare `N.=M:` header recovered as `PUT N.=M:`.
		if first, last, ok := parseBareRange(trimmed); ok {
			if err := validateRange(first, last, lineNo, "PUT"); err != nil {
				return patch, err
			}
			warnOnce(WarnBareRangeAutoPut)
			pending = &pendingOp{
				op: Op{
					Kind:     OpPut,
					Start:    first,
					End:      last,
					hasColon: true,
					lineNo:   lineNo,
				},
			}
			continue
		}

		// Bare snapshot row `N:TEXT` / `N|TEXT` recovered as single-line PUT.
		if number, body, ok := parseSnapshotRow(trimmed); ok && !hasFileOp(section.Ops, OpRem) && !hasFileOp(section.Ops, OpMove) {
			for _, existing := range section.Ops {
				if existing.recoveredSnapshot && existing.Start == number {
					return patch, &ParseError{Line: lineNo, Msg: fmt.Sprintf("multiple snapshot rows name line %d; keep only the last row", number)}
				}
			}
			warnOnce(WarnSnapshotRowsAutoPut)
			section.Ops = append(section.Ops, Op{
				Kind:              OpPut,
				Start:             number,
				End:               number,
				Body:              []string{body},
				hasColon:          true,
				recoveredSnapshot: true,
				lineNo:            lineNo,
			})
			continue
		}

		if hasFileOp(section.Ops, OpRem) || hasFileOp(section.Ops, OpMove) {
			return patch, &ParseError{Line: lineNo, Msg: msgFileOpTakesNoBody}
		}

		return patch, &ParseError{
			Line: lineNo,
			Msg:  fmt.Sprintf("payload line has no preceding hunk header. Use `PUT N.=M:`, `PUT N*:`, or `PUT <N:`/`PUT >N:` above the body. Got %s.", strconv.Quote(trimmed)),
		}
	}

done:
	if err := flushPending(); err != nil {
		return patch, err
	}

	if len(patch.Sections) == 0 {
		return patch, &ParseError{Msg: "no sections found"}
	}
	var err error
	patch.Sections, err = mergeSections(patch.Sections)
	if err != nil {
		return patch, err
	}
	for _, s := range patch.Sections {
		if len(s.Ops) == 0 {
			return patch, &ParseError{Msg: s.Path + ": header with no operations"}
		}
		fileOps := 0
		for _, operation := range s.Ops {
			if operation.Kind == OpRem || operation.Kind == OpMove {
				fileOps++
			}
		}
		if fileOps > 1 {
			return patch, &ParseError{Msg: s.Path + ": only one file-level operation is allowed per section"}
		}
		if fileOps == 1 && hasFileOp(s.Ops, OpRem) {
			for _, operation := range s.Ops {
				if operation.Kind != OpRem && operation.Kind != OpCut && !operation.emptyPutDelete {
					return patch, &ParseError{Msg: s.Path + ": REM cannot be combined with edits"}
				}
			}
		}
	}
	return patch, nil
}

// resolveMinusRows implements upstream parser.rs resolve_minus_rows:
//   - If all `-` rows look like Markdown bullets (and any explicit `+` rows
//     either don't exist or include a bullet), keep them as literal content.
//   - If explicit `+` rows exist and not all `-` rows are bullets, drop the
//     unified-diff `-old` rows with a warning.
//   - Otherwise reject with MINUS_ROW_REJECTED.
func resolveMinusRows(rows []payloadRow, warnOnce func(string)) ([]payloadRow, error) {
	var minus []payloadRow
	var explicit []payloadRow
	for _, row := range rows {
		if row.minus {
			minus = append(minus, row)
		}
		if !row.bare {
			explicit = append(explicit, row)
		}
	}
	if len(minus) == 0 {
		return rows, nil
	}

	allBullets := true
	for _, row := range minus {
		if !isMarkdownBullet(row.text) {
			allBullets = false
			break
		}
	}
	explicitHasBullet := false
	for _, row := range explicit {
		if isMarkdownBullet(row.text) {
			explicitHasBullet = true
			break
		}
	}

	if allBullets && (len(explicit) == 0 || explicitHasBullet) {
		warnOnce(WarnMinusBulletAutoPiped)
		return rows, nil
	}
	if len(explicit) > 0 && !allBullets {
		filtered := make([]payloadRow, 0, len(rows)-len(minus))
		for _, row := range rows {
			if !row.minus {
				filtered = append(filtered, row)
			}
		}
		warnOnce(WarnDiffOldRowsIgnored)
		return filtered, nil
	}
	return nil, &ParseError{Line: minus[0].lineNo, Msg: msgMinusRowRejected}
}

func isMarkdownBullet(text string) bool {
	trimmed := strings.TrimLeft(text, " \t")
	if !strings.HasPrefix(trimmed, "- ") || len(trimmed) <= 2 {
		return false
	}
	r := rune(trimmed[2])
	return !unicode.IsSpace(r)
}

// stripUniformBarePrefixes strips one leading `N:` / `N|` snapshot prefix when
// every non-empty bare row in a hunk carries one and they are not all numeric
// key literals like `1: "one",`.
func stripUniformBarePrefixes(rows []payloadRow) {
	saw := false
	allLiteral := true
	for _, row := range rows {
		if !row.bare || strings.TrimSpace(row.text) == "" {
			continue
		}
		saw = true
		stripped, ok := stripOneLeadingHashlinePrefix(row.text)
		if !ok {
			return
		}
		allLiteral = allLiteral && isLiteralValue(stripped)
	}
	if !saw || allLiteral {
		return
	}
	for i := range rows {
		if !rows[i].bare || strings.TrimSpace(rows[i].text) == "" {
			continue
		}
		if stripped, ok := stripOneLeadingHashlinePrefix(rows[i].text); ok {
			rows[i].text = stripped
		}
	}
}

func stripOneLeadingHashlinePrefix(text string) (string, bool) {
	trimmed := strings.TrimLeft(text, " \t")
	sep := strings.IndexAny(trimmed, ":|")
	if sep < 1 {
		return text, false
	}
	num := trimmed[:sep]
	if num[0] < '1' || num[0] > '9' {
		return text, false
	}
	for i := 0; i < len(num); i++ {
		if num[i] < '0' || num[i] > '9' {
			return text, false
		}
	}
	return trimmed[sep+1:], true
}

func isLiteralValue(text string) bool {
	value := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(text), ","))
	if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
		return true
	}
	_, err := strconv.ParseFloat(value, 64)
	return err == nil
}

// isHeaderShaped matches upstream parser.rs is_header_shaped: a row that looks
// like a file header `[path#TAG]` or an operation verb (`PUT`/`CUT`/`REM`/`MV`).
func isHeaderShaped(line string) bool {
	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "[") {
		end := strings.TrimRight(trimmed[1:], " \t")
		if strings.HasSuffix(end, "]") {
			inner := end[:len(end)-1]
			if hash := strings.LastIndex(inner, "#"); hash > 0 {
				path, tag := inner[:hash], inner[hash+1:]
				if !strings.Contains(path, "]") && isTag(tag) {
					return true
				}
			}
		}
	}
	for _, verb := range []string{"PUT", "CUT", "REM", "MV"} {
		if strings.HasPrefix(trimmed, verb) {
			rest := trimmed[len(verb):]
			if rest == "" || rest[0] == ' ' || rest[0] == '\t' {
				return true
			}
		}
	}
	return false
}

func malformedHeaderRowMessage(text string, inHunk bool, cause error) string {
	literal := ""
	if inHunk {
		literal = " If it is file content, prefix the row with `+`."
	}
	if cause != nil {
		if pe, ok := cause.(*ParseError); ok {
			return fmt.Sprintf("malformed header row %s (%s).%s", strconv.Quote(text), pe.Msg, literal)
		}
	}
	return fmt.Sprintf("malformed header row %s. Use `PUT N.=M:`, `PUT N*:`, `PUT <N:`/`PUT >N:`, `CUT N.=M`, `REM`, or `MV dest`.%s", strconv.Quote(text), literal)
}

func isValidHunkHeaderText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	_, _, err := parseOp(trimmed, 0)
	return err == nil
}

func isReadMetadataLine(trimmed string) bool {
	if strings.HasPrefix(trimmed, "[…") || strings.HasPrefix(trimmed, "[...") {
		return strings.HasSuffix(trimmed, "]")
	}
	// Read elision summary row like `2-3: omitted() { … }`.
	if dash := strings.IndexByte(trimmed, '-'); dash > 0 {
		if colon := strings.IndexByte(trimmed[dash+1:], ':'); colon > 0 {
			left := trimmed[:dash]
			right := trimmed[dash+1 : dash+1+colon]
			if isPositiveDigits(left) && isPositiveDigits(right) && strings.Contains(trimmed[dash+1+colon:], "…") {
				return true
			}
		}
	}
	return false
}

func isPositiveDigits(s string) bool {
	if len(s) == 0 || s[0] < '1' || s[0] > '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func contaminationMessage(trimmed string) (string, bool) {
	for _, prefix := range []string{"*** Update File:", "*** Add File:", "*** Delete File:", "*** Move to:"} {
		if strings.HasPrefix(trimmed, prefix) {
			preview := trimmed
			if runes := []rune(preview); len(runes) > 48 {
				preview = string(runes[:48]) + "…"
			}
			return fmt.Sprintf(
				"apply_patch sentinel %s is not valid in hashline. File sections start with `[path#HASH]` (no `Update File:` / `Add File:` keyword). Use `PUT N.=M:`, `CUT N.=M`, or `PUT <N:`/`PUT >N:` ops.",
				strconv.Quote(preview),
			), true
		}
	}
	if strings.HasPrefix(trimmed, "@@") {
		if isUnifiedHunkHeader(trimmed) {
			return "unified-diff hunk header (`@@ -N,M +N,M @@`) is not valid in hashline. Use `PUT N.=M:`, `CUT N.=M`, or `PUT <N:`/`PUT >N:` ops.", true
		}
		preview := trimmed
		if runes := []rune(preview); len(runes) > 48 {
			preview = string(runes[:48]) + "…"
		}
		return fmt.Sprintf(
			"`@@`-bracketed hunk header %s is not valid in hashline. Drop the `@@ ... @@` brackets and write a header such as `PUT N.=M:`.",
			strconv.Quote(preview),
		), true
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 1 && isAllASCII(fields[0], isDigit) {
		return fmt.Sprintf("hunk headers need a verb and both endpoints. Use `PUT %s.=%s:` to replace, or `CUT %s.=%s` to delete.", fields[0], fields[0], fields[0], fields[0]), true
	}
	noColon := strings.TrimSuffix(trimmed, ":")
	colonFields := strings.Fields(noColon)
	if !strings.HasSuffix(trimmed, ":") && len(colonFields) == 2 && isAllASCII(colonFields[0], isDigit) && isAllASCII(colonFields[1], isDigit) {
		return fmt.Sprintf("bare range hunk header %s is not valid. Hunk headers need a verb: use `PUT N.=M:` or `CUT N.=M`.", strconv.Quote(trimmed)), true
	}
	return "", false
}

func isUnifiedHunkHeader(line string) bool {
	rest, ok := strings.CutPrefix(line, "@@")
	if !ok {
		return false
	}
	rest = strings.TrimLeft(rest, " \t")
	rest, ok = stripUnifiedRange(rest)
	if !ok {
		return false
	}
	rest = strings.TrimLeft(rest, " \t")
	rest, ok = stripUnifiedRange(rest)
	if !ok {
		return false
	}
	rest = strings.TrimLeft(rest, " \t")
	return strings.HasPrefix(rest, "@@")
}

func stripUnifiedRange(s string) (string, bool) {
	if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
		s = s[1:]
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return "", false
	}
	s = s[i:]
	if strings.HasPrefix(s, ",") {
		s = s[1:]
		j := 0
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j == 0 {
			return "", false
		}
		s = s[j:]
	}
	return s, true
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isAllASCII(s string, pred func(byte) bool) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !pred(s[i]) {
			return false
		}
	}
	return true
}

func parseBareRange(trimmed string) (int, int, bool) {
	before, ok := strings.CutSuffix(trimmed, ":")
	if !ok {
		return 0, 0, false
	}
	before = strings.TrimSpace(before)
	parts := strings.FieldsFunc(before, func(r rune) bool {
		return unicode.IsSpace(r) || r == '-' || r == '.' || r == '=' || r == '…'
	})
	if len(parts) != 2 {
		return 0, 0, false
	}
	first, err1 := parseLine(parts[0], 0)
	last, err2 := parseLine(parts[1], 0)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return first, last, true
}

func parseSnapshotRow(row string) (int, string, bool) {
	trimmed := strings.TrimSpace(row)
	separator := strings.IndexAny(trimmed, ":|")
	if separator < 1 {
		return 0, "", false
	}
	line, err := parseLine(trimmed[:separator], 0)
	if err != nil {
		return 0, "", false
	}
	return line, trimmed[separator+1:], true
}

func mergeSections(sections []Section) ([]Section, error) {
	merged := make([]Section, 0, len(sections))
	positions := make(map[string]int, len(sections))
	for _, section := range sections {
		index, exists := positions[section.Path]
		if !exists {
			positions[section.Path] = len(merged)
			merged = append(merged, section)
			continue
		}
		prior := &merged[index]
		if prior.Tag != "" && section.Tag != "" && prior.Tag != section.Tag {
			return nil, &ParseError{Msg: fmt.Sprintf("%s: conflicting snapshot tags #%s and #%s", section.Path, prior.Tag, section.Tag)}
		}
		if prior.Tag == "" {
			prior.Tag = section.Tag
		}
		prior.Ops = append(prior.Ops, section.Ops...)
	}
	return merged, nil
}

func hasFileOp(ops []Op, kind OpKind) bool {
	for _, op := range ops {
		if op.Kind == kind {
			return true
		}
	}
	return false
}

// parseHeader reads `[path#TAG]`.
func parseHeader(row string, lineNo int) (Section, error) {
	end := strings.LastIndex(row, "]")
	if end < 0 {
		return Section{}, &ParseError{Line: lineNo, Msg: "unclosed [path#TAG] header"}
	}
	inner := row[1:end]
	if strings.TrimSpace(row[end+1:]) != "" {
		return Section{}, &ParseError{Line: lineNo, Msg: "trailing text after the header"}
	}

	path := inner
	tag := ""
	if hash := strings.LastIndex(inner, "#"); hash >= 0 {
		candidate := inner[hash+1:]
		if isTag(candidate) {
			path = inner[:hash]
			tag = strings.ToUpper(candidate)
		}
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return Section{}, &ParseError{Line: lineNo, Msg: "header with no path"}
	}
	return Section{Path: path, Tag: tag}, nil
}

// isTag recognizes four hex characters. Headers normalize them to uppercase.
func isTag(value string) bool {
	if len(value) != 4 {
		return false
	}
	for _, r := range value {
		ok := (r >= '0' && r <= '9') || (r >= 'A' && r <= 'F') || (r >= 'a' && r <= 'f')
		if !ok {
			return false
		}
	}
	return true
}

// parseOp reads one operation row. cutColon reports a harmless trailing colon
// on `CUT` so the caller can emit WarnCutColonIgnored.
func parseOp(row string, lineNo int) (Op, bool, error) {
	switch {
	case row == "REM":
		return Op{Kind: OpRem, lineNo: lineNo}, false, nil
	case strings.HasPrefix(row, "MV "):
		dest := strings.TrimSpace(row[3:])
		dest = strings.Trim(dest, `"`)
		if dest == "" {
			return Op{}, false, &ParseError{Line: lineNo, Msg: "MV with no destination"}
		}
		return Op{Kind: OpMove, Dest: dest, lineNo: lineNo}, false, nil
	}

	var (
		op   = Op{lineNo: lineNo}
		rest string
	)
	switch {
	case strings.HasPrefix(row, "PUT "):
		op.Kind = OpPut
		rest = row[4:]
	case strings.HasPrefix(row, "CUT "):
		op.Kind = OpCut
		rest = row[4:]
	default:
		return Op{}, false, &ParseError{Line: lineNo, Msg: "unknown operation " + strconv.Quote(row)}
	}

	rest = strings.TrimSpace(rest)

	hasColon := strings.HasSuffix(rest, ":")
	if hasColon {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, ":"))
	}
	if at := strings.IndexByte(rest, '@'); at >= 0 {
		op.Register = strings.TrimSpace(rest[at+1:])
		rest = strings.TrimSpace(rest[:at])
		if len(op.Register) == 0 || len(op.Register) > 64 || strings.ContainsFunc(op.Register, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
		}) {
			return Op{}, false, &ParseError{Line: lineNo, Msg: "invalid register name"}
		}
	}
	opVerb := "PUT"
	if op.Kind == OpCut {
		opVerb = "CUT"
	}
	if err := parseLocator(rest, &op, lineNo, opVerb); err != nil {
		return Op{}, false, err
	}
	gap := op.Before || op.After || op.Append
	if op.Kind == OpCut && gap {
		return Op{}, false, &ParseError{Line: lineNo, Msg: "CUT requires a line range or block"}
	}
	if op.Kind == OpPut {
		if hasColon && op.Register != "" {
			return Op{}, false, &ParseError{Line: lineNo, Msg: msgColonOnRegisterPut}
		}
		if !hasColon && !gap && op.Register == "" {
			return Op{}, false, &ParseError{Line: lineNo, Msg: msgColonlessSpanPut}
		}
		op.paste = !hasColon
		op.hasColon = hasColon
	}
	cutColon := op.Kind == OpCut && hasColon
	return op, cutColon, nil
}

// parseLocator reads `N.=M`, `N*`, `<N`, `>N`, `>$` and `>N*`.
func parseLocator(value string, op *Op, lineNo int, opVerb string) error {
	switch {
	case strings.HasPrefix(value, "<"):
		line, err := parseLine(value[1:], lineNo)
		if err != nil {
			return err
		}
		op.Start, op.Before = line, true
		return nil
	case strings.HasPrefix(value, ">"):
		rest := value[1:]
		if rest == "$" {
			op.Append = true
			return nil
		}
		if strings.HasSuffix(rest, "*") {
			line, err := parseLine(strings.TrimSuffix(rest, "*"), lineNo)
			if err != nil {
				return err
			}
			op.Start, op.After, op.Block = line, true, true
			return nil
		}
		line, err := parseLine(rest, lineNo)
		if err != nil {
			return err
		}
		op.Start, op.After = line, true
		return nil
	}

	if strings.HasSuffix(value, "*") {
		line, err := parseLine(strings.TrimSuffix(value, "*"), lineNo)
		if err != nil {
			return err
		}
		op.Start, op.Block = line, true
		return nil
	}

	endOfStart := strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' })
	if endOfStart < 0 {
		endOfStart = len(value)
	}
	first, err := parseLine(value[:endOfStart], lineNo)
	if err != nil {
		return err
	}
	last := first
	end := strings.TrimLeftFunc(value[endOfStart:], func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("-.=…", r)
	})
	if end != "" {
		last, err = parseLine(end, lineNo)
		if err != nil {
			return err
		}
	}
	if err := validateRange(first, last, lineNo, opVerb); err != nil {
		return err
	}
	op.Start, op.End = first, last
	return nil
}

func validateRange(first, last, lineNo int, opVerb string) error {
	if last < first {
		return &ParseError{
			Line: lineNo,
			Msg:  fmt.Sprintf("reversed range %d.=%d. For one line use `%s %d`; for %d lines starting at %d, use `%s %d.=%d`", first, last, opVerb, first, last, first, opVerb, first, first+last-1),
		}
	}
	span := last - first + 1
	if span > maxExpandedRangeLines {
		return &ParseError{
			Line: lineNo,
			Msg:  fmt.Sprintf("%s range spans %d lines; the maximum is %d. Split it into smaller hunks.", opVerb, span, maxExpandedRangeLines),
		}
	}
	return nil
}

// parseLine reads a positive 1-based line number.
func parseLine(value string, lineNo int) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" || value[0] < '1' || value[0] > '9' {
		return 0, &ParseError{Line: lineNo, Msg: "bad line number " + strconv.Quote(value)}
	}
	number, err := strconv.ParseUint(value, 10, min(32, strconv.IntSize-1))
	if err != nil {
		return 0, &ParseError{Line: lineNo, Msg: "bad line number " + strconv.Quote(value)}
	}
	return int(number), nil
}

// decodeBody strips the leading `+` prefix from a literal body row.
func decodeBody(row string) string {
	if !strings.HasPrefix(row, "+") {
		return row
	}
	return row[1:]
}
