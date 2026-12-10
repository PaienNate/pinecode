package hashline

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRelocateLinesTracksMovedChangedRemoved(t *testing.T) {
	previous := "a\nb\nc\nd\ne\nf\n"
	current := "a\nx\ny\nb\nc\nD\ne\nf\n"
	got := relocateLines(previous, current, []int{1, 2, 4, 6})
	want := []relocation{
		{relocExact, 1},
		{relocExact, 4},
		{relocChanged, 6},
		{relocExact, 8},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("relocate[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	// Removed line bracketed by neighbors.
	gotRemoved := relocateLines("a\nb\nc\nd\ne\n", "x\ny\na\nb\nd\ne\n", []int{3})
	if len(gotRemoved) != 1 || gotRemoved[0] != (relocation{relocRemoved, 5}) {
		t.Fatalf("removed reloc = %+v, want {Removed 5}", gotRemoved)
	}

	// Trailing line removed before final newline.
	gotTail := relocateLines("a\nb\nc\n", "a\nb\n", []int{3})
	if len(gotTail) != 1 || gotTail[0] != (relocation{relocRemoved, 2}) {
		t.Fatalf("trailing removed reloc = %+v, want {Removed 2}", gotTail)
	}
}

func TestRecoveryContextPreservedRejectsCrossConstructMapping(t *testing.T) {
	store := NewStore()
	old := strings.Join([]string{
		"package p",
		"",
		"func alpha() int {",
		"\treturn 1",
		"}",
		"",
		"func beta() int {",
		"\treturn 2",
		"}",
		"",
	}, "\n")
	tag := store.Record("sample.go", old, nil)

	// alpha's signature changed to gamma, shifting line 4 down by 1 with identical neighbors.
	current := strings.Join([]string{
		"package p",
		"",
		"// comment",
		"func gamma() int {",
		"\treturn 1",
		"}",
		"",
		"func beta() int {",
		"\treturn 2",
		"}",
		"",
	}, "\n")

	_, err := applyOne(t, store, map[string]string{"sample.go": current},
		"[sample.go#"+tag+"]\nPUT 4.=4:\n+\treturn 42\n")
	if err == nil || kindOf(err) != KindStaleTag {
		t.Fatalf("expected stale rejection when enclosing construct changed, got %v", err)
	}
}

func TestRecoveryAimedAtAuthoredLinesRefusesShiftedReplay(t *testing.T) {
	store := NewStore()
	old := strings.Join([]string{
		"const headerBanner = \"welcome\";",
		"const targetSettingValue = 100;",
		"const footerBanner = \"goodbye\";",
		"",
	}, "\n")
	tag := store.Record("cfg.ts", old, nil)

	// Two lines inserted at top; line 2 in current is now `const newFeatureFlag = false;`
	// while `targetSettingValue` moved to line 4.
	current := strings.Join([]string{
		"const firstInserted = true;",
		"const newFeatureFlag = false;",
		"const headerBanner = \"welcome\";",
		"const targetSettingValue = 100;",
		"const footerBanner = \"goodbye\";",
		"",
	}, "\n")

	// Model authored line 2 using current untagged line numbers (`newFeatureFlag`),
	// paired with the stale tag. Shifting to line 4 would overwrite `targetSettingValue`!
	_, err := applyOne(t, store, map[string]string{"cfg.ts": current},
		"[cfg.ts#"+tag+"]\nPUT 2.=2:\n+const newFeatureFlag = true;\n")
	if err == nil || kindOf(err) != KindStaleTag {
		t.Fatalf("expected stale rejection for edit aimed at authored lines, got %v", err)
	}
}

func TestMismatchReplyPrintsContextAndRecordsProvenance(t *testing.T) {
	store := NewStore()
	var oldLines []string
	for i := 1; i <= 20; i++ {
		oldLines = append(oldLines, fmt.Sprintf("line-%02d", i))
	}
	old := strings.Join(oldLines, "\n") + "\n"
	tag := store.Record("f.txt", old, nil)

	// Insert 3 lines at top AND rewrite line 10 so recovery refuses and returns a mismatch.
	currentLines := append([]string{"ins-1", "ins-2", "ins-3"}, oldLines...)
	currentLines[12] = "line-10-rewritten" // old line 10 is now at 1-based line 13
	current := strings.Join(currentLines, "\n") + "\n"

	_, err := applyOne(t, store, map[string]string{"f.txt": current},
		"[f.txt#"+tag+"]\nPUT 10.=10:\n+updated\n")
	if err == nil || kindOf(err) != KindStaleTag {
		t.Fatalf("expected stale tag error, got %v", err)
	}
	var refusal *Error
	if !errors.As(err, &refusal) {
		t.Fatalf("expected *Error, got %T", err)
	}
	actualTag := Tag(current)
	if refusal.Current != actualTag {
		t.Fatalf("refusal.Current = %q, want %q", refusal.Current, actualTag)
	}
	if !strings.Contains(refusal.Msg, "#"+actualTag) || !strings.Contains(refusal.Msg, "13:line-10-rewritten") {
		t.Fatalf("mismatch reply missing current tag or context:\n%s", refusal.Msg)
	}

	// Retrying under actualTag for line 13 (displayed in mismatch reply) succeeds without re-read!
	res, err := applyOne(t, store, map[string]string{"f.txt": current},
		"[f.txt#"+actualTag+"]\nPUT 13.=13:\n+updated\n")
	if err != nil {
		t.Fatalf("retry on displayed mismatch row failed: %v", err)
	}
	if !strings.Contains(res[0].New, "updated\n") {
		t.Fatalf("unexpected retry result: %q", res[0].New)
	}

	// Meanwhile, an undisplayed line (e.g. line 1) on a fresh mismatch-recorded tag stays guarded!
	store2 := NewStore()
	tag2 := store2.Record("f.txt", old, nil)
	_, _ = applyOne(t, store2, map[string]string{"f.txt": current},
		"[f.txt#"+tag2+"]\nPUT 10.=10:\n+updated\n")
	_, errUnseen := applyOne(t, store2, map[string]string{"f.txt": current},
		"[f.txt#"+actualTag+"]\nPUT 1.=1:\n+hacked\n")
	if errUnseen == nil || kindOf(errUnseen) != KindUnseenLines {
		t.Fatalf("expected unseen guard for non-displayed line 1, got %v", errUnseen)
	}
}

func TestTagFromOtherFileRejectedWithOriginPaths(t *testing.T) {
	store := NewStore()
	text := "identical\ncontent\n"
	tag := store.Record("worktree-a/f.txt", text, nil)

	// Identical content in another file that was never read in this session.
	_, err := applyOne(t, store, map[string]string{"worktree-b/f.txt": text},
		"[worktree-b/f.txt#"+tag+"]\nPUT 1.=1:\n+changed\n")
	if err == nil || kindOf(err) != KindOtherFileTag {
		t.Fatalf("expected KindOtherFileTag, got %v", err)
	}
	if !strings.Contains(err.Error(), "worktree-a/f.txt") {
		t.Fatalf("other-file error did not name origin path: %s", err.Error())
	}

	// Different content in another file with tag from worktree-a: must NOT record resend provenance.
	other := "different\ncontent\n"
	_, err2 := applyOne(t, store, map[string]string{"worktree-c/f.txt": other},
		"[worktree-c/f.txt#"+tag+"]\nPUT 1.=1:\n+changed\n")
	if err2 == nil || kindOf(err2) != KindOtherFileTag || !strings.Contains(err2.Error(), "worktree-a/f.txt") {
		t.Fatalf("expected KindOtherFileTag naming worktree-a/f.txt, got %v", err2)
	}
	if _, _, ok := store.Lookup("worktree-c/f.txt", Tag(other)); ok {
		t.Fatal("other-file tag rejection recorded resend provenance for unread file")
	}
}

func TestIdenticalNoopEscalatesOnThirdAttempt(t *testing.T) {
	store := NewStore()
	text := "one\ntwo\nthree\n"
	tag := store.Record("f.txt", text, nil)
	payload := "[f.txt#" + tag + "]\nPUT 2.=2:\n+two\n"

	for attempt := 1; attempt <= 2; attempt++ {
		_, err := applyOne(t, store, map[string]string{"f.txt": text}, payload)
		if err == nil || kindOf(err) != KindNoChange {
			t.Fatalf("attempt %d: got %v, want KindNoChange", attempt, err)
		}
		if strings.Contains(err.Error(), "STOP.") {
			t.Fatalf("attempt %d escalated too early: %s", attempt, err.Error())
		}
	}

	_, err := applyOne(t, store, map[string]string{"f.txt": text}, payload)
	if err == nil || kindOf(err) != KindNoChange {
		t.Fatalf("attempt 3: got %v, want KindNoChange", err)
	}
	if !strings.Contains(err.Error(), "STOP.") || !strings.Contains(err.Error(), "3 times in a row") {
		t.Fatalf("attempt 3 did not escalate: %s", err.Error())
	}
}

func TestUnseenLinesRevealCapAndWideLineRaw(t *testing.T) {
	// <= 40 unseen lines: revealed inline and marked seen so retry succeeds.
	store := NewStore()
	text := "a\nb\nc\nd\n"
	tag := store.Record("f.txt", text, []Span{{Start: 1, End: 1}})

	_, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nPUT 3.=4:\n+C\n+D\n")
	if err == nil || kindOf(err) != KindUnseenLines {
		t.Fatalf("expected unseen rejection, got %v", err)
	}
	if !strings.Contains(err.Error(), "3:c") || !strings.Contains(err.Error(), "4:d") {
		t.Fatalf("unseen error did not reveal lines:\n%s", err.Error())
	}
	// Retry succeeds immediately because lines 3-4 were revealed!
	res, err := applyOne(t, store, map[string]string{"f.txt": text},
		"[f.txt#"+tag+"]\nPUT 3.=4:\n+C\n+D\n")
	if err != nil || res[0].New != "a\nb\nC\nD\n" {
		t.Fatalf("retry after reveal failed: res=%+v err=%v", res, err)
	}

	// > 40 unseen lines: truncated at 40 and NOT marked seen.
	var bigLines []string
	for i := 1; i <= 60; i++ {
		bigLines = append(bigLines, fmt.Sprintf("row-%d", i))
	}
	bigText := strings.Join(bigLines, "\n") + "\n"
	bigStore := NewStore()
	bigTag := bigStore.Record("big.txt", bigText, []Span{{Start: 1, End: 1}})
	_, errBig := applyOne(t, bigStore, map[string]string{"big.txt": bigText},
		"[big.txt#"+bigTag+"]\nPUT 2.=50:\n+x\n")
	if errBig == nil || kindOf(errBig) != KindUnseenLines || !strings.Contains(errBig.Error(), "first 40 of 49") {
		t.Fatalf("expected truncated reveal at 40, got %v", errBig)
	}
	snap, _, _ := bigStore.Lookup("big.txt", bigTag)
	if bigStore.Covers(snap, 2, 50) {
		t.Fatal("truncated unseen reveal marked lines as seen")
	}

	// Wide unseen line (>512 columns): asks for `:raw` and does not reveal.
	wideText := "short\n" + strings.Repeat("x", 600) + "\n"
	wideStore := NewStore()
	wideTag := wideStore.Record("wide.txt", wideText, []Span{{Start: 1, End: 1}})
	_, errWide := applyOne(t, wideStore, map[string]string{"wide.txt": wideText},
		"[wide.txt#"+wideTag+"]\nPUT 2.=2:\n+fixed\n")
	if errWide == nil || kindOf(errWide) != KindUnseenLines || !strings.Contains(errWide.Error(), ":raw") {
		t.Fatalf("expected :raw refusal for wide unseen line, got %v", errWide)
	}
}

func TestHeadInsertStillAppliesAcrossStaleTag(t *testing.T) {
	store := NewStore()
	old := "a\nb\n"
	tag := store.Record("f.txt", old, nil)
	current := "changed\nb\n"

	res, err := applyOne(t, store, map[string]string{"f.txt": current},
		"[f.txt#"+tag+"]\nPUT <1:\n+banner\n")
	if err != nil {
		t.Fatalf("head insert across stale tag failed: %v", err)
	}
	if res[0].New != "banner\nchanged\nb\n" {
		t.Fatalf("new = %q", res[0].New)
	}
	if !hasWarning(res[0].Warnings, "head/tail position is content-independent") {
		t.Fatalf("expected head/tail drift warning, got %+v", res[0].Warnings)
	}
}

func TestStaleTagUnseenLinesRevealRecordsUnderCurrentTag(t *testing.T) {
	store := NewStore()
	old := strings.Join([]string{
		"package p",
		"",
		"func alpha() int {",
		"\treturn 1",
		"}",
		"",
		"func beta() int {",
		"\treturn 2",
		"}",
		"",
	}, "\n")
	// Only lines 1..3 were shown to the model (opener of alpha, not its body/closing brace).
	oldTag := store.Record("sample.go", old, []Span{{Start: 1, End: 3}})

	// Prepend 3 comment lines so alpha shifts down by +3 (lines 6..8 in current).
	current := strings.Join([]string{
		"// header 1",
		"// header 2",
		"// header 3",
		"package p",
		"",
		"func alpha() int {",
		"\treturn 1",
		"}",
		"",
		"func beta() int {",
		"\treturn 2",
		"}",
		"",
	}, "\n")
	actualTag := Tag(current)

	// Block edit on old line 3 remaps to line 6..8, where 7..8 were never shown.
	_, err := applyOne(t, store, map[string]string{"sample.go": current},
		"[sample.go#"+oldTag+"]\nPUT 3*:\n+func alpha() int {\n+\treturn 42\n+}\n")
	if err == nil || kindOf(err) != KindUnseenLines {
		t.Fatalf("expected KindUnseenLines, got %v", err)
	}
	var refusal *Error
	if !errors.As(err, &refusal) {
		t.Fatalf("expected *Error, got %T", err)
	}
	if refusal.Current != actualTag {
		t.Fatalf("refusal.Current = %q, want %q", refusal.Current, actualTag)
	}
	if !strings.Contains(refusal.Msg, "[sample.go#"+actualTag+"]") {
		t.Fatalf("unseen reply missing current tag header:\n%s", refusal.Msg)
	}

	// Old snapshot must NOT have been polluted with current-file line numbers (7..8).
	oldSnap, _, ok := store.Lookup("sample.go", oldTag)
	if !ok {
		t.Fatal("old snapshot disappeared")
	}
	if store.Covers(oldSnap, 7, 8) {
		t.Fatalf("old snapshot was polluted with current-text spans: %+v", oldSnap.Seen)
	}

	// Retrying under actualTag against an unrevealed out-of-window line (line 11) must STILL be refused.
	_, errStillUnseen := applyOne(t, store, map[string]string{"sample.go": current},
		"[sample.go#"+actualTag+"]\nPUT 11.=11:\n+\treturn 99\n")
	if errStillUnseen == nil || kindOf(errStillUnseen) != KindUnseenLines {
		t.Fatalf("expected unrevealed line 11 to stay guarded, got %v", errStillUnseen)
	}

	// Retrying under actualTag on the revealed lines (7..8) succeeds.
	res, err := applyOne(t, store, map[string]string{"sample.go": current},
		"[sample.go#"+actualTag+"]\nPUT 7.=7:\n+\treturn 42\n")
	if err != nil {
		t.Fatalf("retry on revealed line 7 under actualTag failed: %v", err)
	}
	if !strings.Contains(res[0].New, "\treturn 42\n") {
		t.Fatalf("unexpected retry output:\n%s", res[0].New)
	}
}

func TestBatchFailureDoesNotIncrementNoopCounter(t *testing.T) {
	store := NewStore()
	textA := "one\ntwo\nthree\n"
	textB := "alpha\nbeta\n"
	tagA := store.Record("a.txt", textA, nil)
	tagB := store.Record("b.txt", textB, nil)

	files := map[string]string{"a.txt": textA, "b.txt": textB}
	// Two multi-file batches where a.txt is a no-op and b.txt has an out-of-range error.
	badBatch := "[a.txt#" + tagA + "]\nPUT 2.=2:\n+two\n[b.txt#" + tagB + "]\nPUT 99.=99:\n+bad\n"
	for i := range 2 {
		_, err := applyOne(t, store, files, badBatch)
		if err == nil || kindOf(err) != KindOutOfRange {
			t.Fatalf("batch %d: got %v, want KindOutOfRange", i+1, err)
		}
	}

	// The first real no-op must NOT escalate to the 3rd-attempt STOP warning.
	_, err := applyOne(t, store, files, "[a.txt#"+tagA+"]\nPUT 2.=2:\n+two\n")
	if err == nil || kindOf(err) != KindNoChange {
		t.Fatalf("real noop: got %v, want KindNoChange", err)
	}
	if strings.Contains(err.Error(), "STOP.") {
		t.Fatalf("failed batches polluted noop counter and triggered premature STOP: %s", err.Error())
	}
}

func TestOrderSpansAllowsInsertBeforeReplacementInEitherOrder(t *testing.T) {
	text := "one\ntwo\nthree\nfour\n"

	for _, payload := range []string{
		"PUT <2:\n+inserted\nPUT 2.=3:\n+TWO\n+THREE\n",
		"PUT 2.=3:\n+TWO\n+THREE\nPUT <2:\n+inserted\n",
		"PUT 2.=3:\n+TWO\n+THREE\nPUT >1:\n+inserted\n",
	} {
		store := NewStore()
		tag := store.Record("f.txt", text, nil)
		res, err := applyOne(t, store, map[string]string{"f.txt": text}, "[f.txt#"+tag+"]\n"+payload)
		if err != nil {
			t.Fatalf("payload %q failed: %v", payload, err)
		}
		want := "one\ninserted\nTWO\nTHREE\nfour\n"
		if res[0].New != want {
			t.Fatalf("payload %q = %q, want %q", payload, res[0].New, want)
		}
	}
}

func TestNoteSeenSkipsUnrestrictedVersion(t *testing.T) {
	store := NewStore()
	text := "a\nb\nc\n"
	tag := store.Record("f.txt", text, nil)
	store.NoteSeen("f.txt", tag, []Span{{Start: 1, End: 1}})
	snap, _, ok := store.Lookup("f.txt", tag)
	if !ok {
		t.Fatal("snapshot missing")
	}
	if snap.Restricted || len(snap.Seen) != 0 {
		t.Fatalf("unrestricted snapshot accumulated dead seen spans: %+v", snap)
	}
}
