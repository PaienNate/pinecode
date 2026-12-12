package fs

import (
	"fmt"
	"path/filepath"
	"strings"

	"auth/internal/workspace/tooling"
)

// ResolvePath returns an absolute path, resolving relative to cwd.
func ResolvePath(path, cwd string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(cwd, path)
}

// resolveRealPath resolves symlinks along path (or its existing ancestor chain
// when the leaf does not exist yet), falling back to a cleaned absolute path.
func resolveRealPath(path string) string {
	abs, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return filepath.Clean(path)
	}
	if resolved, err := resolveLocalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

// checkReadBoundary enforces session-store isolation and env.Confined workspace
// confinement for filesystem read/search tools.
func checkReadBoundary(toolName, path string, env *tooling.Env, isLocal bool) error {
	if env == nil || isLocal {
		return nil
	}
	if store := sessionStoreRoot(env.SessionDir); store != "" && isWithinDir(path, store) {
		return fmt.Errorf("%s: access to session store is not allowed", toolName)
	}
	if env.Confined && strings.TrimSpace(env.CWD) != "" && !isWithinDir(path, env.CWD) {
		return fmt.Errorf("%s: path %s is outside working directory", toolName, path)
	}
	return nil
}

// sessionStoreRoot returns the Coddy session-store root (the parent of the active
// session bundle <root>/<id>). Filesystem search tools hide this directory so that
// other sessions' transcripts can never leak into the current session's context.
// Returns "" when disk persistence is off (no SessionDir).
func sessionStoreRoot(sessionDir string) string {
	sd := strings.TrimSpace(sessionDir)
	if sd == "" {
		return ""
	}
	return filepath.Dir(filepath.Clean(sd))
}

// isWithinDir reports whether path is dir itself or located inside dir,
// resolving symlinks so links inside dir cannot escape its boundary.
func isWithinDir(path, dir string) bool {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(path) == "" {
		return false
	}
	realDir := resolveRealPath(dir)
	realPath := resolveRealPath(path)
	rel, err := filepath.Rel(realDir, realPath)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// grepLineFilePath extracts the file path from a ripgrep/grep "path:line:content"
// record, including records whose Windows drive path contains a colon.
func grepLineFilePath(line string) string {
	for start := 0; start < len(line); {
		idx := strings.IndexByte(line[start:], ':')
		if idx < 0 {
			break
		}
		idx += start
		numberStart := idx + 1
		numberEnd := numberStart
		for numberEnd < len(line) && line[numberEnd] >= '0' && line[numberEnd] <= '9' {
			numberEnd++
		}
		if numberEnd > numberStart && numberEnd < len(line) && line[numberEnd] == ':' {
			return line[:idx]
		}
		start = idx + 1
	}
	return ""
}

// dropStoreLines removes grep result lines whose file path is inside storeRoot.
func dropStoreLines(output, storeRoot string) string {
	if storeRoot == "" {
		return output
	}
	lines := strings.Split(output, "\n")
	kept := make([]string, 0, len(lines))
	for _, ln := range lines {
		if p := grepLineFilePath(ln); p != "" && isWithinDir(p, storeRoot) {
			continue
		}
		kept = append(kept, ln)
	}
	return strings.Join(kept, "\n")
}

// dropStorePaths removes file paths located inside storeRoot.
func dropStorePaths(paths []string, storeRoot string) []string {
	if storeRoot == "" {
		return paths
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if isWithinDir(p, storeRoot) {
			continue
		}
		out = append(out, p)
	}
	return out
}
