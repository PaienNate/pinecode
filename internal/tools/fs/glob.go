package fs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"auth/internal/platform"
	"auth/internal/tooling"
)

const (
	globMaxFiles       = 100
	globMaxRawPaths    = 10_000
	globCommandTimeout = 30 * time.Second
)

type fileWithMtime struct {
	path  string
	mtime int64
}

// GlobTool lists files matching a glob pattern under a path (ripgrep --files), sorted by modification time (newest first).
func GlobTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "glob",
			Description: "Find files matching a glob pattern. Results are sorted by modification time (newest first), capped at 100 paths.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"pattern": map[string]interface{}{
						"type":        "string",
						"description": "Glob pattern (e.g. **/*.go, *.ts)",
					},
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Directory to search (default: working directory)",
					},
				},
				"required": []string{"pattern"},
			},
		},
		Execute: executeGlob,
	}
}

type globArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func executeGlob(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[globArgs](argsJSON)
	if err != nil {
		return "", err
	}
	pattern := strings.TrimSpace(args.Pattern)
	if pattern == "" {
		return "", errors.New("glob: pattern is required")
	}

	searchPath := env.CWD
	if args.Path != "" {
		searchPath = ResolvePath(args.Path, env.CWD)
	}
	if err := checkReadBoundary("glob", searchPath, env, false); err != nil {
		return "", err
	}
	st, err := os.Stat(searchPath)
	if err != nil {
		return "", fmt.Errorf("glob: %w", err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("glob: path must be a directory: %s", searchPath)
	}

	rgArgs := []string{"--files", "--glob", pattern}
	// A confined turn does not follow a link out of its working directory.
	if !env.Confined {
		rgArgs = append(rgArgs, "--follow")
	}
	rgArgs = append(rgArgs, "--", searchPath)

	var paths []string
	if rgPath, lookupErr := exec.LookPath("rg"); lookupErr == nil {
		rgCtx, rgCancel := context.WithTimeout(ctx, globCommandTimeout)
		defer rgCancel()
		cmd := exec.CommandContext(rgCtx, rgPath, rgArgs...)
		stdout := &limitedBuffer{cap: maxRipgrepOutputBytes}
		stderr := &limitedBuffer{cap: 64 * 1024}
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		platform.DetachProcessGroup(cmd)
		cmd.Cancel = func() error {
			return platform.TerminateProcessGroup(cmd, 2*time.Second)
		}
		cmd.WaitDelay = 2 * time.Second
		tooling.AdaptCommand(cmd)
		if err := cmd.Run(); err != nil {
			exitErr := &exec.ExitError{}
			if errors.As(err, &exitErr) {
				if exitErr.ExitCode() == 1 {
					return "(no files matched)", nil
				}
				return "", fmt.Errorf("glob: %s", stderr.String())
			}
			if rgCtx.Err() != nil && ctx.Err() == nil {
				return "", fmt.Errorf("glob: ripgrep timed out after %s", globCommandTimeout)
			}
			// Fall through to the built-in walker if rg disappeared after lookup.
			paths, err = nativeGlob(ctx, searchPath, pattern, sessionStoreRoot(env.SessionDir))
			if err != nil {
				return "", fmt.Errorf("glob: %w", err)
			}
		} else {
			for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
				line = strings.TrimSpace(line)
				if line != "" {
					paths = append(paths, line)
					if len(paths) >= globMaxRawPaths {
						break
					}
				}
			}
		}
	} else {
		paths, err = nativeGlob(ctx, searchPath, pattern, sessionStoreRoot(env.SessionDir))
		if err != nil {
			return "", fmt.Errorf("glob: %w", err)
		}
	}
	// Hide Coddy's own session store (before the cap) so other sessions' files
	// neither leak into results nor crowd out real workspace files.
	paths = dropStorePaths(paths, sessionStoreRoot(env.SessionDir))
	if len(paths) > globMaxRawPaths {
		paths = paths[:globMaxRawPaths]
	}
	if len(paths) == 0 {
		env.SetDetail("count", 0)
		return "(no files matched)", nil
	}

	files := make([]fileWithMtime, 0, len(paths))
	for _, p := range paths {
		fi, statErr := os.Stat(p)
		if statErr != nil {
			continue
		}
		files = append(files, fileWithMtime{path: p, mtime: fi.ModTime().UnixNano()})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].mtime != files[j].mtime {
			return files[i].mtime > files[j].mtime
		}
		return files[i].path < files[j].path
	})
	truncated := false
	if len(files) > globMaxFiles {
		truncated = true
		files = files[:globMaxFiles]
	}
	env.SetDetail("count", len(files))
	if truncated {
		env.SetDetail("truncated", true)
	}

	var b strings.Builder
	for i, f := range files {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(f.path)
	}
	out := b.String()
	if truncated {
		out += "\n\n(truncated to " + strconv.Itoa(globMaxFiles) + " files)"
	}
	return out, nil
}
