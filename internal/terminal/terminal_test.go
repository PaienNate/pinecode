package terminal

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestResizeSequenceSameSizeNudge(t *testing.T) {
	t.Parallel()

	linuxSeq := resizeSequence("linux", 100, 30, 100, 30)
	if len(linuxSeq) != 2 || linuxSeq[0].rows != 31 || linuxSeq[1].rows != 30 {
		t.Fatalf("unexpected linux nudge sequence: %+v", linuxSeq)
	}
	winSeq := resizeSequence("windows", 100, 30, 100, 30)
	if len(winSeq) != 1 || winSeq[0].rows != 30 {
		t.Fatalf("unexpected windows resize sequence: %+v", winSeq)
	}
}

func TestManagerCreateWriteScrollbackResizeAndDelete(t *testing.T) {
	t.Parallel()

	mgr := NewManager(ManagerConfig{})
	defer mgr.Shutdown()

	dir := t.TempDir()
	sess, err := mgr.Create(context.Background(), CreateParams{
		Directory: dir,
		Title:     "Test Shell",
		Cols:      100,
		Rows:      30,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	_, events, unsub := sess.Subscribe()
	defer unsub()

	if _, err := sess.Write([]byte("echo hello-pinecode-pty\r")); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	var buf bytes.Buffer
	deadline := time.After(5 * time.Second)
	for !strings.Contains(buf.String(), "hello-pinecode-pty") {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("event channel closed early; output=%q", buf.String())
			}
			if ev.Kind == EventData {
				buf.Write(ev.Data)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for PTY echo; output=%q", buf.String())
		}
	}

	// Same-size resize & different-size resize both succeed cleanly.
	if err := sess.Resize(100, 30); err != nil {
		t.Fatalf("same-size Resize failed: %v", err)
	}
	if err := sess.Resize(120, 40); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}

	// Second subscriber receives buffered scrollback containing our echo.
	history, _, unsub2 := sess.Subscribe()
	defer unsub2()
	var replay bytes.Buffer
	for _, chunk := range history {
		replay.Write(chunk)
	}
	if !strings.Contains(replay.String(), "hello-pinecode-pty") {
		t.Fatalf("scrollback replay missing echo: %q", replay.String())
	}

	// Rename + List + Delete.
	renamed, err := mgr.Rename(sess.Snapshot().ID, "Renamed Shell")
	if err != nil || renamed.Title != "Renamed Shell" {
		t.Fatalf("Rename failed: snap=%+v err=%v", renamed, err)
	}
	list := mgr.List(dir)
	if len(list) != 1 || list[0].Title != "Renamed Shell" {
		t.Fatalf("List unexpected: %+v", list)
	}
	if _, err := mgr.Delete(sess.Snapshot().ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if got := mgr.List(dir); len(got) != 0 {
		t.Fatalf("expected empty list after delete, got %+v", got)
	}
}
