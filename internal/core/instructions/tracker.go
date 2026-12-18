// Package instructions implements cache-preserving discovery of workspace and
// subdirectory AGENTS.md / CLAUDE.md instruction files.
//
// Instructions are injected as an ephemeral tail reminder rather than mutating
// the leading system prompt, preserving prompt-cache prefixes while giving the
// model up-to-date directory-scoped conventions as it explores a monorepo.
package instructions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	piagent "github.com/PaienNate/pineagent"
)

const (
	maxBytesPerFile   = 16 * 1024
	maxBytesTotal     = 48 * 1024
	maxTrackedFiles   = 16
	maxAncestorLevels = 16
)

var candidateFileNames = []string{
	"AGENTS.md",
	"CLAUDE.md",
}

// Entry is one discovered instruction file.
type Entry struct {
	RelPath  string `json:"path"`
	RealPath string `json:"-"`
	Hash     string `json:"hash"`
	Content  string `json:"-"`
}

// Diff summarizes changes since the previous snapshot.
type Diff struct {
	Added   []string `json:"added,omitempty"`
	Changed []string `json:"changed,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

// Empty reports whether no files were added, changed, or removed.
func (d Diff) Empty() bool {
	return len(d.Added) == 0 && len(d.Changed) == 0 && len(d.Removed) == 0
}

// Tracker discovers and caches instruction files rooted at cwd.
type Tracker struct {
	mu           sync.Mutex
	root         string
	realRoot     string
	byRel        map[string]Entry
	realToRel    map[string]string
	lastSnapshot map[string]string // relPath -> sha256
}

// NewTracker creates a Tracker anchored at cwd, seeds root-level workspace
// instruction files (AGENTS.md / CLAUDE.md), and loads any extra configured
// instruction files or directories from agent.instructions.
func NewTracker(cwd string, extraPaths ...string) *Tracker {
	cleaned := ""
	realRoot := ""
	if strings.TrimSpace(cwd) != "" {
		if abs, err := filepath.Abs(filepath.Clean(cwd)); err == nil {
			cleaned = abs
			if resolved, rErr := filepath.EvalSymlinks(abs); rErr == nil {
				realRoot = resolved
			} else {
				realRoot = abs
			}
		}
	}
	t := &Tracker{
		root:         cleaned,
		realRoot:     realRoot,
		byRel:        make(map[string]Entry),
		realToRel:    make(map[string]string),
		lastSnapshot: make(map[string]string),
	}
	if cleaned != "" {
		t.ObserveDir(cleaned)
	}
	for _, extra := range extraPaths {
		t.ObserveExtra(extra)
	}
	return t
}

// ObserveExtra loads a user-configured instruction file or directory (from
// agent.instructions in config.yaml). Supports absolute paths, `~/...`, and
// paths relative to the workspace root.
func (t *Tracker) ObserveExtra(rawPath string) {
	if t == nil {
		return
	}
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return
	}
	if strings.HasPrefix(p, "~/") || p == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	if !filepath.IsAbs(p) && t.root != "" {
		p = filepath.Join(t.root, p)
	}
	p = filepath.Clean(p)

	info, err := os.Stat(p)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if info.IsDir() {
		t.scanDirWithLabelLocked(p)
		return
	}
	t.loadFileLocked(p)
}

func (t *Tracker) scanDirWithLabelLocked(dir string) {
	for _, name := range candidateFileNames {
		full := filepath.Join(dir, name)
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			t.loadFileLocked(full)
		}
	}
}

func (t *Tracker) loadFileLocked(full string) {
	if len(t.byRel) >= maxTrackedFiles {
		return
	}
	realPath := full
	if resolved, err := filepath.EvalSymlinks(full); err == nil {
		realPath = resolved
	}
	label := filepath.ToSlash(full)
	if t.realRoot != "" && withinRoot(t.realRoot, realPath) {
		if rel, err := filepath.Rel(t.realRoot, realPath); err == nil {
			label = filepath.ToSlash(rel)
		}
	}
	if prevRel, dup := t.realToRel[realPath]; dup && prevRel != label {
		return
	}
	data, err := os.ReadFile(realPath) // #nosec G304 -- user-configured instruction file path
	if err != nil {
		return
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		return
	}
	if len(content) > maxBytesPerFile {
		content = truncateUTF8(content, maxBytesPerFile) + "\n...[truncated]"
	}
	sum := sha256.Sum256([]byte(content))
	t.byRel[label] = Entry{
		RelPath:  label,
		RealPath: realPath,
		Hash:     hex.EncodeToString(sum[:8]),
		Content:  content,
	}
	t.realToRel[realPath] = label
}

// ObservePath inspects the directory containing path and all ancestor
// directories up to the workspace root for AGENTS.md / CLAUDE.md files.
func (t *Tracker) ObservePath(path string) {
	if t == nil || t.root == "" {
		return
	}
	path = strings.TrimSpace(path)
	if path == "" || strings.HasPrefix(path, "local://") {
		return
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(t.root, abs)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	dir := abs
	if err != nil || !info.IsDir() {
		dir = filepath.Dir(abs)
	}
	t.ObserveDir(dir)
}

// ObserveDir walks from dir up to the workspace root (bounded inside root) and
// loads any discovered instruction files.
func (t *Tracker) ObserveDir(dir string) {
	if t == nil || t.root == "" || strings.TrimSpace(dir) == "" {
		return
	}
	absDir := filepath.Clean(dir)
	if !filepath.IsAbs(absDir) {
		absDir = filepath.Join(t.root, absDir)
	}
	realDir := absDir
	if resolved, err := filepath.EvalSymlinks(absDir); err == nil {
		realDir = resolved
	}
	if !withinRoot(t.realRoot, realDir) {
		return
	}

	// Collect directories from workspace root down to target dir.
	var chain []string
	cur := realDir
	for range maxAncestorLevels {
		chain = append(chain, cur)
		if cur == t.realRoot {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || !withinRoot(t.realRoot, parent) {
			break
		}
		cur = parent
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(chain) - 1; i >= 0; i-- {
		t.scanSingleDirLocked(chain[i])
	}
}

func (t *Tracker) scanSingleDirLocked(dir string) {
	if len(t.byRel) >= maxTrackedFiles {
		return
	}
	for _, name := range candidateFileNames {
		full := filepath.Join(dir, name)
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			continue
		}
		realPath := full
		if resolved, rErr := filepath.EvalSymlinks(full); rErr == nil {
			realPath = resolved
		}
		rel, err := filepath.Rel(t.realRoot, full)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if prevRel, dup := t.realToRel[realPath]; dup && prevRel != rel {
			// Symlink alias (e.g. CLAUDE.md -> AGENTS.md); avoid duplicating body.
			continue
		}
		data, err := os.ReadFile(realPath)
		if err != nil {
			continue
		}
		content := strings.TrimSpace(string(data))
		if content == "" {
			continue
		}
		if len(content) > maxBytesPerFile {
			content = truncateUTF8(content, maxBytesPerFile) + "\n...[truncated]"
		}
		sum := sha256.Sum256([]byte(content))
		t.byRel[rel] = Entry{
			RelPath:  rel,
			RealPath: realPath,
			Hash:     hex.EncodeToString(sum[:8]),
			Content:  content,
		}
		t.realToRel[realPath] = rel
		if len(t.byRel) >= maxTrackedFiles {
			return
		}
	}
}

// Refresh re-reads tracked files to detect live edits or removals and returns
// the canonical diff since the previous Refresh call.
func (t *Tracker) Refresh() Diff {
	if t == nil {
		return Diff{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	for rel, entry := range t.byRel {
		data, err := os.ReadFile(entry.RealPath)
		if err != nil {
			delete(t.byRel, rel)
			delete(t.realToRel, entry.RealPath)
			continue
		}
		content := strings.TrimSpace(string(data))
		if content == "" {
			delete(t.byRel, rel)
			delete(t.realToRel, entry.RealPath)
			continue
		}
		if len(content) > maxBytesPerFile {
			content = truncateUTF8(content, maxBytesPerFile) + "\n...[truncated]"
		}
		sum := sha256.Sum256([]byte(content))
		entry.Hash = hex.EncodeToString(sum[:8])
		entry.Content = content
		t.byRel[rel] = entry
	}

	var diff Diff
	for rel, entry := range t.byRel {
		prevHash, existed := t.lastSnapshot[rel]
		if !existed {
			diff.Added = append(diff.Added, rel)
		} else if prevHash != entry.Hash {
			diff.Changed = append(diff.Changed, rel)
		}
	}
	for rel := range t.lastSnapshot {
		if _, exists := t.byRel[rel]; !exists {
			diff.Removed = append(diff.Removed, rel)
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Changed)
	sort.Strings(diff.Removed)

	nextSnap := make(map[string]string, len(t.byRel))
	for rel, entry := range t.byRel {
		nextSnap[rel] = entry.Hash
	}
	t.lastSnapshot = nextSnap
	return diff
}

// Name implements agent.ReminderProvider.
func (t *Tracker) Name() string { return "workspace-instructions" }

// Reminder implements agent.ReminderProvider, rendering discovered workspace
// and subdirectory AGENTS.md / CLAUDE.md files in deterministic path order.
func (t *Tracker) Reminder(_ []piagent.AgentMessage) (string, bool) {
	if t == nil {
		return "", false
	}
	diff := t.Refresh()

	t.mu.Lock()
	if len(t.byRel) == 0 {
		t.mu.Unlock()
		return "", false
	}
	rels := make([]string, 0, len(t.byRel))
	for rel := range t.byRel {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	entries := make([]Entry, 0, len(rels))
	for _, rel := range rels {
		entries = append(entries, t.byRel[rel])
	}
	t.mu.Unlock()

	var b strings.Builder
	b.WriteString("<workspace-instructions>\n")
	if !diff.Empty() {
		if raw, err := json.Marshal(diff); err == nil {
			b.WriteString("<!-- diff: ")
			b.Write(raw)
			b.WriteString(" -->\n")
		}
	}
	remaining := maxBytesTotal
	for _, entry := range entries {
		if remaining <= 0 {
			b.WriteString("...[additional instruction files omitted]\n")
			break
		}
		body := entry.Content
		if len(body) > remaining {
			body = truncateUTF8(body, remaining) + "\n...[truncated]"
		}
		b.WriteString("## ")
		b.WriteString(entry.RelPath)
		b.WriteByte('\n')
		b.WriteString(body)
		b.WriteString("\n\n")
		remaining -= len(body)
	}
	b.WriteString("</workspace-instructions>")
	return b.String(), true
}

// ObserveToolArgs extracts file paths from common filesystem tool arguments
// so subdirectory instructions are discovered automatically as the agent works.
func (t *Tracker) ObserveToolArgs(toolName string, raw json.RawMessage) {
	if t == nil || len(raw) == 0 {
		return
	}
	switch toolName {
	case "read", "edit", "write", "apply_patch", "glob", "grep", "list", "ls", "touch", "mkdir":
	default:
		return
	}
	var args struct {
		Path string `json:"path"`
		File string `json:"file"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return
	}
	if args.Path != "" {
		t.ObservePath(args.Path)
	}
	if args.File != "" {
		t.ObservePath(args.File)
	}
}

func withinRoot(root, candidate string) bool {
	if root == "" || candidate == "" {
		return false
	}
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}

func truncateUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
