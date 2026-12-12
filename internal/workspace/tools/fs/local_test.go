package fs

import (
	"os"
	"path/filepath"
	"testing"

	"auth/internal/workspace/tooling"
)

// local:// is the scheme planning artifacts live under. It has to resolve
// inside the session root, or two sessions planning at once overwrite each
// other, and it has to be reachable from every file tool rather than one.

func TestResolveLocalStaysInsideTheRoot(t *testing.T) {
	root := t.TempDir()

	if got, err := ResolveLocal("local://a-plan.md", root); err != nil || got != filepath.Join(root, "a-plan.md") {
		t.Errorf("resolve = %q, %v", got, err)
	}
	if got, err := ResolveLocal("local://", root); err != nil || got != root {
		t.Errorf("bare scheme = %q, %v", got, err)
	}
	for _, path := range []string{"local://../outside.md", "local://nested/../../outside.md"} {
		if _, err := ResolveLocal(path, root); err == nil {
			t.Errorf("escaping path %q was accepted", path)
		}
	}
}

func TestResolveLocalRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	if err := os.Symlink(external, filepath.Join(root, "outside")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := ResolveLocal("local://outside/file.txt", root); err == nil {
		t.Fatal("path through an external symlink was accepted")
	}
}

func TestResolveToolPathHandlesBothSchemes(t *testing.T) {
	env := &tooling.Env{CWD: "/work", LocalDir: "/tmp/sess"}

	got, err := ResolveToolPath("src/main.go", env)
	if err != nil || got != filepath.Join("/work", "src/main.go") {
		t.Errorf("relative = %q, %v", got, err)
	}
	got, err = ResolveToolPath("local://p-plan.md", env)
	if err != nil || got != filepath.Join("/tmp/sess", "p-plan.md") {
		t.Errorf("local = %q, %v", got, err)
	}
}

func TestResolveLocalRejectsDanglingSymlinkEscape(t *testing.T) {
	for _, suffix := range []string{"", "/file.txt"} {
		t.Run(suffix, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(t.TempDir(), "missing")
			if err := os.Symlink(target, filepath.Join(root, "outside")); err != nil {
				t.Fatal(err)
			}
			if got, err := ResolveLocal("local://outside"+suffix, root); err == nil {
				t.Fatalf("dangling external symlink accepted: %s", got)
			}
		})
	}
}

func TestResolveLocalAllowsMissingDirectories(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, "new", "nested", "file.txt")
	if got, err := ResolveLocal("local://new/nested/file.txt", root); err != nil || got != want {
		t.Fatalf("resolve = %q, %v; want %q", got, err, want)
	}
}

// A session with no local root must say so rather than resolving into the cwd.
func TestResolveToolPathRefusesLocalWithoutARoot(t *testing.T) {
	if _, err := ResolveToolPath("local://x.md", &tooling.Env{CWD: "/work"}); err == nil {
		t.Fatal("local:// resolved with no root")
	}
}

// The guard is what makes plan mode mean something: a model that could edit the
// tree while planning would be implementing.
func TestCheckWritableRefusesTheTreeWhilePlanning(t *testing.T) {
	env := &tooling.Env{PlanMode: true, LocalDir: "/tmp/sess"}

	if err := CheckWritable("src/main.go", env); err == nil {
		t.Error("a working-tree write was allowed in plan mode")
	}
	if err := CheckWritable("local://p-plan.md", env); err != nil {
		t.Errorf("the plan file was refused: %v", err)
	}
	if err := CheckWritable("src/main.go", &tooling.Env{}); err != nil {
		t.Errorf("a write outside plan mode was refused: %v", err)
	}
}

func TestIsLocal(t *testing.T) {
	if !IsLocal("local://x") || IsLocal("/work/x") {
		t.Error("IsLocal misclassifies")
	}
}
