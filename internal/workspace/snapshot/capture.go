package snapshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/boyter/gocodewalker"

	"auth/internal/host/platform"
)

// ErrWorkspaceTooBroad is returned when the caller attempts to snapshot a
// filesystem root or the user's home directory.
var ErrWorkspaceTooBroad = errors.New("workspace is too broad to snapshot")

var defaultFallbackNoiseDirs = []string{
	"node_modules",
	".venv",
	"venv",
	"dist",
	"build",
	"target",
	"__pycache__",
}

type enumeratedFile struct {
	rel     string // slash-separated relative path
	tracked bool
}

// TooBroad rejects filesystem roots (/, C:\) and $HOME to match OpenCode's
// snapshot safety boundary.
func TooBroad(dir string) bool {
	abs, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil || abs == "" {
		return true
	}
	cleaned := filepath.Clean(abs)
	if eval, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = filepath.Clean(eval)
	}
	if filepath.Dir(cleaned) == cleaned {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		homeClean := filepath.Clean(home)
		if eval, err := filepath.EvalSymlinks(homeClean); err == nil {
			homeClean = filepath.Clean(eval)
		}
		if strings.EqualFold(cleaned, homeClean) {
			return true
		}
	}
	return false
}

// Capture takes an incremental CAS snapshot of dir scoped through root.
//
// When prev is provided, files whose size and modification timestamp match
// prev (and whose blob still exists in s) reuse their previous SHA-256 without
// opening or reading the file. Individual files exceeding the size limit
// (16 MiB tracked / 2 MiB untracked) are recorded in Manifest.Skipped rather
// than aborting the whole capture.
func (s *Store) Capture(
	ctx context.Context,
	root *os.Root,
	dir string,
	prev *Manifest,
	exclude func(rel string) bool,
) (*Manifest, error) {
	if s == nil {
		return nil, errors.New("snapshot store is nil")
	}
	if root == nil {
		return nil, errors.New("snapshot root is nil")
	}
	if TooBroad(dir) {
		return nil, ErrWorkspaceTooBroad
	}

	candidates, err := enumerateWorkspaceFiles(ctx, dir)
	if err != nil {
		return nil, err
	}

	manifest := &Manifest{
		Version: ManifestVersion,
		Files:   make(map[string]Entry, len(candidates)),
	}

	for _, item := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := item.rel
		if rel == "" || (exclude != nil && exclude(rel)) {
			continue
		}
		if _, dup := manifest.Files[rel]; dup {
			continue
		}
		osRel := filepath.FromSlash(rel)
		if !filepath.IsLocal(osRel) {
			continue
		}
		info, err := root.Lstat(osRel)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			// Skip unreadable entries rather than failing the whole turn snapshot.
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}

		limit := DefaultUntrackedFileLimit
		if item.tracked {
			limit = DefaultTrackedFileLimit
		}
		if info.Size() > limit {
			manifest.Skipped = append(manifest.Skipped, rel)
			continue
		}
		if len(manifest.Files) >= DefaultMaxFiles {
			manifest.Skipped = append(manifest.Skipped, rel)
			continue
		}

		size := info.Size()
		modUnix := info.ModTime().UnixNano()
		mode := uint32(info.Mode().Perm())

		// Stat-cache fast path: reuse hash with zero file I/O when unchanged.
		if prev != nil {
			if prevEntry, ok := prev.Files[rel]; ok &&
				prevEntry.Size == size &&
				prevEntry.ModUnix == modUnix &&
				s.HasBlob(prevEntry.Hash) {
				manifest.Files[rel] = Entry{
					Hash:    prevEntry.Hash,
					Size:    size,
					ModUnix: modUnix,
					Mode:    mode,
				}
				continue
			}
		}

		data, ok, readErr := readRegularFile(root, osRel, info, limit)
		if readErr != nil {
			continue
		}
		if !ok {
			manifest.Skipped = append(manifest.Skipped, rel)
			continue
		}
		hash, putErr := s.PutBlob(data)
		if putErr != nil {
			return nil, fmt.Errorf("store blob for %s: %w", rel, putErr)
		}
		manifest.Files[rel] = Entry{
			Hash:    hash,
			Size:    int64(len(data)),
			ModUnix: modUnix,
			Mode:    mode,
		}
	}

	if len(manifest.Skipped) > 1 {
		sort.Strings(manifest.Skipped)
	}
	return manifest, nil
}

func readRegularFile(root *os.Root, osRel string, expected os.FileInfo, limit int64) ([]byte, bool, error) {
	f, err := root.Open(osRel)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()

	active, err := f.Stat()
	if err != nil || !os.SameFile(expected, active) {
		return nil, false, errors.New("file changed during snapshot")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > limit {
		return nil, false, nil
	}
	return data, true, nil
}

func enumerateWorkspaceFiles(ctx context.Context, dir string) ([]enumeratedFile, error) {
	if files, ok := enumerateGitFiles(ctx, dir); ok {
		return files, nil
	}
	return enumerateWalkerFiles(ctx, dir)
}

func enumerateGitFiles(ctx context.Context, dir string) ([]enumeratedFile, bool) {
	// Verify dir is inside a Git work tree before running ls-files.
	checkCmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--is-inside-work-tree")
	platform.HideWindow(checkCmd)
	checkOut, err := checkCmd.Output()
	if err != nil || strings.TrimSpace(string(checkOut)) != "true" {
		return nil, false
	}

	trackedRaw, err := runGitLsFiles(ctx, dir, "ls-files", "-z", "--cached", "--", ".")
	if err != nil {
		return nil, false
	}
	untrackedRaw, err := runGitLsFiles(ctx, dir, "ls-files", "-z", "--others", "--exclude-standard", "--", ".")
	if err != nil {
		return nil, false
	}

	seen := make(map[string]bool)
	out := make([]enumeratedFile, 0, 256)
	appendList := func(raw []byte, tracked bool) {
		for p := range strings.SplitSeq(string(raw), "\x00") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			slash := filepath.ToSlash(filepath.Clean(p))
			if slash == "." || slash == "" || seen[slash] {
				continue
			}
			seen[slash] = true
			out = append(out, enumeratedFile{rel: slash, tracked: tracked})
		}
	}
	appendList(trackedRaw, true)
	appendList(untrackedRaw, false)
	return out, true
}

func runGitLsFiles(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	platform.HideWindow(cmd)
	return cmd.Output()
}

func enumerateWalkerFiles(ctx context.Context, dir string) ([]enumeratedFile, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	queue := make(chan *gocodewalker.File, 256)
	walker := gocodewalker.NewFileWalker(absDir, queue)
	walker.IncludeHidden = true
	walker.ExcludeDirectory = []string{".git", ".svn", ".hg"}
	// Only add opinionated noise-dir excludes when the workspace has no .gitignore.
	if _, statErr := os.Stat(filepath.Join(absDir, ".gitignore")); os.IsNotExist(statErr) { // #nosec G703 -- workspace root check
		walker.ExcludeDirectory = append(walker.ExcludeDirectory, defaultFallbackNoiseDirs...)
	}
	walker.SetErrorHandler(func(error) bool { return true })

	done := make(chan error, 1)
	go func() {
		done <- walker.Start()
	}()

	var out []enumeratedFile
	for {
		select {
		case <-ctx.Done():
			walker.Terminate()
			// Drain queue until walker closes it so the goroutine exits cleanly.
			for range queue {
			}
			if walkErr := <-done; walkErr != nil {
				return nil, ctx.Err()
			}
			return nil, ctx.Err()
		case f, ok := <-queue:
			if !ok {
				if walkErr := <-done; walkErr != nil && !errors.Is(walkErr, context.Canceled) {
					return nil, walkErr
				}
				return out, nil
			}
			if f == nil || f.Location == "" {
				continue
			}
			rel, relErr := filepath.Rel(absDir, f.Location)
			if relErr != nil || rel == "." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || rel == ".." {
				continue
			}
			out = append(out, enumeratedFile{
				rel:     filepath.ToSlash(rel),
				tracked: false,
			})
		}
	}
}
