package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLinkedCheckoutIdentity(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	main := filepath.Join(base, "main")
	linked := filepath.Join(base, "linked checkout")
	if err := os.Mkdir(main, 0755); err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(main, "init", "-q")
	git(main, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base")
	git(main, "worktree", "add", "--detach", linked)
	sub := filepath.Join(linked, "pkg")
	nested := filepath.Join(linked, "nested")
	plain := filepath.Join(base, "plain")
	for _, dir := range []string{sub, nested, plain} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	git(nested, "init", "-q")
	for _, tc := range []struct{ dir, canonical, vcs string }{{main, main, "git"}, {linked, main, "git"}, {sub, main, "git"}, {nested, nested, "git"}, {plain, plain, ""}} {
		got, err := ResolveDirectory(tc.dir)
		if err != nil || got.Directory != tc.dir || got.Canonical != tc.canonical || got.Vcs != tc.vcs {
			t.Errorf("%s: %+v, %v; want canonical %s vcs %s", tc.dir, got, err, tc.canonical, tc.vcs)
		}
	}
}

func TestSamePathForOS(t *testing.T) {
	t.Parallel()

	if !samePathForOS(`C:\Users\Alice\Repo`, `c:\users\alice\repo`, "windows") {
		t.Fatal("expected case-insensitive match on windows")
	}
	if samePathForOS("/tmp/Alice/Repo", "/tmp/alice/repo", "linux") {
		t.Fatal("expected case-sensitive mismatch on linux")
	}
	if !samePathForOS("/tmp/repo/", "/tmp/repo", "linux") {
		t.Fatal("expected cleaned paths to match on linux")
	}
}
