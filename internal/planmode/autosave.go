package planmode

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	planSaveStemMaxLength = 32
	maxAutosaveCandidates = 1000
)

// PlanSaveFileName turns a plan slug/title into `<UPPER_SNAKE>_PLAN.md`,
// capped at 32 characters on an underscore boundary (matching upstream plan-autosave.ts).
func PlanSaveFileName(title string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
			prevUnderscore = false
		} else if !prevUnderscore {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	stem := strings.Trim(b.String(), "_")
	runes := []rune(stem)
	if len(runes) > planSaveStemMaxLength {
		window := string(runes[:planSaveStemMaxLength+1])
		cut := strings.LastIndex(window, "_")
		if cut > 0 {
			stem = window[:cut]
		} else {
			stem = string(runes[:planSaveStemMaxLength])
		}
	}
	if stem == "" || stem == "PLAN" {
		return "PLAN.md"
	}
	if strings.HasSuffix(stem, "_PLAN") {
		return stem + ".md"
	}
	return stem + "_PLAN.md"
}

// DefaultAutosaveDir returns `<cwd>/.pinecode/plans`.
func DefaultAutosaveDir(cwd string) string {
	return filepath.Join(cwd, ".pinecode", "plans")
}

// ResolveAutosaveDir resolves a configured autosave directory (`~`, absolute,
// or cwd-relative), falling back to DefaultAutosaveDir when blank.
func ResolveAutosaveDir(configured, cwd string) string {
	raw := strings.TrimSpace(configured)
	if raw == "" {
		return DefaultAutosaveDir(cwd)
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if raw == "~" {
				raw = home
			} else {
				raw = filepath.Join(home, raw[2:])
			}
		}
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	return filepath.Join(cwd, raw)
}

// AutosaveApprovedPlan makes a best-effort exclusive copy of an approved plan
// into the workspace autosave directory. Returns "" without error when
// disabled or when content is blank.
func AutosaveApprovedPlan(enabled bool, autosaveDir, cwd, title, content string) (string, error) {
	if !enabled || strings.TrimSpace(content) == "" {
		return "", nil
	}
	dir := ResolveAutosaveDir(autosaveDir, cwd)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("plan autosave mkdir: %w", err)
	}
	filename := PlanSaveFileName(title)
	return claimAutosavePath(dir, filename, content)
}

func autosaveCandidate(dir, filename string, index int) string {
	if index == 0 {
		return filepath.Join(dir, filename)
	}
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, index, ext))
}

func claimAutosavePath(dir, filename, content string) (string, error) {
	for i := range maxAutosaveCandidates {
		candidate := autosaveCandidate(dir, filename, i)
		f, err := os.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}
		_, writeErr := f.WriteString(content)
		closeErr := f.Close()
		if writeErr != nil {
			return "", writeErr
		}
		if closeErr != nil {
			return "", closeErr
		}
		return candidate, nil
	}
	fallback := filepath.Join(dir, fmt.Sprintf("%d-%s", time.Now().UnixMilli(), filename))
	f, err := os.OpenFile(fallback, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	_, writeErr := f.WriteString(content)
	closeErr := f.Close()
	if writeErr != nil {
		return "", writeErr
	}
	return fallback, closeErr
}
