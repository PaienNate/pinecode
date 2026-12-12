// Package snapshot implements a pure-Go content-addressed (CAS) + zstd
// workspace snapshot store supporting incremental captures, surgical per-file
// restore, unified diff computation, and garbage collection.
package snapshot

import (
	"bytes"
	"encoding/json"
	"sort"
)

const (
	// ManifestVersion identifies the CAS v2 manifest JSON schema.
	ManifestVersion = 2

	// DefaultTrackedFileLimit caps individual git-tracked files captured into a snapshot.
	DefaultTrackedFileLimit int64 = 16 << 20 // 16 MiB
	// DefaultUntrackedFileLimit matches OpenCode's maximumUntrackedFileBytes so
	// large build artifacts or downloads never bloat snapshots.
	DefaultUntrackedFileLimit int64 = 2 << 20 // 2 MiB
	// DefaultMaxFiles guards against runaway directory walks.
	DefaultMaxFiles = 50000
)

// Entry describes one regular file captured in a Manifest.
type Entry struct {
	Hash    string `json:"h"`
	Size    int64  `json:"s"`
	ModUnix int64  `json:"m"`
	Mode    uint32 `json:"p,omitempty"`
}

// Manifest is the compact v2 snapshot metadata stored in SQLite.
type Manifest struct {
	Version int              `json:"v"`
	Files   map[string]Entry `json:"files"`
	Skipped []string         `json:"skipped,omitempty"`
}

// FileDiff mirrors contract.FileDiffInfo without importing api/contract so
// internal/snapshot stays reusable and free of API-layer dependencies.
type FileDiff struct {
	File      string
	Status    string // "added", "modified", "deleted"
	Additions int64
	Deletions int64
	Patch     string
	More      bool
}

// EncodeManifest serializes m to JSON.
func EncodeManifest(m *Manifest) ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	if m.Version == 0 {
		m.Version = ManifestVersion
	}
	if m.Files == nil {
		m.Files = map[string]Entry{}
	}
	return json.Marshal(m)
}

// DecodeManifest parses raw if it is a v2 Manifest JSON.
func DecodeManifest(raw []byte) (*Manifest, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	var probe struct {
		Version int `json:"v"`
	}
	if json.Unmarshal(trimmed, &probe) != nil || probe.Version != ManifestVersion {
		return nil, false
	}
	var m Manifest
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, false
	}
	if m.Files == nil {
		m.Files = map[string]Entry{}
	}
	return &m, true
}

// DecodeLegacy parses a v1 snapshot JSON (`map[string][]byte`).
func DecodeLegacy(raw []byte) (map[string][]byte, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	if _, isV2 := DecodeManifest(trimmed); isV2 {
		return nil, false
	}
	var files map[string][]byte
	if err := json.Unmarshal(trimmed, &files); err != nil {
		return nil, false
	}
	if files == nil {
		files = map[string][]byte{}
	}
	return files, true
}

// ChangedPaths returns the sorted relative paths whose contents differ between
// two serialized snapshots (v2 manifests or v1 raw maps). For v2 manifests this
// compares SHA-256 digests directly without reading any blobs from disk.
func ChangedPaths(beforeRaw, afterRaw []byte) []string {
	if len(beforeRaw) == 0 || len(afterRaw) == 0 {
		return nil
	}
	if bm, okB := DecodeManifest(beforeRaw); okB {
		if am, okA := DecodeManifest(afterRaw); okA {
			return ChangedPathsManifest(bm, am)
		}
	}
	if bf, okB := DecodeLegacy(beforeRaw); okB {
		if af, okA := DecodeLegacy(afterRaw); okA {
			keys := make(map[string]struct{}, len(bf)+len(af))
			for k := range bf {
				keys[k] = struct{}{}
			}
			for k := range af {
				keys[k] = struct{}{}
			}
			out := make([]string, 0, len(keys))
			for k := range keys {
				a, had := bf[k]
				b, has := af[k]
				if had != has || !bytes.Equal(a, b) {
					out = append(out, k)
				}
			}
			sort.Strings(out)
			return out
		}
	}
	return nil
}

// ChangedPathsManifest compares two v2 manifests by content hash.
func ChangedPathsManifest(before, after *Manifest) []string {
	if before == nil || after == nil {
		return nil
	}
	keys := make(map[string]struct{}, len(before.Files)+len(after.Files))
	for k := range before.Files {
		keys[k] = struct{}{}
	}
	for k := range after.Files {
		keys[k] = struct{}{}
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		a, had := before.Files[k]
		b, has := after.Files[k]
		if had != has || a.Hash != b.Hash {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// CollectReferencedHashes extracts all blob SHA-256 digests referenced by the
// given serialized manifests into dst (creating it if nil).
func CollectReferencedHashes(dst map[string]struct{}, raws ...[]byte) map[string]struct{} {
	if dst == nil {
		dst = make(map[string]struct{})
	}
	for _, raw := range raws {
		m, ok := DecodeManifest(raw)
		if !ok {
			continue
		}
		for _, entry := range m.Files {
			if entry.Hash != "" {
				dst[entry.Hash] = struct{}{}
			}
		}
	}
	return dst
}
