package snapshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/pmezard/go-difflib/difflib"
)

// Restore surgically applies targets onto the workspace scoped by root.
//
// Each entry in targets maps a slash-separated relative path to its desired
// Entry (or nil to delete a file that did not exist in the target snapshot).
// Paths not listed in targets are never touched, preserving unrelated manual
// edits made by the user.
//
// Validation runs fail-fast before any file is modified: if any referenced blob
// is missing or a path escapes root, Restore returns an error without mutating
// the workspace.
func (s *Store) Restore(
	ctx context.Context,
	root *os.Root,
	dir string,
	targets map[string]*Entry,
) ([]string, error) {
	if s == nil {
		return nil, errors.New("snapshot store is nil")
	}
	if root == nil {
		return nil, errors.New("snapshot root is nil")
	}
	if len(targets) == 0 {
		return nil, nil
	}

	paths := make([]string, 0, len(targets))
	for p := range targets {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	// 1. Fail-fast validation: verify every path and blob before touching disk.
	payloads := make(map[string][]byte, len(paths))
	for _, rel := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		osRel := filepath.FromSlash(rel)
		if rel == "" || !filepath.IsLocal(osRel) {
			return nil, fmt.Errorf("invalid restore path: %q", rel)
		}
		entry := targets[rel]
		if entry == nil {
			continue
		}
		data, err := s.ReadBlob(entry.Hash)
		if err != nil {
			return nil, fmt.Errorf("load blob for %s: %w", rel, err)
		}
		payloads[rel] = data
	}

	// 2. Apply writes and deletions.
	applied := make([]string, 0, len(paths))
	for _, rel := range paths {
		if err := ctx.Err(); err != nil {
			return applied, err
		}
		osRel := filepath.FromSlash(rel)
		entry := targets[rel]
		if entry == nil {
			if err := removeFileAndEmptyParents(root, osRel); err != nil {
				return applied, fmt.Errorf("remove %s: %w", rel, err)
			}
			applied = append(applied, rel)
			continue
		}

		mode := os.FileMode(entry.Mode & 0o777)
		if mode == 0 {
			mode = 0o644
		}
		if err := writeFileScoped(root, dir, osRel, payloads[rel], mode); err != nil {
			return applied, fmt.Errorf("restore %s: %w", rel, err)
		}
		applied = append(applied, rel)
	}
	return applied, nil
}

func removeFileAndEmptyParents(root *os.Root, osRel string) error {
	if err := root.Remove(osRel); err != nil && !os.IsNotExist(err) {
		return err
	}
	pruneEmptyParents(root, filepath.Dir(osRel))
	return nil
}

func pruneEmptyParents(root *os.Root, startDir string) {
	for parent := startDir; parent != "." && parent != "" && filepath.IsLocal(parent); parent = filepath.Dir(parent) {
		// root.Remove fails with ENOTEMPTY on non-empty directories, which is
		// our exact stop condition.
		if root.Remove(parent) != nil {
			return
		}
	}
}

func rootMkdirAll(root *os.Root, relDir string) error {
	relDir = filepath.Clean(relDir)
	if relDir == "." || relDir == "" {
		return nil
	}
	parts := strings.Split(filepath.ToSlash(relDir), "/")
	curr := ""
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if curr == "" {
			curr = part
		} else {
			curr = filepath.Join(curr, part)
		}
		if err := root.Mkdir(curr, 0o755); err != nil && !os.IsExist(err) {
			if info, statErr := root.Stat(curr); statErr == nil && info.IsDir() {
				continue
			}
			return err
		}
	}
	return nil
}

func writeFileScoped(root *os.Root, dir, osRel string, data []byte, mode os.FileMode) error {
	if parent := filepath.Dir(osRel); parent != "." && parent != "" {
		if err := rootMkdirAll(root, parent); err != nil {
			return err
		}
	}
	// If an existing path is a symlink, refuse to follow it: unlink first.
	if info, err := root.Lstat(osRel); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if rmErr := root.Remove(osRel); rmErr != nil {
			return rmErr
		}
	}
	f, err := root.OpenFile(osRel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil && runtime.GOOS == "windows" {
		// Clear read-only attribute if present on Windows and retry once.
		_ = os.Chmod(filepath.Join(dir, osRel), 0o666)
		f, err = root.OpenFile(osRel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if runtime.GOOS != "windows" {
		_ = f.Chmod(mode)
	}
	return f.Close()
}

// ReadFile returns the raw bytes of relPath from a serialized v2 or v1 snapshot.
func (s *Store) ReadFile(raw []byte, relPath string) ([]byte, bool, error) {
	if m, ok := DecodeManifest(raw); ok {
		entry, exists := m.Files[relPath]
		if !exists {
			return nil, false, nil
		}
		data, err := s.ReadBlob(entry.Hash)
		if err != nil {
			return nil, false, err
		}
		return data, true, nil
	}
	if legacy, ok := DecodeLegacy(raw); ok {
		data, exists := legacy[relPath]
		if !exists {
			return nil, false, nil
		}
		return data, true, nil
	}
	return nil, false, nil
}

// DiffSnapshots computes unified diffs between beforeRaw and afterRaw (each
// may be a v2 manifest or legacy v1 capture). When onlyPaths is non-empty,
// only those relative paths are inspected.
func (s *Store) DiffSnapshots(beforeRaw, afterRaw []byte, onlyPaths []string, contextLines int) ([]FileDiff, error) {
	bm, okB := DecodeManifest(beforeRaw)
	am, okA := DecodeManifest(afterRaw)
	if okB && okA {
		return s.diffManifests(bm, am, onlyPaths, contextLines)
	}

	bf, legacyB := DecodeLegacy(beforeRaw)
	af, legacyA := DecodeLegacy(afterRaw)
	if !legacyB && okB {
		bf = map[string][]byte{}
		for p, e := range bm.Files {
			if data, err := s.ReadBlob(e.Hash); err == nil {
				bf[p] = data
			}
		}
		legacyB = true
	}
	if !legacyA && okA {
		af = map[string][]byte{}
		for p, e := range am.Files {
			if data, err := s.ReadBlob(e.Hash); err == nil {
				af[p] = data
			}
		}
		legacyA = true
	}
	if !legacyB || !legacyA {
		return []FileDiff{}, nil
	}
	return diffByteMaps(bf, af, onlyPaths, contextLines)
}

func (s *Store) diffManifests(before, after *Manifest, onlyPaths []string, contextLines int) ([]FileDiff, error) {
	var candidates []string
	if len(onlyPaths) > 0 {
		seen := make(map[string]bool, len(onlyPaths))
		for _, p := range onlyPaths {
			if p != "" && !seen[p] {
				seen[p] = true
				candidates = append(candidates, p)
			}
		}
		sort.Strings(candidates)
	} else {
		candidates = ChangedPathsManifest(before, after)
	}

	result := make([]FileDiff, 0, len(candidates))
	for _, key := range candidates {
		aEntry, had := before.Files[key]
		bEntry, has := after.Files[key]
		if had == has && aEntry.Hash == bEntry.Hash {
			continue
		}
		var aBytes, bBytes []byte
		if had {
			data, err := s.ReadBlob(aEntry.Hash)
			if err != nil {
				return nil, err
			}
			aBytes = data
		}
		if has {
			data, err := s.ReadBlob(bEntry.Hash)
			if err != nil {
				return nil, err
			}
			bBytes = data
		}
		diff, err := buildFileDiff(key, aBytes, had, bBytes, has, contextLines)
		if err != nil {
			return nil, err
		}
		result = append(result, diff)
	}
	return result, nil
}

func diffByteMaps(before, after map[string][]byte, onlyPaths []string, contextLines int) ([]FileDiff, error) {
	var names []string
	if len(onlyPaths) > 0 {
		seen := make(map[string]bool, len(onlyPaths))
		for _, p := range onlyPaths {
			if p != "" && !seen[p] {
				seen[p] = true
				names = append(names, p)
			}
		}
	} else {
		keys := make(map[string]struct{}, len(before)+len(after))
		for k := range before {
			keys[k] = struct{}{}
		}
		for k := range after {
			keys[k] = struct{}{}
		}
		names = make([]string, 0, len(keys))
		for k := range keys {
			names = append(names, k)
		}
	}
	sort.Strings(names)

	result := make([]FileDiff, 0, len(names))
	for _, key := range names {
		a, had := before[key]
		b, has := after[key]
		if had == has && bytes.Equal(a, b) {
			continue
		}
		diff, err := buildFileDiff(key, a, had, b, has, contextLines)
		if err != nil {
			return nil, err
		}
		result = append(result, diff)
	}
	return result, nil
}

func buildFileDiff(key string, a []byte, had bool, b []byte, has bool, contextLines int) (FileDiff, error) {
	diff := FileDiff{File: key, Status: "modified"}
	left, right := "a/"+key, "b/"+key
	if !had {
		diff.Status = "added"
		left = "/dev/null"
	}
	if !has {
		diff.Status = "deleted"
		right = "/dev/null"
	}
	if strings.ContainsAny(key, "\n\r\t") ||
		bytes.IndexByte(a, 0) >= 0 ||
		bytes.IndexByte(b, 0) >= 0 ||
		!utf8.Valid(a) ||
		!utf8.Valid(b) ||
		bytes.Count(a, []byte{'\n'})+bytes.Count(b, []byte{'\n'}) > 4000 {
		diff.More = true
		return diff, nil
	}
	aLines, bLines := textLines(a), textLines(b)
	for _, op := range difflib.NewMatcher(aLines, bLines).GetOpCodes() {
		switch op.Tag {
		case 'r', 'd':
			diff.Deletions += int64(op.I2 - op.I1)
		}
		switch op.Tag {
		case 'r', 'i':
			diff.Additions += int64(op.J2 - op.J1)
		}
	}
	patch, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        aLines,
		B:        bLines,
		FromFile: left,
		ToFile:   right,
		Context:  contextLines,
	})
	if err != nil {
		return FileDiff{}, err
	}
	diff.Patch = patch
	return diff, nil
}

func textLines(text []byte) []string {
	if len(text) == 0 {
		return nil
	}
	lines := strings.SplitAfter(string(text), "\n")
	if lines[len(lines)-1] == "" {
		return lines[:len(lines)-1]
	}
	lines[len(lines)-1] += "\n\\ No newline at end of file\n"
	return lines
}
