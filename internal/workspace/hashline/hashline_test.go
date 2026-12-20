package hashline

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The tag is the whole safety mechanism: it is what makes a patch refuse to
// apply to a revision it was not authored against.
func TestTagTracksContentButNotLineEndings(t *testing.T) {
	a := Tag("one\ntwo\n")
	if a != Tag("one\r\ntwo\r\n") {
		t.Error("a CRLF rewrite changed the tag, so an edit would look stale")
	}
	if a == Tag("one\nthree\n") {
		t.Error("different content kept the same tag")
	}
	if len(a) != 4 || !isTag(a) {
		t.Errorf("tag = %q, want four uppercase hex characters", a)
	}
}

func TestTagMatchesUpstreamXxhashVectors(t *testing.T) {
	for _, tc := range []struct{ text, tag string }{
		{"", "5D05"},
		{"hello\n", "5BF9"},
		{"a \n b\t\r\nc", "80BA"},
	} {
		if got := Tag(tc.text); got != tc.tag {
			t.Errorf("Tag(%q) = %q, want upstream tag %q", tc.text, got, tc.tag)
		}
	}
}

// Reading records what was shown, and an edit outside that is refused: the
// model's line numbers came from a window, and a window is not the whole file.
func TestSeenLinesRestrictEditing(t *testing.T) {
	store := NewStore()
	text := "a\nb\nc\nd\n"
	store.Record("f.go", text, []Span{{Start: 2, End: 3}})
	tag := Tag(text)

	snapshot, _, ok := store.Lookup("f.go", tag)
	if !ok {
		t.Fatal("the recorded revision is not findable")
	}
	if !store.Covers(snapshot, 2, 3) {
		t.Error("a shown range is not covered")
	}
	if store.Covers(snapshot, 1, 2) {
		t.Error("a range reaching outside what was shown is covered")
	}
}

// A revision recorded with no display — a write — is unrestricted, because
// there was no window to restrict it to.
func TestRevisionWithoutDisplayIsUnrestricted(t *testing.T) {
	store := NewStore()
	tag := store.Record("f.go", "a\nb\n", nil)

	snapshot, _, _ := store.Lookup("f.go", tag)
	if !store.Covers(snapshot, 1, 99) {
		t.Error("an unshown revision restricted a range")
	}
}

func parseOne(t *testing.T, input string) (Patch, Section) {
	t.Helper()
	patch, err := Parse(input)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return patch, patch.Sections[0]
}

func TestParseReadsEveryLocatorForm(t *testing.T) {
	_, section := parseOne(t, `[a.go#1A2B]
PUT 4.=6:
+one
+two
PUT <2:
+before
PUT >3:
+after
PUT >$:
+tail
CUT 9.=9 @keep
PUT >1*:
+in-block`)

	if section.Path != "a.go" || section.Tag != "1A2B" {
		t.Fatalf("header = %s#%s", section.Path, section.Tag)
	}
	if len(section.Ops) != 6 {
		t.Fatalf("ops = %d, want 6", len(section.Ops))
	}
	if got := section.Ops[0]; got.Start != 4 || got.End != 6 || len(got.Body) != 2 {
		t.Errorf("range put = %+v", got)
	}
	if got := section.Ops[1]; !got.Before || got.Start != 2 {
		t.Errorf("gap before = %+v", got)
	}
	if got := section.Ops[2]; !got.After || got.Start != 3 {
		t.Errorf("gap after = %+v", got)
	}
	if got := section.Ops[3]; !got.Append {
		t.Errorf("append = %+v", got)
	}
	if got := section.Ops[4]; got.Kind != OpCut || got.Register != "keep" {
		t.Errorf("cut = %+v", got)
	}
	if got := section.Ops[5]; !got.Block || !got.After {
		t.Errorf("block gap = %+v", got)
	}
}

func TestParseAcceptsTheEnvelopeAndBlankRows(t *testing.T) {
	if _, err := Parse("*** Begin Patch\n[a.go#1A2B]\n\nPUT 1.=1:\n+x\n\n*** End Patch\n"); err != nil {
		t.Fatalf("envelope rejected: %v", err)
	}
}

func TestParseMergesSectionsForTheSamePath(t *testing.T) {
	patch, err := Parse("[a.txt#1A2B]\nPUT 1.=1:\n+one\n[b.txt#2B3C]\nCUT 2.=2\n[a.txt#1A2B]\nPUT >2:\n+tail")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(patch.Sections) != 2 || patch.Sections[0].Path != "a.txt" || len(patch.Sections[0].Ops) != 2 {
		t.Fatalf("sections = %+v", patch.Sections)
	}
}

func TestParseRejectsConflictingTagsForSamePath(t *testing.T) {
	_, err := Parse("[a.txt#1A2B]\nCUT 1\n[a.txt#2B3C]\nCUT 2")
	if err == nil {
		t.Fatal("conflicting tags for one path were accepted")
	}
}

func TestParsePreservesTrailingWhitespaceInBody(t *testing.T) {
	_, section := parseOne(t, "[a.txt#1A2B]\nPUT 1.=1:\n+value \t\n")
	if got := section.Ops[0].Body[0]; got != "value \t" {
		t.Fatalf("body = %q, trailing whitespace was not preserved", got)
	}
}

func TestParseUpstreamRangeSpellings(t *testing.T) {
	for _, locator := range []string{"2.=3", "2-3", "2=3", "2..3", "2…3", "2 3", "2", "2.="} {
		t.Run(locator, func(t *testing.T) {
			_, section := parseOne(t, "[a.txt#1a2b]\nPUT "+locator+":\n+value")
			wantEnd := 3
			if locator == "2" || locator == "2.=" {
				wantEnd = 2
			}
			if op := section.Ops[0]; section.Tag != "1A2B" || op.Start != 2 || op.End != wantEnd {
				t.Fatalf("tag = %q, operation = %+v", section.Tag, op)
			}
		})
	}
	for _, locator := range []string{"01", "+1", "4294967296", "1.=100001", "2.= junk"} {
		if _, err := Parse("[a.txt#1A2B]\nPUT " + locator + ":\n+value"); err == nil {
			t.Errorf("accepted invalid locator %q", locator)
		}
	}
}

func TestParseClipboardAndBodyAreDistinct(t *testing.T) {
	for _, body := range []string{"PUT >2:", "PUT >2\n+x", "PUT >2 @keep:", "PUT >2 @keep\n+x", "CUT >2", "CUT >$"} {
		if _, err := Parse("[a.txt#1A2B]\n" + body); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
	if _, err := Parse("[a.txt#1A2B]\nCUT 2\nPUT >$"); err != nil {
		t.Fatal(err)
	}
}

func TestParseRecoversSnapshotRows(t *testing.T) {
	_, section := parseOne(t, "[a.txt#1A2B]\n2:first\n4:last")
	if len(section.Ops) != 2 {
		t.Fatalf("ops = %+v", section.Ops)
	}
	if first := section.Ops[0]; first.Start != 2 || first.End != 2 || len(first.Body) != 1 || first.Body[0] != "first" {
		t.Fatalf("first recovered row = %+v", first)
	}
	if last := section.Ops[1]; last.Start != 4 || last.End != 4 || len(last.Body) != 1 || last.Body[0] != "last" {
		t.Fatalf("last recovered row = %+v", last)
	}
}

func TestParseAcceptsDiffOldRowsAsAssertions(t *testing.T) {
	_, section := parseOne(t, "[a.txt#1A2B]\nPUT 2.=3:\n-old two\n-old three\n+new")
	if len(section.Ops) != 1 || section.Ops[0].Body[0] != "new" || section.Ops[0].Start != 2 || section.Ops[0].End != 3 {
		t.Fatalf("diff-shaped hunk = %+v", section.Ops)
	}
}

func TestParseRecoversNumberedSnapshotRows(t *testing.T) {
	_, section := parseOne(t, "[a.txt#1A2B]\n2:second\n4|last")
	if len(section.Ops) != 2 || section.Ops[0].Start != 2 || section.Ops[1].Start != 4 || section.Ops[1].Body[0] != "last" {
		t.Fatalf("recovered operations = %+v", section.Ops)
	}
}

func TestParseRejectsDuplicateSnapshotRow(t *testing.T) {
	if _, err := Parse("[a.txt#1A2B]\n2:first\n2:last"); err == nil {
		t.Fatal("duplicate snapshot row was accepted")
	}
}

func TestParseDropsOldDiffRowsWhenReplacementExists(t *testing.T) {
	_, section := parseOne(t, "[a.txt#1A2B]\nPUT 2.=3:\n-old two\n+new")
	if len(section.Ops) != 1 || len(section.Ops[0].Body) != 1 || section.Ops[0].Body[0] != "new" {
		t.Fatalf("diff-shaped replacement = %+v", section.Ops)
	}
}

func TestApplyInsertsAfterEntireBlock(t *testing.T) {
	const source = "package p\n\nfunc first() {\n\twork()\n}\n\nfunc work() {}\n"
	store := NewStore()
	tag := store.Record("f.go", source, nil)
	result, err := applyOne(t, store, map[string]string{"f.go": source}, "[f.go#"+tag+"]\nPUT >3*:\n+// after first")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(source, "}\n\n", "}\n// after first\n\n", 1)
	if result[0].New != want {
		t.Fatalf("got %q, want %q", result[0].New, want)
	}
}

func TestParseRefusesMalformedInput(t *testing.T) {
	cases := map[string]string{
		"a body under no PUT":   "[a.go#1A2B]\n+stray\n",
		"an op before a header": "PUT 1.=1:\n+x\n",
		"a reversed range":      "[a.go#1A2B]\nPUT 5.=2:\n+x\n",
		"a header with no ops":  "[a.go#1A2B]\n",
		"an unknown operation":  "[a.go#1A2B]\nDELETE 1\n",
	}
	for want, input := range cases {
		if _, err := Parse(input); err == nil {
			t.Errorf("%s was accepted", want)
		}
	}
}

func TestParseRefusesConflictingFileOperations(t *testing.T) {
	for _, input := range []string{
		"[a.txt#1A2B]\nREM\nMV b.txt",
		"[a.txt#1A2B]\nMV b.txt\nREM",
		"[a.txt#1A2B]\nREM\nPUT 1.=1:\n+replacement",
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := Parse(input); err == nil {
				t.Fatal("conflicting file operation was accepted")
			}
		})
	}
}

func applyOne(t *testing.T, store *Store, files map[string]string, input string) ([]FileResult, error) {
	t.Helper()
	patch, err := Parse(input)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return store.Apply(patch, func(path string) (string, error) {
		text, ok := files[path]
		if !ok {
			return "", &notFoundError{path}
		}
		return text, nil
	})
}

type notFoundError struct{ path string }

func (e *notFoundError) Error() string { return e.path + ": no such file" }

// record is what a read does before an edit can name a revision.
func record(store *Store, path, text string, seen []Span) string {
	return store.Record(path, text, seen)
}

func TestApplyReplacesARange(t *testing.T) {
	store := NewStore()
	text := "one\ntwo\nthree\nfour\n"
	tag := record(store, "f.txt", text, nil)

	results, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nPUT 2.=3:\n+TWO\n+THREE\n")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := results[0].New; got != "one\nTWO\nTHREE\nfour\n" {
		t.Errorf("new = %q", got)
	}
	if results[0].NewTag == tag {
		t.Error("the new revision kept the old tag")
	}
}

func TestApplyPreservesTrailingNewline(t *testing.T) {
	for _, text := range []string{"one\ntwo", "one\ntwo\n"} {
		store := NewStore()
		tag := record(store, "f.txt", text, nil)
		results, err := applyOne(t, store, map[string]string{"f.txt": text},
			"[f.txt#"+tag+"]\nPUT 2.=2:\n+TWO\n")
		if err != nil {
			t.Fatalf("apply to %q: %v", text, err)
		}
		want := "one\nTWO"
		if strings.HasSuffix(text, "\n") {
			want += "\n"
		}
		if got := results[0].New; got != want {
			t.Errorf("apply to %q produced %q, want %q", text, got, want)
		}
	}
}

func TestApplyInsertsAndAppends(t *testing.T) {
	store := NewStore()
	text := "a\nb\n"
	tag := record(store, "f.txt", text, nil)

	results, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nPUT <1:\n+head\nPUT >$:\n+tail\n")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := results[0].New; got != "head\na\nb\ntail\n" {
		t.Errorf("new = %q", got)
	}
}

// A cut captures and a later paste puts it somewhere else, which is how a move
// is expressed without a second read.
func TestApplyCutThenPaste(t *testing.T) {
	store := NewStore()
	text := "keep\nmove-me\ntail\n"
	tag := record(store, "f.txt", text, nil)

	results, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nCUT 2.=2 @moved\nPUT >3 @moved\n")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := results[0].New; got != "keep\ntail\nmove-me\n" {
		t.Errorf("new = %q", got)
	}
}

func TestApplyWithCommitRecordsOnlySuccessfulWrites(t *testing.T) {
	store := NewStore()
	const original = "keep\nmove-me\n"
	first := store.Record("first.txt", original, nil)
	second := store.Record("second.txt", original, nil)
	patch, err := Parse("[first.txt#" + first + "]\nCUT 2 @written\n[second.txt#" + second + "]\nCUT 2 @unwritten")
	if err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("write failed")
	results, err := store.ApplyWithCommit(patch, func(string) (string, error) { return original, nil }, func(result FileResult) (string, error) {
		if result.Path == "second.txt" {
			return "", wantErr
		}
		return "", nil
	})
	if !errors.Is(err, wantErr) || len(results) != 1 || results[0].Path != "first.txt" {
		t.Fatalf("result = %+v, error = %v", results, err)
	}
	for path, want := range map[string]string{"first.txt": Tag("keep\n"), "second.txt": second} {
		if snapshot, ok := store.Current(path); !ok || snapshot.Tag != want {
			t.Errorf("snapshot for %s = %+v, want %s", path, snapshot, want)
		}
	}
	if lines, ok := store.Paste("written"); !ok || len(lines) != 1 || lines[0] != "move-me" {
		t.Errorf("clipboard omitted the committed cut: %v", lines)
	}
	if _, ok := store.Paste("unwritten"); ok {
		t.Error("clipboard recorded the failed cut")
	}
}

// A commit that rewrites the file it wrote (a formatter) hands the final text
// back instead of calling the store, so the recorded revision matches what a
// later read sees and the store's write lock is never taken twice.
func TestApplyWithCommitRecordsFormattedText(t *testing.T) {
	store := NewStore()
	const original = "keep\ntail\n"
	tag := store.Record("fmt.txt", original, nil)
	patch, err := Parse("[fmt.txt#" + tag + "]\nCUT 1 @dropped\n")
	if err != nil {
		t.Fatal(err)
	}
	const formatted = "tail\n\n"
	results, err := store.ApplyWithCommit(patch, func(string) (string, error) { return original, nil }, func(FileResult) (string, error) {
		return formatted, nil
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(results) != 1 || results[0].New != formatted || results[0].NewTag != Tag(formatted) {
		t.Fatalf("result = %+v, want the formatted revision %s", results, Tag(formatted))
	}
	snapshot, text, ok := store.Lookup("fmt.txt", Tag(formatted))
	if !ok || text != formatted || snapshot.Tag != Tag(formatted) {
		t.Fatalf("stored revision = %+v, %q", snapshot, text)
	}
	if _, _, ok := store.Lookup("fmt.txt", Tag("tail\n")); ok {
		t.Error("stored the pre-format revision a read would never see")
	}
	if _, ok := store.Current("fmt.txt"); !ok {
		t.Error("current revision missing")
	}
}

// A commit callback that mutates the store can only wait for the write lock its
// own goroutine already holds: that deadlock froze a turn for hours. It fails
// loudly now, and the tool layer turns the panic into a tool error.
func TestCommitCallbackCannotReenterStore(t *testing.T) {
	store := NewStore()
	const original = "keep\ntail\n"
	tag := store.Record("reenter.txt", original, nil)
	patch, err := Parse("[reenter.txt#" + tag + "]\nCUT 1 @dropped\n")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("commit callback recorded into the store without failing")
		}
		if !strings.Contains(fmt.Sprint(recovered), "commit callback mutated the store") {
			t.Fatalf("panic = %v, want the commit contract violation", recovered)
		}
	}()
	//nolint:errcheck // the panic under test aborts before the error is returned
	_, _ = store.ApplyWithCommit(patch, func(string) (string, error) { return original, nil }, func(result FileResult) (string, error) {
		store.Record(result.Path, result.New, nil)
		return "", nil
	})
}

func TestApplyFailureDoesNotCommitClipboard(t *testing.T) {
	store := NewStore()
	first := "keep\nmove-me\n"
	second := "untouched\n"
	firstTag := record(store, "first.txt", first, nil)
	secondTag := record(store, "second.txt", second, nil)
	patch := "[first.txt#" + firstTag + "]\nCUT 2.=2 @leak\n" +
		"[second.txt#" + secondTag + "]\nPUT 99.=99:\n+bad\n"
	_, err := applyOne(t, store, map[string]string{"first.txt": first, "second.txt": second}, patch)
	if err == nil {
		t.Fatal("invalid second section was accepted")
	}
	if _, ok := store.Paste("leak"); ok {
		t.Fatal("rejected patch committed its clipboard register")
	}
}

func TestApplyRemoveAndMove(t *testing.T) {
	store := NewStore()
	text := "a\nb\n"
	tag := record(store, "f.txt", text, nil)

	results, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nPUT 1.=1:\n+A\nMV g.txt\n")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !results[0].Deleted || results[0].Moved != "g.txt" {
		t.Errorf("result = %+v", results[0])
	}

	store2 := NewStore()
	tag2 := record(store2, "f.txt", text, nil)
	results, err = applyOne(t, store2, map[string]string{"f.txt": text}, "[f.txt#"+tag2+"]\nREM\n")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !results[0].Deleted {
		t.Error("REM did not delete")
	}
}

// The three refusals that make the language safe: a missing tag, a tag this
// session never issued, and a tag whose revision is no longer on disk.
func TestApplyRefusesBadTags(t *testing.T) {
	store := NewStore()
	text := "a\nb\n"

	if _, err := applyOne(t, store, map[string]string{"f.txt": text}, "[f.txt]\nPUT 1.=1:\n+x\n"); err == nil {
		t.Error("a header with no tag was accepted")
	} else if kindOf(err) != KindMissingTag {
		t.Errorf("kind = %v, want %v", kindOf(err), KindMissingTag)
	}

	record(store, "f.txt", text, nil)
	if _, err := applyOne(t, store, map[string]string{"f.txt": text}, "[f.txt#AAAA]\nPUT 1.=1:\n+x\n"); err == nil {
		t.Error("an unknown tag was accepted")
	} else if kindOf(err) != KindUnknownTag {
		t.Errorf("kind = %v, want %v", kindOf(err), KindUnknownTag)
	}

	if _, err := applyOne(t, store, map[string]string{"f.txt": "changed\nb\n"},
		"[f.txt#"+Tag(text)+"]\nPUT 1.=1:\n+x\n"); err == nil {
		t.Error("a stale tag was accepted")
	} else if kindOf(err) != KindStaleTag {
		t.Errorf("kind = %v, want %v", kindOf(err), KindStaleTag)
	}
}

func TestApplyRecoversStaleTagAfterUniformLineShift(t *testing.T) {
	store := NewStore()
	old := "alpha\ntarget\nomega\n"
	tag := record(store, "f.txt", old, nil)
	current := "inserted\nalpha\ntarget\nomega\n"
	results, err := applyOne(t, store, map[string]string{"f.txt": current},
		"[f.txt#"+tag+"]\nPUT 2.=2:\n+changed\n")
	if err != nil {
		t.Fatalf("apply stale-tag patch: %v", err)
	}
	if got, want := results[0].New, "inserted\nalpha\nchanged\nomega\n"; got != want {
		t.Fatalf("new = %q, want %q", got, want)
	}
}

func TestApplyDoesNotRecoverWhenAnchoredLineChanged(t *testing.T) {
	store := NewStore()
	old := "alpha\ntarget\nomega\n"
	tag := record(store, "f.txt", old, nil)
	current := "inserted\nalpha\nother\nomega\n"
	_, err := applyOne(t, store, map[string]string{"f.txt": current},
		"[f.txt#"+tag+"]\nPUT 2.=2:\n+changed\n")
	if err == nil || kindOf(err) != KindStaleTag {
		t.Fatalf("error = %v, want stale-tag refusal", err)
	}
}

func TestApplyDoesNotRecoverStaleFileOperations(t *testing.T) {
	for _, op := range []string{"REM", "MV moved.txt"} {
		t.Run(op, func(t *testing.T) {
			store := NewStore()
			old := "alpha\ntarget\nomega\n"
			tag := record(store, "f.txt", old, nil)
			current := "inserted\nalpha\ntarget\nomega\n"
			_, err := applyOne(t, store, map[string]string{"f.txt": current}, "[f.txt#"+tag+"]\n"+op)
			if err == nil || kindOf(err) != KindStaleTag {
				t.Fatalf("error = %v, want stale-tag refusal", err)
			}
		})
	}
}

func TestStaleRecoveryDoesNotBroadenSeenRanges(t *testing.T) {
	store := NewStore()
	old := "a\ntarget\nz\n"
	tag := record(store, "f.txt", old, []Span{{Start: 1, End: 3}})
	current := "a\nchanged\nz\n"
	_, err := applyOne(t, store, map[string]string{"f.txt": current},
		"[f.txt#"+tag+"]\nPUT 2.=2:\n+replacement\n")
	if err == nil || kindOf(err) != KindStaleTag {
		t.Fatalf("error = %v, want refusal because the snapshot's seen span no longer maps", err)
	}
}

func TestApplyRefusesAnUnseenLine(t *testing.T) {
	store := NewStore()
	text := "a\nb\nc\n"
	tag := record(store, "f.txt", text, []Span{{Start: 1, End: 1}})

	_, err := applyOne(t, store, map[string]string{"f.txt": text}, "[f.txt#"+tag+"]\nPUT 3.=3:\n+X\n")
	if err == nil {
		t.Fatal("an edit outside the displayed window was accepted")
	}
	if kindOf(err) != KindUnseenLines {
		t.Errorf("kind = %v, want %v", kindOf(err), KindUnseenLines)
	}
}

func TestApplyRefusesOverlapAndNoOp(t *testing.T) {
	store := NewStore()
	text := "a\nb\nc\nd\n"
	tag := record(store, "f.txt", text, nil)

	if _, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nPUT 1.=3:\n+x\nPUT 2.=4:\n+y\n"); err == nil {
		t.Error("overlapping spans were accepted")
	} else if kindOf(err) != KindOverlap {
		t.Errorf("kind = %v, want %v", kindOf(err), KindOverlap)
	}

	if _, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nPUT 1.=1:\n+a\n"); err == nil {
		t.Error("a byte-identical edit was accepted")
	} else if kindOf(err) != KindNoChange {
		t.Errorf("kind = %v, want %v", kindOf(err), KindNoChange)
	}
}

func TestApplyRefusesAnOutOfRangeAnchor(t *testing.T) {
	store := NewStore()
	text := "a\n"
	tag := record(store, "f.txt", text, nil)

	if _, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nPUT 9.=9:\n+x\n"); err == nil {
		t.Fatal("an out-of-range anchor was accepted")
	} else if kindOf(err) != KindOutOfRange {
		t.Errorf("kind = %v, want %v", kindOf(err), KindOutOfRange)
	}
}

// A block anchor resolves to the whole construct, which is the point of having
// a parser at all: the model names the opener it read.
func TestApplyBlockAnchorReplacesTheWholeFunction(t *testing.T) {
	store := NewStore()
	text := "package p\n\nfunc a() {\n\tone()\n}\n\nfunc b() {}\n"
	tag := record(store, "f.go", text, nil)

	results, err := applyOne(t, store, map[string]string{"f.go": text},
		"[f.go#"+tag+"]\nPUT 3*:\n+func a() {\n+\ttwo()\n+}\n")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := results[0].New; !strings.Contains(got, "two()") || strings.Contains(got, "one()") {
		t.Errorf("new = %q", got)
	}
	if !strings.Contains(results[0].New, "func b() {}") {
		t.Error("the block anchor ate the following function")
	}
}

func hasWarning(warnings []string, substr string) bool {
	for _, w := range warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}

func TestParseContaminationHints(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"apply_patch update", "*** Update File: a.ts\nPUT 2:\n+X", "apply_patch sentinel"},
		{"apply_patch add", "*** Add File: a.ts\n+X", "apply_patch sentinel"},
		{"unified diff hunk", "[a.ts#1A2B]\n@@ -1,3 +1,3 @@\nPUT 2:\n+X", "unified-diff hunk header"},
		{"bracketed @@ header", "[a.ts#1A2B]\n@@ fn foo @@\nPUT 2:\n+X", "`@@`-bracketed hunk header"},
		{"single bare number", "[a.ts#1A2B]\n2\n+B", "hunk headers need a verb"},
		{"bare range without colon", "[a.ts#1A2B]\n2 3\n+X", "Hunk headers need a verb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.input)
			if err == nil {
				t.Fatalf("expected error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestParseBareBodyAutoPipedAndBlanks(t *testing.T) {
	patch, section := parseOne(t, "[a.txt#1A2B]\nPUT 2.=3:\nfirst\n\nsecond\n\nPUT 5.=5:\nfinal")
	if !hasWarning(patch.Warnings, "Auto-prefixed bare body") {
		t.Fatalf("missing bare body warning: %+v", patch.Warnings)
	}
	if got := section.Ops[0].Body; len(got) != 3 || got[0] != "first" || got[1] != "" || got[2] != "second" {
		t.Fatalf("interior blank / trailing blank handling = %#v", got)
	}
	if got := section.Ops[1].Body; len(got) != 1 || got[0] != "final" {
		t.Fatalf("second op body = %#v", got)
	}

	// Uniform bare snapshot prefixes stripped once, numeric keyed literals preserved.
	_, sec2 := parseOne(t, "[a.txt#1A2B]\nPUT 2.=3:\n2:foo\n3:bar")
	if got := sec2.Ops[0].Body; len(got) != 2 || got[0] != "foo" || got[1] != "bar" {
		t.Fatalf("uniform bare prefix strip = %#v", got)
	}
	_, sec3 := parseOne(t, "[a.txt#1A2B]\nPUT 2.=3:\n1: \"one\",\n2: \"two\",")
	if got := sec3.Ops[0].Body; len(got) != 2 || got[0] != "1: \"one\"," || got[1] != "2: \"two\"," {
		t.Fatalf("numeric keyed literals corrupted = %#v", got)
	}
}

func TestParseMinusRowsAndMarkdownBullets(t *testing.T) {
	if _, err := Parse("[a.md#1A2B]\nPUT 2:\n-old"); err == nil || !strings.Contains(err.Error(), "`-` rows are not valid") {
		t.Fatalf("expected minus row rejection, got %v", err)
	}

	patch, section := parseOne(t, "[a.md#1A2B]\nPUT 2:\n- item\n  - nested")
	if !hasWarning(patch.Warnings, "bullet row") {
		t.Fatalf("expected bullet warning, got %+v", patch.Warnings)
	}
	if got := section.Ops[0].Body; len(got) != 2 || got[0] != "- item" || got[1] != "  - nested" {
		t.Fatalf("bullet body = %#v", got)
	}

	patch2, section2 := parseOne(t, "[a.md#1A2B]\nPUT 2:\n-old\n+new")
	if !hasWarning(patch2.Warnings, "Ignored unified-diff `-old`") {
		t.Fatalf("expected diff old warning, got %+v", patch2.Warnings)
	}
	if got := section2.Ops[0].Body; len(got) != 1 || got[0] != "new" {
		t.Fatalf("diff replacement body = %#v", got)
	}
}

func TestParseEmptyPutDeletesButEmptyInsertRejected(t *testing.T) {
	store := NewStore()
	text := "a\nb\nc\nd\n"
	tag := record(store, "f.txt", text, nil)
	patch, err := Parse("[f.txt#" + tag + "]\nPUT 2.=3:")
	if err != nil {
		t.Fatalf("empty PUT rejected: %v", err)
	}
	if !hasWarning(patch.Warnings, "empty `PUT` body as deletion") {
		t.Fatalf("missing empty PUT warning: %+v", patch.Warnings)
	}
	results, err := store.Apply(patch, func(string) (string, error) { return text, nil })
	if err != nil {
		t.Fatalf("apply empty PUT: %v", err)
	}
	if results[0].New != "a\nd\n" {
		t.Fatalf("empty PUT result = %q, want %q", results[0].New, "a\nd\n")
	}

	if _, err := Parse("[f.txt#" + tag + "]\nPUT >$:"); err == nil || !strings.Contains(err.Error(), "promises body rows") {
		t.Fatalf("expected empty insert error, got %v", err)
	}
}

func TestParseMalformedHeaderInsideHunkRejected(t *testing.T) {
	_, err := Parse("[a.txt#1A2B]\nPUT 2.=3:\n+ok\nPUT 789*=821:\n+more")
	if err == nil || !strings.Contains(err.Error(), "malformed header row") || !strings.Contains(err.Error(), "prefix the row with `+`") {
		t.Fatalf("expected malformed header error, got %v", err)
	}
}

func TestParseRangeLengthLimitAndHighLineNumbers(t *testing.T) {
	// Line number > 100,000 is allowed when range length <= 100,000.
	_, sec := parseOne(t, "[big.txt#1A2B]\nPUT 120000.=120005:\n+x")
	if sec.Ops[0].Start != 120000 || sec.Ops[0].End != 120005 {
		t.Fatalf("high line range = %+v", sec.Ops[0])
	}
	// Span > 100,000 is rejected by validateRange.
	if _, err := Parse("[big.txt#1A2B]\nPUT 1.=100001:\n+x"); err == nil || !strings.Contains(err.Error(), "maximum is 100000") {
		t.Fatalf("expected max expanded range error, got %v", err)
	}
	if _, err := Parse("[big.txt#1A2B]\nCUT 50.=100050"); err == nil || !strings.Contains(err.Error(), "maximum is 100000") {
		t.Fatalf("expected max expanded CUT range error, got %v", err)
	}
}

func TestParseAbortAndHarmlessCutColonAndBareRange(t *testing.T) {
	patch, sec := parseOne(t, "[a.txt#1A2B]\nPUT >1:\n+HELLO\n*** Abort\n[b.txt#2B3C]\nPUT >99:\n+never")
	if len(patch.Sections) != 1 || len(sec.Ops) != 1 || len(patch.Warnings) != 0 {
		t.Fatalf("abort patch = %+v", patch)
	}

	patchCut, _ := parseOne(t, "[a.txt#1A2B]\nCUT 2.=3:")
	if !hasWarning(patchCut.Warnings, "Ignored a trailing `:`") {
		t.Fatalf("expected cut colon warning: %+v", patchCut.Warnings)
	}

	patchBare, secBare := parseOne(t, "[a.txt#1A2B]\n2.=3:\n+X")
	if !hasWarning(patchBare.Warnings, "bare `N.=M:` header") || secBare.Ops[0].Start != 2 || secBare.Ops[0].End != 3 {
		t.Fatalf("bare range recovery = %+v, warnings=%+v", secBare, patchBare.Warnings)
	}
}

func kindOf(err error) ErrorKind {
	var refusal *Error
	if !errors.As(err, &refusal) || refusal == nil {
		return ""
	}
	return refusal.Kind
}
