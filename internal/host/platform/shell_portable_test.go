package platform

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func touchTestFile(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte("stub"), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestScanPortableShellDirEmptyOrMissing(t *testing.T) {
	t.Parallel()

	if got := scanPortableShellDir(filepath.Join(t.TempDir(), "does-not-exist"), "windows"); len(got) != 0 {
		t.Fatalf("missing dir returned %+v, want empty", got)
	}
	if got := scanPortableShellDir(t.TempDir(), "windows"); len(got) != 0 {
		t.Fatalf("empty dir returned %+v, want empty", got)
	}
}

func TestScanPortableShellDirWindowsLayouts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// 1. Single-file BusyBox.
	touchTestFile(t, filepath.Join(root, "busybox64u.exe"), 0o644)
	// 2. Wrapped PortableGit folder (unzipped with an extra wrapper directory).
	gitRoot := filepath.Join(root, "git-pkg", "PortableGit")
	touchTestFile(t, filepath.Join(gitRoot, "git-bash.exe"), 0o644)
	touchTestFile(t, filepath.Join(gitRoot, "bin", "bash.exe"), 0o644)
	touchTestFile(t, filepath.Join(gitRoot, "usr", "bin", "bash.exe"), 0o644)
	touchTestFile(t, filepath.Join(gitRoot, "mingw64", "bin", "git.exe"), 0o644)
	// 3. MSYS2 portable folder.
	touchTestFile(t, filepath.Join(root, "msys64", "usr", "bin", "msys-2.0.dll"), 0o644)
	touchTestFile(t, filepath.Join(root, "msys64", "usr", "bin", "bash.exe"), 0o644)
	touchTestFile(t, filepath.Join(root, "msys64", "usr", "bin", "zsh.exe"), 0o644)
	// 4. Cygwin portable folder.
	touchTestFile(t, filepath.Join(root, "cygwin64", "bin", "cygwin1.dll"), 0o644)
	touchTestFile(t, filepath.Join(root, "cygwin64", "bin", "bash.exe"), 0o644)
	// 5. PowerShell 7 portable folder.
	touchTestFile(t, filepath.Join(root, "pwsh7", "pwsh.exe"), 0o644)
	// 6. Terminal-only Nushell.
	touchTestFile(t, filepath.Join(root, "nu.exe"), 0o644)
	// Non-shell files should be ignored.
	touchTestFile(t, filepath.Join(root, "README.txt"), 0o644)

	got := scanPortableShellDir(root, "windows")
	byName := make(map[string]ShellOption, len(got))
	for _, opt := range got {
		byName[opt.Name] = opt
	}

	wantEntries := []struct {
		name       string
		suffix     string
		acceptable bool
	}{
		{"BusyBox (Portable)", "busybox64u.exe", true},
		{"Git Bash (Portable)", filepath.Join("PortableGit", "bin", "bash.exe"), true},
		{"MSYS2 Bash (Portable)", filepath.Join("msys64", "usr", "bin", "bash.exe"), true},
		{"MSYS2 Zsh (Portable)", filepath.Join("msys64", "usr", "bin", "zsh.exe"), true},
		{"Cygwin Bash (Portable)", filepath.Join("cygwin64", "bin", "bash.exe"), true},
		{"PowerShell 7 (Portable)", filepath.Join("pwsh7", "pwsh.exe"), true},
		{"Nushell (Portable)", "nu.exe", false},
	}

	if len(got) != len(wantEntries) {
		t.Fatalf("scanPortableShellDir returned %d entries (%+v), want %d", len(got), got, len(wantEntries))
	}
	for _, want := range wantEntries {
		opt, ok := byName[want.name]
		if !ok {
			t.Fatalf("missing expected shell %q in %+v", want.name, got)
		}
		if !strings.HasSuffix(opt.Path, want.suffix) {
			t.Errorf("%s path = %q, want suffix %q", want.name, opt.Path, want.suffix)
		}
		if opt.Acceptable != want.acceptable {
			t.Errorf("%s acceptable = %v, want %v", want.name, opt.Acceptable, want.acceptable)
		}
	}

	// Verify BusyBox command invocation uses "sh -c <cmd>".
	busybox := shellFromPath(byName["BusyBox (Portable)"].Path)
	if busybox.Kind != ShellBusyBox {
		t.Fatalf("busybox.Kind = %q, want %q", busybox.Kind, ShellBusyBox)
	}
	_, args := busybox.Command("echo hello")
	if !slices.Equal(args, []string{"sh", "-c", "echo hello"}) {
		t.Fatalf("busybox.Command args = %v, want [sh -c echo hello]", args)
	}
}

func TestScanPortableShellDirDisambiguatesDuplicateLabels(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	touchTestFile(t, filepath.Join(root, "bb-old", "busybox.exe"), 0o644)
	touchTestFile(t, filepath.Join(root, "bb-new", "busybox64u.exe"), 0o644)

	got := scanPortableShellDir(root, "windows")
	if len(got) != 2 {
		t.Fatalf("got %d entries (%+v), want 2", len(got), got)
	}
	names := []string{got[0].Name, got[1].Name}
	if !slices.Contains(names, "BusyBox (Portable: bb-new)") || !slices.Contains(names, "BusyBox (Portable: bb-old)") {
		t.Fatalf("unexpected disambiguated names: %v", names)
	}
}

func TestScanPortableShellDirUnixRequiresExecutableBit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	touchTestFile(t, filepath.Join(root, "busybox"), 0o755)
	touchTestFile(t, filepath.Join(root, "bash"), 0o644) // not executable -> skipped

	got := scanPortableShellDir(root, "linux")
	if len(got) != 1 || got[0].Name != "BusyBox (Portable)" {
		t.Fatalf("got %+v, want only executable BusyBox", got)
	}
}

func TestApplyShellEnvPrependsPortableDirs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	gitRoot := filepath.Join(root, "PortableGit")
	bashPath := filepath.Join(gitRoot, "bin", "bash.exe")
	touchTestFile(t, bashPath, 0o755)
	touchTestFile(t, filepath.Join(gitRoot, "usr", "bin", "grep.exe"), 0o755)
	touchTestFile(t, filepath.Join(gitRoot, "mingw64", "bin", "git.exe"), 0o755)
	touchTestFile(t, filepath.Join(gitRoot, "cmd", "git.exe"), 0o755)

	// Case-insensitive "Path=" (Windows style) is updated in-place without duplicating PATH.
	baseEnv := []string{"FOO=bar", "Path=/usr/bin"}
	updated := applyShellEnvForRoot(baseEnv, bashPath, root, ';')
	if len(updated) != 2 {
		t.Fatalf("expected 2 env entries, got %v", updated)
	}
	if !strings.HasPrefix(updated[1], "Path=") {
		t.Fatalf("expected preserved Path= key, got %q", updated[1])
	}
	parts := strings.Split(strings.TrimPrefix(updated[1], "Path="), ";")
	for _, wantDir := range []string{
		filepath.Join(gitRoot, "bin"),
		filepath.Join(gitRoot, "usr", "bin"),
		filepath.Join(gitRoot, "mingw64", "bin"),
		filepath.Join(gitRoot, "cmd"),
		root,
		"/usr/bin",
	} {
		if !slices.Contains(parts, wantDir) {
			t.Errorf("Path missing %q in %v", wantDir, parts)
		}
	}

	// Host shells outside data/shell/ must not alter env.
	untouched := applyShellEnvForRoot(baseEnv, "/bin/bash", root, ':')
	if !slices.Equal(untouched, baseEnv) {
		t.Fatalf("non-portable shell mutated env: %v", untouched)
	}
}
