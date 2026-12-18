package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	// Cap zstd encoder concurrency and window size so the long-lived snapshot
	// store does not pin >100 MiB of per-core history buffers on the Go heap.
	snapshotZstdConcurrency = 2
	snapshotZstdWindowSize  = 1 << 20 // 1 MiB
)

// ErrBlobNotFound is returned when a manifest references a blob that is missing from disk.
var ErrBlobNotFound = errors.New("snapshot blob not found")

// Store manages zstd-compressed content-addressed blobs under <baseDir>/blobs/.
type Store struct {
	blobDir string
	enc     *zstd.Encoder
	dec     *zstd.Decoder
}

// NewStore opens or creates a CAS blob store under baseDir (e.g. "./data/snapshots").
func NewStore(baseDir string) (*Store, error) {
	baseDir = strings.TrimSpace(baseDir)
	if baseDir == "" {
		baseDir = filepath.Join("data", "snapshots")
	}
	blobDir := filepath.Join(baseDir, "blobs")
	if err := os.MkdirAll(blobDir, 0o750); err != nil {
		return nil, fmt.Errorf("create snapshot blob dir: %w", err)
	}
	enc, err := zstd.NewWriter(
		nil,
		zstd.WithEncoderLevel(zstd.SpeedDefault),
		zstd.WithEncoderConcurrency(snapshotZstdConcurrency),
		zstd.WithWindowSize(snapshotZstdWindowSize),
		zstd.WithLowerEncoderMem(true),
	)
	if err != nil {
		return nil, fmt.Errorf("init zstd encoder: %w", err)
	}
	// Keep default decoder max window so legacy 8 MiB-window blobs remain readable.
	dec, err := zstd.NewReader(
		nil,
		zstd.WithDecoderConcurrency(snapshotZstdConcurrency),
		zstd.WithDecoderLowmem(true),
	)
	if err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("init zstd decoder: %w", err)
	}
	return &Store{
		blobDir: blobDir,
		enc:     enc,
		dec:     dec,
	}, nil
}

// Close releases internal zstd encoder/decoder resources.
func (s *Store) Close() {
	if s == nil {
		return
	}
	if s.enc != nil {
		_ = s.enc.Close()
	}
	if s.dec != nil {
		s.dec.Close()
	}
}

func isValidHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for i := range len(hash) {
		c := hash[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (s *Store) blobPath(hash string) (string, error) {
	if !isValidHash(hash) {
		return "", fmt.Errorf("invalid snapshot blob hash: %q", hash)
	}
	return filepath.Join(s.blobDir, hash[:2], hash+".zst"), nil
}

// HasBlob reports whether the blob for hash exists on disk.
func (s *Store) HasBlob(hash string) bool {
	if s == nil {
		return false
	}
	p, err := s.blobPath(hash)
	if err != nil {
		return false
	}
	info, err := os.Stat(p) // #nosec G703 -- hash validated to 64 hex chars
	return err == nil && !info.IsDir()
}

// PutBlob computes the SHA-256 of data and writes its zstd-compressed blob
// atomically if not already present.
func (s *Store) PutBlob(data []byte) (string, error) {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	target, err := s.blobPath(hash)
	if err != nil {
		return "", err
	}
	if info, statErr := os.Stat(target); statErr == nil && !info.IsDir() { // #nosec G703 -- hash validated to 64 hex chars
		return hash, nil
	}
	shardDir := filepath.Dir(target)
	if err := os.MkdirAll(shardDir, 0o750); err != nil {
		return "", fmt.Errorf("create blob shard dir: %w", err)
	}

	compressed := s.enc.EncodeAll(data, make([]byte, 0, len(data)/2+64))
	tmp, err := os.CreateTemp(shardDir, hash+".*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp blob: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(compressed); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", fmt.Errorf("write temp blob: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", fmt.Errorf("close temp blob: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		// Another goroutine may have published the identical content concurrently.
		if info, statErr := os.Stat(target); statErr == nil && !info.IsDir() { // #nosec G703 -- hash validated to 64 hex chars
			cleanup()
			return hash, nil
		}
		cleanup()
		return "", fmt.Errorf("publish blob: %w", err)
	}
	return hash, nil
}

// ReadBlob loads, decompresses, and verifies the SHA-256 integrity of a blob.
func (s *Store) ReadBlob(hash string) ([]byte, error) {
	if s == nil {
		return nil, ErrBlobNotFound
	}
	target, err := s.blobPath(hash)
	if err != nil {
		return nil, err
	}
	compressed, err := os.ReadFile(target) // #nosec G304 -- hash validated to 64 lowercase hex chars
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrBlobNotFound, hash)
		}
		return nil, err
	}
	plain, err := s.dec.DecodeAll(compressed, nil)
	if err != nil {
		return nil, fmt.Errorf("decompress blob %s: %w", hash, err)
	}
	sum := sha256.Sum256(plain)
	if hex.EncodeToString(sum[:]) != hash {
		return nil, fmt.Errorf("corrupted snapshot blob %s", hash)
	}
	return plain, nil
}

// Sweep deletes unreferenced blobs older than grace (protecting in-flight
// captures) and returns the number of removed files.
func (s *Store) Sweep(referenced map[string]struct{}, grace time.Duration) (int, error) {
	if s == nil {
		return 0, nil
	}
	shards, err := os.ReadDir(s.blobDir) // #nosec G703 -- managed snapshot blob root
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	cutoff := time.Now().Add(-grace)
	removed := 0
	for _, shard := range shards {
		if !shard.IsDir() || len(shard.Name()) != 2 {
			continue
		}
		shardDir := filepath.Join(s.blobDir, shard.Name())
		entries, readErr := os.ReadDir(shardDir) // #nosec G703 -- 2-char hex shard under blobDir
		if readErr != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".zst") {
				continue
			}
			hash := strings.TrimSuffix(name, ".zst")
			if !isValidHash(hash) {
				continue
			}
			if _, keep := referenced[hash]; keep {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil {
				continue
			}
			if grace > 0 && info.ModTime().After(cutoff) {
				continue
			}
			if rmErr := os.Remove(filepath.Join(shardDir, name)); rmErr == nil { // #nosec G703 -- validated 64-hex blob name under managed blobDir
				removed++
			}
		}
	}
	return removed, nil
}
