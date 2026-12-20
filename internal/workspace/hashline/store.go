// Package hashline is the line-anchored patch language.
//
// An edit names lines of a snapshot the model actually saw, and carries the
// snapshot's tag. That is the whole idea: a patch cannot silently apply to the
// wrong revision, and it cannot name a line the model never read, because both
// are checked against a record this package keeps.
//
// The record is per session and lives here rather than in the tool layer,
// because a tool call is stateless: read records what it showed, edit checks a
// tag against it, and the next read records the new revision.
package hashline

import (
	"fmt"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/pierrec/xxHash/xxHash32"
)

// Span is an inclusive 1-based line range.
type Span struct {
	Start int
	End   int
}

// Snapshot is one revision of a file the model was shown.
type Snapshot struct {
	Tag string
	// Seen is the set of lines this revision was displayed with. When
	// Restricted is false (for example a write or full read with nil spans),
	// any line may be edited.
	Seen       []Span
	Restricted bool
}

// Version is one stored revision of one path.
type version struct {
	tag        string
	text       string
	seen       []Span
	restricted bool
}

// Bounds keep a long session from growing without end. They are the reference
// implementation's, which is the only calibration available.
const (
	maxPaths        = 128
	maxVersionsPath = 8
)

// Store is the session's record of what was shown and what it looked like.
type Store struct {
	writeMu sync.Mutex
	mu      sync.Mutex
	// commitOwner is the goroutine inside ApplyWithCommit's commit callback, or
	// 0 when no callback runs. It is what tells a callback that reaches back into
	// the store (which can only ever wait for the lock it already holds) apart
	// from another goroutine waiting for its turn.
	commitOwner atomic.Uint64
	paths       map[string][]version
	order       []string
	// issued remembers every tag ever issued per path so an evicted tag is still
	// recognized as stale rather than unknown.
	issued map[string]map[string]bool
	// registers are named captures. They persist for the session, which is what
	// lets one edit cut a block and a later edit paste it somewhere else.
	registers map[string][]string
	// noopCounts tracks consecutive identical byte-identical no-ops per path+payload.
	noopCounts map[string]int
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{
		paths:      make(map[string][]version),
		issued:     make(map[string]map[string]bool),
		registers:  make(map[string][]string),
		noopCounts: make(map[string]int),
	}
}

// registry hands one store per session. A tool call carries no session state of
// its own, so the store is looked up by session id and outlives every turn of
// that session.
var (
	registryMu sync.Mutex
	registry   = map[string]*Store{}
)

// ForSession returns the session's store, creating it on first use.
func ForSession(sessionID string) *Store {
	registryMu.Lock()
	defer registryMu.Unlock()

	if store, ok := registry[sessionID]; ok {
		return store
	}
	store := NewStore()
	registry[sessionID] = store
	return store
}

// Tag is the reference engine's low 16 bits of seeded XXH32. Trailing spaces,
// tabs and carriage returns are ignored at every line ending.
func Tag(text string) string {
	var normalized strings.Builder
	for _, segment := range strings.SplitAfter(text, "\n") {
		line := strings.TrimSuffix(segment, "\n")
		line = strings.TrimRight(line, " \t\r")
		normalized.WriteString(line)
		if strings.HasSuffix(segment, "\n") {
			normalized.WriteByte('\n')
		}
	}
	return upper4(uint16(xxHash32.Checksum([]byte(normalized.String()), 0)))
}

func upper4(value uint16) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{
		digits[(value>>12)&0xF],
		digits[(value>>8)&0xF],
		digits[(value>>4)&0xF],
		digits[value&0xF],
	})
}

// Record stores a revision and returns its tag.
//
// seen is the lines the caller displayed. A caller that displayed everything
// passes nil, which means "no restriction" rather than "no lines".
func (s *Store) Record(path, text string, seen []Span) string {
	tag := Tag(text)
	s.RecordTag(path, tag, text, seen)
	return tag
}

// RecordTag is Record for a caller that already computed the tag.
func (s *Store) RecordTag(path, tag, text string, seen []Span) {
	s.lockWrite()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()

	s.recordTagLocked(path, tag, text, seen)
}

func (s *Store) recordTagLocked(path, tag, text string, seen []Span) {
	s.recordTagModeLocked(path, tag, text, seen, len(seen) > 0)
}

func (s *Store) recordTagModeLocked(path, tag, text string, seen []Span, restricted bool) {
	if s.issued == nil {
		s.issued = make(map[string]map[string]bool)
	}
	if s.issued[path] == nil {
		s.issued[path] = make(map[string]bool)
	}
	s.issued[path][tag] = true

	versions := s.paths[path]
	for i := range versions {
		if versions[i].tag == tag {
			if !restricted {
				versions[i].restricted = false
				versions[i].seen = nil
			} else if versions[i].restricted {
				versions[i].seen = mergeSpans(versions[i].seen, seen)
			}
			return
		}
	}

	versions = append([]version{{tag: tag, text: text, seen: cloneSpans(seen), restricted: restricted}}, versions...)
	if len(versions) > maxVersionsPath {
		versions = versions[:maxVersionsPath]
	}
	if _, tracked := s.paths[path]; !tracked {
		s.order = append(s.order, path)
		if len(s.order) > maxPaths {
			evicted := s.order[0]
			s.order = s.order[1:]
			delete(s.paths, evicted)
		}
	}
	s.paths[path] = versions
}

// RecordReplyProvenance records the current file revision and only the lines
// displayed in a diagnostic reply, so a retry under the reported tag can edit
// those lines without re-reading while leaving unshown lines guarded.
func (s *Store) RecordReplyProvenance(path, tag, text string, displayedLines []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	spans := linesToSpans(displayedLines)
	s.recordTagModeLocked(path, tag, text, spans, true)
}

// TagOriginPaths returns every other path in this session that issued tag.
func (s *Store) TagOriginPaths(excludePath, tag string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var origins []string
	seen := make(map[string]bool)
	for path, versions := range s.paths {
		if path == excludePath {
			continue
		}
		for _, v := range versions {
			if v.tag == tag && !seen[path] {
				seen[path] = true
				origins = append(origins, path)
				break
			}
		}
	}
	for path, tags := range s.issued {
		if path == excludePath || seen[path] {
			continue
		}
		if tags[tag] {
			seen[path] = true
			origins = append(origins, path)
		}
	}
	sort.Strings(origins)
	return origins
}

// IssuedTag reports whether path ever issued tag in this session (even if evicted).
func (s *Store) IssuedTag(path, tag string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.issued[path][tag]
}

// recordNoop increments the consecutive identical no-op counter for path+key
// and returns the new count. Different payloads for the same path reset the
// path's previous streak.
func (s *Store) recordNoop(path, key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.noopCounts == nil {
		s.noopCounts = make(map[string]int)
	}
	fullKey := path + "\x00" + key
	for existing := range s.noopCounts {
		if strings.HasPrefix(existing, path+"\x00") && existing != fullKey {
			delete(s.noopCounts, existing)
		}
	}
	s.noopCounts[fullKey]++
	return s.noopCounts[fullKey]
}

func linesToSpans(lines []int) []Span {
	if len(lines) == 0 {
		return nil
	}
	sorted := append([]int(nil), lines...)
	sort.Ints(sorted)
	var out []Span
	for _, n := range sorted {
		if n < 1 {
			continue
		}
		if len(out) == 0 || n > out[len(out)-1].End+1 {
			out = append(out, Span{Start: n, End: n})
		} else if n > out[len(out)-1].End {
			out[len(out)-1].End = n
		}
	}
	return out
}

// NoteSeen adds displayed lines to a recorded revision.
func (s *Store) NoteSeen(path, tag string, seen []Span) {
	s.lockWrite()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()

	versions := s.paths[path]
	for i := range versions {
		if versions[i].tag == tag {
			if versions[i].restricted {
				versions[i].seen = mergeSpans(versions[i].seen, seen)
			}
			return
		}
	}
}

// Lookup finds a recorded revision.
func (s *Store) Lookup(path, tag string) (Snapshot, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, v := range s.paths[path] {
		if v.tag == tag {
			return Snapshot{Tag: v.tag, Seen: cloneSpans(v.seen), Restricted: v.restricted}, v.text, true
		}
	}
	return Snapshot{}, "", false
}

// Current is the newest recorded revision of a path, which is what an error
// reports so the caller can retry against it.
func (s *Store) Current(path string) (Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	versions := s.paths[path]
	if len(versions) == 0 {
		return Snapshot{}, false
	}
	return Snapshot{Tag: versions[0].tag, Seen: cloneSpans(versions[0].seen), Restricted: versions[0].restricted}, true
}

// Covers reports whether a revision's display covered an inclusive line range.
//
// A revision recorded with no display is unrestricted: only a read that showed
// the lines can restrict them, and only those lines may then be edited.
func (s *Store) Covers(snapshot Snapshot, start, end int) bool {
	if !snapshot.Restricted {
		return true
	}
	for _, span := range snapshot.Seen {
		if span.Start <= start && end <= span.End {
			return true
		}
	}
	return false
}

func cloneSpans(spans []Span) []Span {
	if len(spans) == 0 {
		return nil
	}
	out := make([]Span, len(spans))
	copy(out, spans)
	return out
}

// mergeSpans unions two span sets and coalesces the touching ones, so a set
// stays a summary rather than a line-by-line list.
func mergeSpans(into, add []Span) []Span {
	if len(add) == 0 {
		return into
	}
	all := append(cloneSpans(into), add...)
	sort.Slice(all, func(i, j int) bool {
		if all[i].Start != all[j].Start {
			return all[i].Start < all[j].Start
		}
		return all[i].End < all[j].End
	})

	out := all[:0]
	for _, span := range all {
		if len(out) == 0 || span.Start > out[len(out)-1].End+1 {
			out = append(out, span)
			continue
		}
		if span.End > out[len(out)-1].End {
			out[len(out)-1].End = span.End
		}
	}
	return out
}

// Capture stores a register.
func (s *Store) Capture(name string, lines []string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.registers[name] = append([]string(nil), lines...)
}

// Paste reads a register. An empty name is the batch-local anonymous one, which
// the caller passes through here too so there is one code path.
func (s *Store) Paste(name string) ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lines, ok := s.registers[name]
	return append([]string(nil), lines...), ok
}

// Forget drops a session's store. It is what a session delete calls.
func Forget(sessionID string) {
	registryMu.Lock()
	defer registryMu.Unlock()
	delete(registry, sessionID)
}

// Header is the anchor a section names, and what a read prints above the lines
// it shows.
func Header(path, tag string) string {
	return "[" + path + "#" + tag + "]"
}

// SplitLines splits without inventing a trailing empty line, so a line number
// matches what the model was shown.
func SplitLines(text string) []string { return splitLines(text) }

// NumberLines renders lines with their 1-based numbers, which is what makes a
// line number in a patch mean something.
func NumberLines(lines []string, start int) string {
	var b strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&b, "%d:%s\n", start+i, line)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// Window is the inclusive line range a read displayed, clamped to the file.
func Window(total, offset, limit int) Span {
	if offset < 1 {
		offset = 1
	}
	if offset > total {
		offset = total
	}
	end := total
	if limit > 0 && limit <= total-offset {
		end = offset + limit - 1
	}
	return Span{Start: offset, End: end}
}

// lockWrite takes writeMu for a store mutation, and turns a commit callback
// that reaches back into the store into an immediate failure instead of the
// deadlock it would otherwise be: that call can only ever wait for the lock its
// own goroutine already holds. callers of this store's mutators are ordinary
// goroutines, so waiting is still the answer for them.
func (s *Store) lockWrite() {
	if s.writeMu.TryLock() {
		return
	}
	if owner := s.commitOwner.Load(); owner != 0 && owner == goroutineID() {
		panic("hashline: the commit callback mutated the store; return the final text from commit instead")
	}
	s.writeMu.Lock()
}

// goroutineID reads the calling goroutine's id from its stack header. It is
// used only on the slow path above, to tell "the callback called itself" from
// "another goroutine is waiting".
func goroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	fields := strings.Fields(string(buf[:n]))
	if len(fields) < 2 {
		return 0
	}
	id, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	return id
}
