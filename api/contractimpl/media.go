package contractimpl

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
)

type mediaEntry struct {
	mime string
	path string
}

var (
	mediaMu    sync.RWMutex
	mediaDir   = filepath.Join("data", "media")
	mediaIndex = map[string]mediaEntry{}
)

// SetMediaDir overrides the persistent directory where StoreMedia writes blobs.
func SetMediaDir(dir string) {
	mediaMu.Lock()
	defer mediaMu.Unlock()
	if strings.TrimSpace(dir) == "" {
		mediaDir = filepath.Join("data", "media")
		return
	}
	mediaDir = dir
}

func currentMediaDir() string {
	mediaMu.RLock()
	dir := mediaDir
	mediaMu.RUnlock()
	if strings.TrimSpace(dir) == "" {
		return filepath.Join("data", "media")
	}
	return dir
}

var inlineImageMimes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
}

// StoreMedia persists a content-addressed media blob so `/api/experimental/media/{hash}`
// can serve it to the browser, matching OpenCode's SessionBlob semantics.
func StoreMedia(mimeType string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	dir := currentMediaDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, hash)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return "", err
		}
	}

	mediaMu.Lock()
	mediaIndex[hash] = mediaEntry{mime: strings.TrimSpace(mimeType), path: path}
	mediaMu.Unlock()
	return hash, nil
}

// mediaGet answers GET /api/experimental/media/{hash}.
func (d Deps) mediaGet(req *contract.ExperimentalMediaGetRequest) (any, error) {
	hash := strings.TrimSpace(string(req.Hash))
	if hash == "" || strings.ContainsAny(hash, `/\..`) {
		return nil, humaBadRequest("invalid media hash")
	}

	mediaMu.RLock()
	entry, ok := mediaIndex[hash]
	mediaMu.RUnlock()

	path := entry.path
	if !ok {
		found := ""
		for _, candidate := range []string{
			filepath.Join(currentMediaDir(), hash),
			filepath.Join(os.TempDir(), "pinecode-media", hash),
		} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				found = candidate
				break
			}
		}
		if found == "" {
			return nil, humaNotFound("media blob not found: " + hash)
		}
		path = found
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, humaNotFound("media blob not found: " + hash)
	}

	mimeType := entry.mime
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	contentType := "application/octet-stream"
	if inlineImageMimes[mimeType] {
		contentType = mimeType
	}
	etag := `"` + hash + `"`

	return &contract.ExperimentalMediaGetResponse{
		Body: func(ctx huma.Context) {
			ctx.SetHeader("Cache-Control", "private, max-age=31536000, immutable")
			ctx.SetHeader("ETag", etag)
			ctx.SetHeader("X-Content-Type-Options", "nosniff")
			ctx.SetHeader("Content-Security-Policy", "default-src 'none'; sandbox")
			ctx.SetHeader("Content-Type", contentType)
			ctx.SetStatus(http.StatusOK)
			_, _ = ctx.BodyWriter().Write(data)
		},
	}, nil
}
