// Package formatter runs lightweight, project-aware code formatters after file
// edits with a tight timeout so agent edits match repository style immediately.
package formatter

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const defaultFormatTimeout = 3 * time.Second

// Result describes a best-effort format attempt.
type Result struct {
	Formatted bool
	Tool      string
}

// FormatFile runs the most appropriate formatter for filePath inside projectRoot.
// It is strictly best-effort: missing binaries, unrecognized extensions, or
// formatter errors never fail the caller's edit.
func FormatFile(ctx context.Context, filePath, projectRoot string) Result {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return Result{}
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext == "" {
		return Result{}
	}

	var toolName string
	var bin string
	var args []string

	switch ext {
	case ".go":
		if p, err := exec.LookPath("gofmt"); err == nil {
			toolName = "gofmt"
			bin = p
			args = []string{"-w", filePath}
		}
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".json", ".css":
		toolName, bin, args = detectJSFormatter(filePath, projectRoot)
	case ".py":
		if p, err := exec.LookPath("ruff"); err == nil {
			toolName = "ruff"
			bin = p
			args = []string{"format", "--quiet", filePath}
		}
	case ".rs":
		if p, err := exec.LookPath("rustfmt"); err == nil {
			toolName = "rustfmt"
			bin = p
			args = []string{"--edition", "2021", filePath}
		}
	case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp":
		if findUp(filepath.Dir(filePath), projectRoot, ".clang-format") != "" {
			if p, err := exec.LookPath("clang-format"); err == nil {
				toolName = "clang-format"
				bin = p
				args = []string{"-i", filePath}
			}
		}
	}

	if bin == "" {
		return Result{}
	}

	runCtx, cancel := context.WithTimeout(ctx, defaultFormatTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, args...) // #nosec G204 -- formatter binary resolved from allowlisted tool names
	if projectRoot != "" {
		cmd.Dir = projectRoot
	}
	if err := cmd.Run(); err != nil {
		return Result{}
	}
	return Result{Formatted: true, Tool: toolName}
}

func detectJSFormatter(filePath, projectRoot string) (toolName, bin string, args []string) {
	dir := filepath.Dir(filePath)
	if findUp(dir, projectRoot, "biome.json", "biome.jsonc") != "" {
		if p := lookNodeBin(dir, projectRoot, "biome"); p != "" {
			return "biome", p, []string{"format", "--write", filePath}
		}
	}
	if findUp(dir, projectRoot,
		".prettierrc", ".prettierrc.json", ".prettierrc.js", ".prettierrc.cjs", ".prettierrc.mjs",
		".prettierrc.yaml", ".prettierrc.yml", "prettier.config.js", "prettier.config.cjs", "prettier.config.mjs",
	) != "" {
		if p := lookNodeBin(dir, projectRoot, "prettier"); p != "" {
			return "prettier", p, []string{"--write", filePath}
		}
	}
	return "", "", nil
}

func lookNodeBin(startDir, rootDir, name string) string {
	candidates := []string{name}
	if runtime.GOOS == "windows" {
		candidates = []string{name + ".cmd", name + ".exe", name}
	}
	cur := filepath.Clean(startDir)
	stop := ""
	if rootDir != "" {
		stop = filepath.Clean(rootDir)
	}
	for range 20 {
		for _, c := range candidates {
			p := filepath.Join(cur, "node_modules", ".bin", c)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
		if stop != "" && cur == stop {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func findUp(startDir, rootDir string, names ...string) string {
	cur := filepath.Clean(startDir)
	stop := ""
	if rootDir != "" {
		stop = filepath.Clean(rootDir)
	}
	for range 20 {
		for _, name := range names {
			p := filepath.Join(cur, name)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
		if stop != "" && cur == stop {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}
