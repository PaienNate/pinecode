package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const defaultPortableShellDir = "./data/shell"

// DefaultPortableShellDir returns the directory scanned for drop-in portable
// shells (such as BusyBox, PortableGit, MSYS2, or PowerShell 7 ZIP). Operators
// can override it via PINECODE_SHELL_DIR; otherwise it defaults to ./data/shell.
func DefaultPortableShellDir() string {
	if explicit := strings.TrimSpace(os.Getenv("PINECODE_SHELL_DIR")); explicit != "" {
		return explicit
	}
	return defaultPortableShellDir
}

// PortableShells scans DefaultPortableShellDir() for portable shells dropped in
// by the operator. When the directory does not exist or contains no recognized
// shells, it returns nil so host shell discovery proceeds normally.
func PortableShells() []ShellOption {
	return scanPortableShellDir(DefaultPortableShellDir(), runtime.GOOS)
}

type portableCandidate struct {
	option ShellOption
	folder string
}

func scanPortableShellDir(rootDir, goos string) []ShellOption {
	rootDir = strings.TrimSpace(rootDir)
	if rootDir == "" {
		return nil
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil
	}
	info, err := os.Stat(absRoot) // #nosec G703 -- configured portable shell directory
	if err != nil || !info.IsDir() {
		return nil
	}

	entries, err := os.ReadDir(absRoot) // #nosec G703 -- configured portable shell directory
	if err != nil || len(entries) == 0 {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})

	candidates := make([]portableCandidate, 0, len(entries))
	seen := make(map[string]bool, len(entries))

	addCandidate := func(label, folder, path string, acceptable bool) {
		key := canonicalShellKey(path, goos)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, portableCandidate{
			option: ShellOption{
				Name:       label,
				Path:       filepath.Clean(path),
				Acceptable: acceptable,
				Portable:   true,
			},
			folder: folder,
		})
	}

	for _, entry := range entries {
		full := filepath.Join(absRoot, entry.Name())
		if !entry.IsDir() {
			if label, acceptable, ok := classifyPortableFile(full, goos); ok {
				addCandidate(label, entry.Name(), full, acceptable)
			}
			continue
		}
		scanPortableSubdir(full, entry.Name(), goos, addCandidate)
	}

	return disambiguatePortableLabels(candidates)
}

func scanPortableSubdir(dir, folderName, goos string, add func(label, folder, path string, acceptable bool)) {
	found := scanPortablePackageRoot(dir, folderName, goos, add)
	if found {
		return
	}
	// Support a single wrapper folder created when unzipping archives like
	// PortableGit-2.47.zip -> data/shell/git/PortableGit/bin/bash.exe.
	entries, err := os.ReadDir(dir) // #nosec G703 -- scanning subdirectories under data/shell
	if err != nil {
		return
	}
	var subdirs []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			subdirs = append(subdirs, filepath.Join(dir, entry.Name()))
		}
	}
	if len(subdirs) == 1 {
		scanPortablePackageRoot(subdirs[0], folderName, goos, add)
	}
}

func scanPortablePackageRoot(root, folderName, goos string, add func(label, folder, path string, acceptable bool)) bool {
	added := false
	record := func(label, path string, acceptable bool) {
		add(label, folderName, path, acceptable)
		added = true
	}

	// 1. PortableGit / Git for Windows layout: prefer bin/bash(.exe) shim over usr/bin/bash(.exe).
	if isPortableGitRoot(root, folderName) {
		for _, rel := range []string{
			filepath.Join("bin", exeName("bash", goos)),
			filepath.Join("usr", "bin", exeName("bash", goos)),
		} {
			p := filepath.Join(root, rel)
			if isPortableExecutable(p, goos) {
				record("Git Bash (Portable)", p, true)
				return true
			}
		}
	}

	// 2. MSYS2 layout.
	if isMSYS2Root(root) {
		if p := filepath.Join(root, "usr", "bin", exeName("bash", goos)); isPortableExecutable(p, goos) {
			record("MSYS2 Bash (Portable)", p, true)
		}
		if p := filepath.Join(root, "usr", "bin", exeName("zsh", goos)); isPortableExecutable(p, goos) {
			record("MSYS2 Zsh (Portable)", p, true)
		}
		if added {
			return true
		}
	}

	// 3. Cygwin layout.
	if isCygwinRoot(root) {
		if p := filepath.Join(root, "bin", exeName("bash", goos)); isPortableExecutable(p, goos) {
			record("Cygwin Bash (Portable)", p, true)
		}
		if p := filepath.Join(root, "bin", exeName("zsh", goos)); isPortableExecutable(p, goos) {
			record("Cygwin Zsh (Portable)", p, true)
		}
		if added {
			return true
		}
	}

	// 4. Generic portable folder: inspect root, bin/, and usr/bin/ in order.
	for _, sub := range []string{"", "bin", filepath.Join("usr", "bin")} {
		searchDir := root
		if sub != "" {
			searchDir = filepath.Join(root, sub)
		}
		entries, err := os.ReadDir(searchDir) // #nosec G703 -- scanning subdirectories under data/shell
		if err != nil {
			continue
		}
		sort.Slice(entries, func(i, j int) bool {
			return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
		})
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			full := filepath.Join(searchDir, entry.Name())
			if label, acceptable, ok := classifyPortableFile(full, goos); ok {
				record(label, full, acceptable)
			}
		}
	}

	return added
}

func classifyPortableFile(path, goos string) (label string, acceptable bool, ok bool) {
	if !isPortableExecutable(path, goos) {
		return "", false, false
	}
	base := shellBaseName(path)
	switch {
	case base == "busybox" || strings.HasPrefix(base, "busybox"):
		return "BusyBox (Portable)", true, true
	case base == "pwsh":
		return "PowerShell 7 (Portable)", true, true
	case base == "powershell":
		return "PowerShell (Portable)", true, true
	case base == "bash":
		return "Bash (Portable)", true, true
	case base == "zsh":
		return "Zsh (Portable)", true, true
	case base == "sh":
		return "sh (Portable)", true, true
	case base == "dash":
		return "Dash (Portable)", true, true
	case base == "ksh":
		return "ksh (Portable)", true, true
	case base == "nu":
		return "Nushell (Portable)", false, true
	case base == "fish":
		return "Fish (Portable)", false, true
	default:
		return "", false, false
	}
}

func isPortableGitRoot(root, folderName string) bool {
	markers := []string{
		filepath.Join(root, "git-bash.exe"),
		filepath.Join(root, "cmd", "git.exe"),
		filepath.Join(root, "mingw64"),
		filepath.Join(root, "mingw32"),
	}
	for _, m := range markers {
		if _, err := os.Stat(m); err == nil { // #nosec G703 -- probing portable shell marker under data/shell
			return true
		}
	}
	return strings.Contains(strings.ToLower(folderName), "git")
}

func isMSYS2Root(root string) bool {
	for _, m := range []string{
		filepath.Join(root, "msys2.exe"),
		filepath.Join(root, "usr", "bin", "msys-2.0.dll"),
	} {
		if _, err := os.Stat(m); err == nil { // #nosec G703 -- probing portable shell marker under data/shell
			return true
		}
	}
	return false
}

func isCygwinRoot(root string) bool {
	_, err := os.Stat(filepath.Join(root, "bin", "cygwin1.dll")) // #nosec G703 -- probing portable shell marker under data/shell
	return err == nil
}

func exeName(name, goos string) string {
	if goos == "windows" {
		return name + ".exe"
	}
	return name
}

func isPortableExecutable(path, goos string) bool {
	info, err := os.Stat(path) // #nosec G703 -- probing portable shell file under data/shell
	if err != nil || info.IsDir() {
		return false
	}
	if goos == "windows" {
		return strings.EqualFold(filepath.Ext(path), ".exe")
	}
	return info.Mode()&0o111 != 0
}

func disambiguatePortableLabels(candidates []portableCandidate) []ShellOption {
	if len(candidates) == 0 {
		return nil
	}
	counts := make(map[string]int, len(candidates))
	for _, c := range candidates {
		counts[c.option.Name]++
	}
	out := make([]ShellOption, 0, len(candidates))
	for _, c := range candidates {
		opt := c.option
		if counts[opt.Name] > 1 && c.folder != "" {
			if strings.HasSuffix(opt.Name, ")") {
				opt.Name = strings.TrimSuffix(opt.Name, ")") + ": " + c.folder + ")"
			} else {
				opt.Name = opt.Name + " (" + c.folder + ")"
			}
		}
		out = append(out, opt)
	}
	return out
}

func canonicalShellKey(path, goos string) string {
	cleaned := filepath.Clean(strings.TrimSpace(path))
	if cleaned == "" || cleaned == "." {
		return ""
	}
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if eval, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = filepath.Clean(eval)
	}
	if goos == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

// ApplyShellEnv augments a child process environment when running a portable
// shell located inside DefaultPortableShellDir(), prepending its companion tool
// directories (such as bin/, usr/bin/, mingw64/bin/, cmd/) to PATH. Non-portable
// host shells are returned untouched.
func ApplyShellEnv(env []string, s Shell) []string {
	return applyShellEnvForRoot(env, s.Path, DefaultPortableShellDir(), os.PathListSeparator)
}

func applyShellEnvForRoot(env []string, shellPath, portableRoot string, pathListSep rune) []string {
	extraDirs := portableExtraPathDirs(shellPath, portableRoot)
	if len(extraDirs) == 0 {
		return env
	}
	return prependPathEnv(env, extraDirs, pathListSep)
}

func portableExtraPathDirs(shellPath, portableRoot string) []string {
	shellPath = strings.TrimSpace(shellPath)
	portableRoot = strings.TrimSpace(portableRoot)
	if shellPath == "" || portableRoot == "" {
		return nil
	}
	absShell, err := filepath.Abs(shellPath)
	if err != nil {
		return nil
	}
	absRoot, err := filepath.Abs(portableRoot)
	if err != nil {
		return nil
	}
	rel, err := filepath.Rel(absRoot, absShell)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || rel == ".." {
		return nil
	}

	dirs := make([]string, 0, 6)
	seen := make(map[string]bool, 6)
	addDir := func(dir string) {
		dir = filepath.Clean(dir)
		info, statErr := os.Stat(dir) // #nosec G703 -- companion bin directory under data/shell
		if statErr != nil || !info.IsDir() {
			return
		}
		key := canonicalShellKey(dir, runtime.GOOS)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		dirs = append(dirs, dir)
	}

	exeDir := filepath.Dir(absShell)
	addDir(exeDir)

	// Infer the portable package root without ever climbing above absRoot.
	pkgRoot := exeDir
	if strings.EqualFold(filepath.Base(exeDir), "bin") {
		parent := filepath.Dir(exeDir)
		if isWithinRoot(parent, absRoot) {
			pkgRoot = parent
			if strings.EqualFold(filepath.Base(parent), "usr") {
				grand := filepath.Dir(parent)
				if isWithinRoot(grand, absRoot) {
					pkgRoot = grand
				}
			}
		}
	}

	if pkgRoot != absRoot && isWithinRoot(pkgRoot, absRoot) {
		for _, sub := range []string{
			"bin",
			filepath.Join("usr", "bin"),
			filepath.Join("mingw64", "bin"),
			filepath.Join("ucrt64", "bin"),
			"cmd",
		} {
			addDir(filepath.Join(pkgRoot, sub))
		}
	}

	// Include data/shell itself so standalone sibling tools (e.g. rg.exe, jq.exe)
	// dropped next to busybox64u.exe are also reachable.
	addDir(absRoot)

	return dirs
}

func isWithinRoot(candidate, absRoot string) bool {
	rel, err := filepath.Rel(absRoot, candidate)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func prependPathEnv(env, extraDirs []string, sep rune) []string {
	if len(extraDirs) == 0 {
		return env
	}
	prefix := strings.Join(extraDirs, string(sep))
	out := make([]string, 0, len(env)+1)
	updated := false

	for _, entry := range env {
		key, val, ok := strings.Cut(entry, "=")
		if !updated && ok && strings.EqualFold(key, "PATH") {
			if val == "" {
				out = append(out, key+"="+prefix)
			} else {
				out = append(out, key+"="+prefix+string(sep)+val)
			}
			updated = true
			continue
		}
		out = append(out, entry)
	}
	if !updated {
		out = append(out, "PATH="+prefix)
	}
	return out
}
