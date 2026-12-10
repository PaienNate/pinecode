package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"auth/internal/hashline"
	"auth/internal/platform"
	"auth/internal/tooling"
)

// executeHashline applies a line-anchored patch.
//
// It is the same `edit` tool as the string-replace mode, chosen by the payload:
// a call that carries `input` speaks hashline, one that carries old/new speaks
// the older form. That keeps a session that learned one shape from being broken
// by the other, and lets a model fall back mid-turn when a patch is refused.
func executeHashline(args editArgs, env *tooling.Env) (string, error) {
	patch, err := hashline.Parse(args.Input)
	if err != nil {
		return "", fmt.Errorf("edit: %w", err)
	}

	store := hashline.ForSession(env.SessionID)

	// Keep authored paths for the response and canonical keys for snapshots.
	authored := make(map[string]string, len(patch.Sections))
	moveDisplays := make(map[string]string)
	moveTargets := make(map[string]string)
	for i := range patch.Sections {
		section := &patch.Sections[i]
		path, err := ResolveToolPath(section.Path, env)
		if err != nil {
			return "", fmt.Errorf("edit: %w", err)
		}
		if err := CheckWritable(section.Path, env); err != nil {
			return "", err
		}
		key, err := canonicalPath(path)
		if err != nil {
			return "", fmt.Errorf("edit: resolve %s: %w", section.Path, err)
		}
		if previous, ok := authored[key]; ok {
			return "", fmt.Errorf("edit: multiple hashline sections resolve to the same file (%s and %s); merge the operations under one header", previous, section.Path)
		}
		authored[key] = section.Path
		section.Path = key
		for j := range section.Ops {
			op := &section.Ops[j]
			switch op.Kind {
			case hashline.OpPut, hashline.OpCut:
			case hashline.OpRem:
				if env.PlanMode {
					return "", errors.New("edit: plan mode forbids deleting files")
				}
			case hashline.OpMove:
				if env.PlanMode {
					return "", errors.New("edit: plan mode forbids moving files")
				}
				if err := CheckWritable(op.Dest, env); err != nil {
					return "", err
				}
				dest, err := ResolveToolPath(op.Dest, env)
				if err != nil {
					return "", fmt.Errorf("edit: %w", err)
				}
				destKey, err := canonicalPath(dest)
				if err != nil {
					return "", fmt.Errorf("edit: resolve %s: %w", op.Dest, err)
				}
				if destKey == key {
					return "", fmt.Errorf("edit: move destination is the same file as %s", section.Path)
				}
				if _, err := os.Lstat(dest); err == nil {
					return "", fmt.Errorf("edit: move destination already exists: %s", op.Dest)
				} else if !os.IsNotExist(err) {
					return "", fmt.Errorf("edit: inspect move destination %s: %w", op.Dest, err)
				}
				if previous, ok := moveTargets[destKey]; ok {
					return "", fmt.Errorf("edit: multiple moves target the same file (%s and %s)", previous, op.Dest)
				}
				moveTargets[destKey] = op.Dest
				moveDisplays[key] = op.Dest
				op.Dest = destKey
			}
		}
	}
	for path, source := range authored {
		if destination, ok := moveTargets[path]; ok {
			return "", fmt.Errorf("edit: move destination %s is also a source section (%s)", destination, source)
		}
	}

	lines := make([]string, 0, len(patch.Sections))
	diffFiles := make([]fileDiffEntry, 0, len(patch.Sections))
	warnings := append([]string(nil), patch.Warnings...)
	seenWarnings := make(map[string]struct{}, len(warnings))
	for _, w := range warnings {
		seenWarnings[w] = struct{}{}
	}
	_, err = store.ApplyWithCommit(patch, readTextFile, func(result hashline.FileResult) error {
		authoredPath := authored[result.Path]
		for _, w := range result.Warnings {
			if _, ok := seenWarnings[w]; !ok {
				seenWarnings[w] = struct{}{}
				warnings = append(warnings, w)
			}
		}
		switch {
		case result.Moved != "":
			mode := os.FileMode(0o644)
			if info, statErr := os.Stat(result.Path); statErr == nil {
				mode = info.Mode().Perm()
			}
			newText := result.New
			if detectLineEnding(result.Old) != defaultLineEnding {
				newText = restoreLineEndings(result.New, result.Old)
			}
			if err := writeTextWithMode(result.Moved, newText, mode); err != nil {
				return err
			}
			if err := os.Remove(result.Path); err != nil {
				return fmt.Errorf("remove %s: %w", authoredPath, err)
			}
			diffFiles = append(diffFiles,
				buildFileDiff(displayDiffPath(result.Path, authoredPath, env), result.Old, "", "deleted"),
				buildFileDiff(displayDiffPath(result.Moved, moveDisplays[result.Path], env), "", newText, "added"),
			)
			lines = append(lines, hashline.Header(moveDisplays[result.Path], result.NewTag))
		case result.Deleted:
			if err := os.Remove(result.Path); err != nil {
				return fmt.Errorf("remove %s: %w", authoredPath, err)
			}
			diffFiles = append(diffFiles, buildFileDiff(displayDiffPath(result.Path, authoredPath, env), result.Old, "", "deleted"))
			lines = append(lines, fmt.Sprintf("deleted %s", authoredPath))
		default:
			newText := result.New
			if detectLineEnding(result.Old) != defaultLineEnding {
				newText = restoreLineEndings(result.New, result.Old)
			}
			if err := writeText(result.Path, newText); err != nil {
				return err
			}
			diffFiles = append(diffFiles, buildFileDiff(displayDiffPath(result.Path, authoredPath, env), result.Old, newText, "modified"))
			lines = append(lines, hashline.Header(authoredPath, result.NewTag))
		}
		return nil
	})
	if err != nil {
		if len(diffFiles) > 0 {
			env.SetDetail("files", diffFiles)
		}
		msg := err.Error()
		for key, logical := range authored {
			if IsLocal(logical) && key != "" {
				msg = strings.ReplaceAll(msg, key, logical)
			}
		}
		return strings.Join(lines, "\n"), fmt.Errorf("edit: %s", msg)
	}
	if len(diffFiles) > 0 {
		env.SetDetail("files", diffFiles)
	}

	sort.Strings(lines)
	for _, w := range warnings {
		lines = append(lines, "Warning: "+w)
	}
	return strings.Join(lines, "\n"), nil
}

func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	current := abs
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

// writeText writes through the platform layer so a replace keeps the file's
// permissions, the way the string-replace mode already does.
func writeText(path, text string) error {
	return writeTextWithMode(path, text, 0o644)
}

func writeTextWithMode(path, text string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("edit: mkdir: %w", err)
	}
	report, err := platform.WriteFileReplacing(path, []byte(text), mode)
	if err != nil {
		return fmt.Errorf("edit: write %s: %w", path, err)
	}
	_ = report
	return nil
}
