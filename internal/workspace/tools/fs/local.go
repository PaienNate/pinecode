package fs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"auth/internal/workspace/tooling"
)

// LocalPrefix names the session-local URL scheme.
//
// Planning artifacts need a home that is neither the working tree (a plan file
// committed by accident is a plan file nobody agreed to) nor the OS temp root
// (two sessions would collide). `local://` is that home: one directory per
// session, resolved by the tool layer, invisible to a project's own tooling.
const LocalPrefix = "local://"

// IsLocal reports whether a path names a session-local artifact.
func IsLocal(path string) bool {
	return strings.HasPrefix(strings.TrimSpace(path), LocalPrefix)
}

// ResolveToolPath resolves a tool's path argument, local:// included.
//
// It is the single entry point the file tools use, so the scheme works in every
// one of them rather than only where somebody remembered.
func ResolveToolPath(path string, env *tooling.Env) (string, error) {
	if !IsLocal(path) {
		cwd := ""
		if env != nil {
			cwd = env.CWD
		}
		return ResolvePath(path, cwd), nil
	}
	if env == nil || strings.TrimSpace(env.LocalDir) == "" {
		return "", fmt.Errorf("%s: this session has no local root", path)
	}
	return ResolveLocal(path, env.LocalDir)
}

// ResolveLocal turns a local:// name into an absolute path under root.
//
// The name is one flat segment — `local://auth-plan.md` — so a plan file is
// named the same way wherever it is written from, and the reference
// implementation's `<slug>-plan.md` spelling carries over unchanged.
func ResolveLocal(path, root string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(path), LocalPrefix)
	name = strings.TrimPrefix(name, "/")
	if name == "" {
		return root, nil
	}
	cleanRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return "", fmt.Errorf("%s: resolve local root: %w", path, err)
	}
	cleanRoot, err = resolveLocalSymlinks(cleanRoot)
	if err != nil {
		return "", fmt.Errorf("%s: resolve local root: %w", path, err)
	}
	resolved, err := resolveLocalSymlinks(filepath.Join(cleanRoot, filepath.Clean(name)))
	if err != nil {
		return "", fmt.Errorf("%s: resolve local path: %w", path, err)
	}
	rel, err := filepath.Rel(cleanRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s: path escapes this session's local root", path)
	}
	return resolved, nil
}

func resolveLocalSymlinks(path string) (string, error) {
	current := path
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		// ENOENT can name a symlink's missing target, not a missing path
		// component. Never reattach an unresolved link as a safe suffix.
		if _, statErr := os.Lstat(current); statErr == nil {
			return "", err
		} else if !os.IsNotExist(statErr) {
			return "", statErr
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

// EnsureLocalRoot creates the session's local root, so a first write does not
// have to think about it.
func EnsureLocalRoot(root string) error {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	return os.MkdirAll(root, 0o755)
}

// LocalDisplay is how a local path is shown back to a model, so a reply can be
// pasted into the next call unchanged.
func LocalDisplay(path string) string {
	return LocalPrefix + filepath.Base(path)
}
