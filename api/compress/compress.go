// Package compress configures github.com/aurowora/compress for Gin with
// production defaults: ZSTD > Brotli (level 4) > GZIP priority, Deflate
// disabled, SSE/range/pre-compressed asset exclusions, and single-step request
// decompression guarded against unsupported encodings.
package compress

import (
	"net/http"
	"path"
	"strings"

	auroworacompress "github.com/aurowora/compress"
	"github.com/gin-gonic/gin"
)

const (
	// minCompressBytes skips tiny payloads where framing overhead outweighs savings.
	minCompressBytes = 1024
	// brotliDynamicLevel (4) is the standard sweet spot for on-the-fly HTTP compression:
	// substantially faster than BrotliDefaultCompression (6) with near-identical ratio.
	brotliDynamicLevel = 4
)

// precompressedExts lists file extensions that are already compressed and would
// waste CPU if re-compressed.
var precompressedExts = map[string]struct{}{
	".png":   {},
	".jpg":   {},
	".jpeg":  {},
	".gif":   {},
	".webp":  {},
	".avif":  {},
	".ico":   {},
	".woff":  {},
	".woff2": {},
	".mp3":   {},
	".mp4":   {},
	".webm":  {},
	".ogg":   {},
	".zip":   {},
	".gz":    {},
	".br":    {},
	".zst":   {},
	".7z":    {},
	".rar":   {},
	".pdf":   {},
}

// Middleware returns a Gin middleware backed by github.com/aurowora/compress.
//
// Important: install a body-size limiter (http.MaxBytesReader) AFTER this
// middleware to defend against decompression bombs (zip bombs).
func Middleware() gin.HandlerFunc {
	handler := auroworacompress.Compress(
		auroworacompress.WithAlgo(auroworacompress.ZSTD, true),
		auroworacompress.WithPriority(auroworacompress.ZSTD, 400),
		auroworacompress.WithCompressLevel(auroworacompress.ZSTD, auroworacompress.ZstdSpeedDefault),

		auroworacompress.WithAlgo(auroworacompress.BROTLI, true),
		auroworacompress.WithPriority(auroworacompress.BROTLI, 300),
		auroworacompress.WithCompressLevel(auroworacompress.BROTLI, brotliDynamicLevel),

		auroworacompress.WithAlgo(auroworacompress.GZIP, true),
		auroworacompress.WithPriority(auroworacompress.GZIP, 200),
		auroworacompress.WithCompressLevel(auroworacompress.GZIP, auroworacompress.GzFlateDefault),

		// Disable raw deflate (legacy ambiguity across proxies/browsers; superseded by gzip/br/zstd).
		auroworacompress.WithAlgo(auroworacompress.DEFLATE, false),

		auroworacompress.WithMinCompressBytes(minCompressBytes),
		auroworacompress.WithDecompressBody(true),
		auroworacompress.WithMaxDecodeSteps(1),
		auroworacompress.WithExcludeFunc(shouldExclude),
	)

	return func(c *gin.Context) {
		if !requestEncodingSupported(c.GetHeader("Content-Encoding")) {
			c.AbortWithStatusJSON(http.StatusUnsupportedMediaType, gin.H{"error": "unsupported content encoding"})
			return
		}
		handler(c)
	}
}

func requestEncodingSupported(header string) bool {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return true
	}
	parts := strings.Split(trimmed, ",")
	if len(parts) > 1 {
		// MaxDecodeSteps is 1: reject stacked encodings cleanly rather than passing undecoded layers through.
		return false
	}
	switch strings.ToLower(strings.TrimSpace(parts[0])) {
	case "", "identity", auroworacompress.ZSTD, auroworacompress.BROTLI, auroworacompress.GZIP:
		return true
	default:
		return false
	}
}

func shouldExclude(c *gin.Context) bool {
	if c.GetHeader("Range") != "" {
		return true
	}
	if strings.Contains(strings.ToLower(c.GetHeader("Accept")), "text/event-stream") {
		return true
	}
	if strings.Contains(strings.ToLower(c.GetHeader("Connection")), "upgrade") {
		return true
	}

	urlPath := c.Request.URL.Path
	if urlPath == "/api/event" || strings.HasPrefix(urlPath, "/api/experimental/media/") ||
		((strings.HasPrefix(urlPath, "/redisui/") || strings.HasPrefix(urlPath, "/mqttui/")) && strings.Contains(urlPath, "/stream")) {
		return true
	}

	ext := strings.ToLower(path.Ext(urlPath))
	_, skip := precompressedExts[ext]
	return skip
}
