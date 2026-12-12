package fs

import (
	"path/filepath"
	"strings"

	"github.com/pmezard/go-difflib/difflib"

	"auth/internal/workspace/tooling"
)

// fileDiffEntry matches OpenCode's `FileDiffInfo` shape expected by
// `FileGroup` / `apply-patch-file.ts` in session-ui.
type fileDiffEntry struct {
	File      string `json:"file"`
	Patch     string `json:"patch"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Status    string `json:"status"`
}

func displayDiffPath(absPath string, fallback string, env *tooling.Env) string {
	if env != nil && strings.TrimSpace(env.CWD) != "" && absPath != "" {
		if rel, err := filepath.Rel(env.CWD, absPath); err == nil && rel != "" && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	if fallback != "" {
		return filepath.ToSlash(fallback)
	}
	return filepath.ToSlash(absPath)
}

const (
	maxDiffInputBytes = 256 * 1024
	maxDiffPatchBytes = 64 * 1024
)

func buildFileDiff(file, oldText, newText, status string) fileDiffEntry {
	entry := fileDiffEntry{
		File:   file,
		Status: status,
	}
	// Skip expensive O(N*M) unified diff computation on huge files so writing
	// or editing large generated files cannot stall CPU or bloat Details/SSE.
	if len(oldText) > maxDiffInputBytes || len(newText) > maxDiffInputBytes {
		return entry
	}
	aLines := diffTextLines(oldText)
	bLines := diffTextLines(newText)
	for _, op := range difflib.NewMatcher(aLines, bLines).GetOpCodes() {
		switch op.Tag {
		case 'r', 'd':
			entry.Deletions += op.I2 - op.I1
		}
		switch op.Tag {
		case 'r', 'i':
			entry.Additions += op.J2 - op.J1
		}
	}
	left, right := "a/"+file, "b/"+file
	switch status {
	case "added":
		left = "/dev/null"
	case "deleted":
		right = "/dev/null"
	}
	if patch, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        aLines,
		B:        bLines,
		FromFile: left,
		ToFile:   right,
		Context:  3,
	}); err == nil {
		if len(patch) > maxDiffPatchBytes {
			cut := tooling.SafeUTF8Prefix(patch, maxDiffPatchBytes)
			patch = strings.TrimRight(patch[:cut], "\r\n") + "\n...[diff truncated]\n"
		}
		entry.Patch = patch
	}
	return entry
}

func diffTextLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		return lines[:len(lines)-1]
	}
	lines[len(lines)-1] += "\n\\ No newline at end of file\n"
	return lines
}
