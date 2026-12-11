package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadScopedFollowsSymlinks(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "skills")
	targetDir := filepath.Join(base, "external", "linked-dir-skill")
	targetFile := filepath.Join(base, "external", "linked-file.md")

	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(targetDir, "SKILL.md"),
		[]byte("---\nname: linked-dir\ndescription: skill via directory symlink\n---\n\nDirectory body\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		targetFile,
		[]byte("---\nname: linked-file\ndescription: skill via file symlink\n---\n\nFile body\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(targetDir, filepath.Join(root, "linked-dir-skill")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(targetFile, filepath.Join(root, "linked-file.md")); err != nil {
		t.Fatalf("symlink file: %v", err)
	}
	if err := os.Symlink(filepath.Join(base, "does-not-exist"), filepath.Join(root, "broken-link")); err != nil {
		t.Fatalf("symlink broken: %v", err)
	}

	got := LoadScoped([]Root{{Dir: root, Scope: ScopeGlobal}})
	if len(got) != 2 {
		t.Fatalf("loaded %d skills (%+v), want 2", len(got), Names(got))
	}
	dirSkill, ok := Find(got, "linked-dir")
	if !ok || dirSkill.Scope != ScopeGlobal || dirSkill.Content != "Directory body" {
		t.Fatalf("unexpected linked-dir skill: %+v (ok=%v)", dirSkill, ok)
	}
	fileSkill, ok := Find(got, "linked-file")
	if !ok || fileSkill.Scope != ScopeGlobal || fileSkill.Content != "File body" {
		t.Fatalf("unexpected linked-file skill: %+v (ok=%v)", fileSkill, ok)
	}
}
