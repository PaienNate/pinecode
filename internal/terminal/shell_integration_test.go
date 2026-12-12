package terminal

import "testing"

func TestParseOSCWorkingDir(t *testing.T) {
	t.Parallel()

	cwd, ok := parseOSCWorkingDir([]byte("hello \x1b]633;P;Cwd=/home/dev/project\x07 prompt> "))
	if !ok || cwd != "/home/dev/project" {
		t.Fatalf("expected /home/dev/project, got %q (ok=%v)", cwd, ok)
	}

	// ST terminator and multiple updates: latest wins.
	cwd, ok = parseOSCWorkingDir([]byte("\x1b]633;P;Cwd=/tmp/a\x1b\\\x1b]633;P;Cwd=/tmp/b\x07"))
	if !ok || cwd != "/tmp/b" {
		t.Fatalf("expected latest /tmp/b, got %q (ok=%v)", cwd, ok)
	}

	// OSC 7 file URL with percent-encoding.
	cwd, ok = parseOSCWorkingDir([]byte("\x1b]7;file://myhost/home/dev/my%20repo\x07"))
	if !ok || cwd != "/home/dev/my repo" {
		t.Fatalf("expected /home/dev/my repo, got %q (ok=%v)", cwd, ok)
	}

	// Non-CWD chunk returns false.
	if cwd, ok := parseOSCWorkingDir([]byte("plain terminal text")); ok || cwd != "" {
		t.Fatalf("expected no CWD, got %q", cwd)
	}
}
