// Package compress negotiates response compression and decompresses request
// bodies. The Web UI is served by the same binary it talks to, so both
// directions spend the same wire.
package compress

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
)

const (
	// minSize is the smallest body worth compressing: below it the framing costs
	// more than the saved bytes. A body of unknown length is compressed from its
	// first chunk when that chunk already reaches this size.
	minSize = 512
	// maxRequestBytes caps a decompressed request body, so a small compressed
	// payload cannot expand into an unbounded allocation.
	maxRequestBytes = 64 << 20
)

var (
	gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}
	// A zstd encoder allocates several buffers, so it is expensive enough to reuse.
	zstdWriters = sync.Pool{New: func() any {
		writer, err := zstd.NewWriter(io.Discard, zstd.WithEncoderLevel(zstd.SpeedDefault))
		if err != nil {
			panic("compress: zstd writer: " + err.Error())
		}
		return writer
	}}
	zstdReaders = sync.Pool{New: func() any {
		reader, err := zstd.NewReader(
			nil,
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderLowmem(true),
			zstd.WithDecoderMaxWindow(maxRequestBytes),
		)
		if err != nil {
			panic("compress: zstd reader: " + err.Error())
		}
		return reader
	}}
)

// Request decompresses a gzip or zstd request body and hands the handler plain
// bytes. An encoding this server cannot read fails with 415 rather than being
// parsed as if it were plain text.
func Request() gin.HandlerFunc {
	return func(c *gin.Context) {
		encoding := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Encoding")))
		if encoding == "" || encoding == "identity" {
			c.Next()
			return
		}

		var reader io.Reader
		switch encoding {
		case "gzip":
			decoded, err := gzip.NewReader(c.Request.Body)
			if err != nil {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid gzip body"})
				return
			}
			defer decoded.Close()
			reader = decoded
		case "zstd":
			decoded := zstdReaders.Get().(*zstd.Decoder)
			defer func() {
				_ = decoded.Reset(nil)
				zstdReaders.Put(decoded)
			}()
			if err := decoded.Reset(c.Request.Body); err != nil {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid zstd body"})
				return
			}
			reader = decoded
		default:
			c.AbortWithStatusJSON(http.StatusUnsupportedMediaType, gin.H{"error": "unsupported content encoding"})
			return
		}

		c.Request.Body = http.MaxBytesReader(c.Writer, io.NopCloser(reader), maxRequestBytes)
		c.Request.ContentLength = -1
		c.Request.Header.Del("Content-Encoding")
		c.Next()
	}
}

// Response compresses a response for the encoding the client accepts, zstd
// first and gzip second. Streams, partial responses and already-compressed
// payloads pass through untouched.
func Response() gin.HandlerFunc {
	return func(c *gin.Context) {
		encoding := negotiate(c.GetHeader("Accept-Encoding"))
		if encoding == "" {
			c.Next()
			return
		}

		original := c.Writer
		wrapped := &responseWriter{ResponseWriter: original, accept: encoding}
		c.Writer = wrapped
		defer func() {
			wrapped.close()
			c.Writer = original
		}()

		c.Next()
	}
}

// negotiate picks the response encoding from an Accept-Encoding header.
func negotiate(header string) string {
	zstdQuality, gzipQuality := 0.0, 0.0
	for _, part := range strings.Split(header, ",") {
		name, quality := parseEncoding(strings.TrimSpace(part))
		switch name {
		case "zstd":
			zstdQuality = quality
		case "gzip":
			gzipQuality = quality
		}
	}

	switch {
	case zstdQuality > 0:
		return "zstd"
	case gzipQuality > 0:
		return "gzip"
	default:
		return ""
	}
}

// parseEncoding reads one `name;q=0.5` element. A missing q means 1.
func parseEncoding(element string) (string, float64) {
	if element == "" {
		return "", 0
	}
	name, rest, _ := strings.Cut(element, ";")
	name = strings.ToLower(strings.TrimSpace(name))
	quality := 1.0
	rest = strings.TrimSpace(rest)
	if value, ok := strings.CutPrefix(rest, "q="); ok {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return "", 0
		}
		quality = parsed
	}
	return name, quality
}

type responseWriter struct {
	gin.ResponseWriter
	accept  string
	encoder io.WriteCloser
	decided bool
}

func (w *responseWriter) WriteHeader(code int) {
	if code == http.StatusNoContent || code == http.StatusNotModified {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseWriter) WriteHeaderNow() {
	w.decided = true
	w.ResponseWriter.WriteHeaderNow()
}

func (w *responseWriter) Write(data []byte) (int, error) {
	if !w.decided {
		if w.Header().Get("Content-Type") == "" && len(data) > 0 {
			w.Header().Set("Content-Type", http.DetectContentType(data))
		}
		w.decide(len(data))
	}
	if w.encoder == nil {
		return w.ResponseWriter.Write(data)
	}
	return w.encoder.Write(data)
}

func (w *responseWriter) WriteString(value string) (int, error) {
	return w.Write([]byte(value))
}

func (w *responseWriter) Flush() {
	if flusher, ok := w.encoder.(interface{ Flush() error }); ok {
		_ = flusher.Flush()
	}
	w.ResponseWriter.Flush()
}

// decide commits to compressing or not, once, before the first body byte.
func (w *responseWriter) decide(firstLen int) {
	w.decided = true
	header := w.Header()

	if w.accept == "" || header.Get("Content-Encoding") != "" || header.Get("Content-Range") != "" {
		return
	}
	switch w.Status() {
	case http.StatusNoContent, http.StatusNotModified, http.StatusPartialContent:
		return
	}
	if !compressible(header.Get("Content-Type")) {
		return
	}
	if length := header.Get("Content-Length"); length != "" {
		if size, err := strconv.Atoi(length); err == nil && size < minSize {
			return
		}
	} else if firstLen < minSize {
		return
	}

	header.Set("Content-Encoding", w.accept)
	header.Del("Content-Length")
	header.Add("Vary", "Accept-Encoding")

	switch w.accept {
	case "gzip":
		writer := gzipWriters.Get().(*gzip.Writer)
		writer.Reset(w.ResponseWriter)
		w.encoder = writer
	case "zstd":
		writer := zstdWriters.Get().(*zstd.Encoder)
		writer.Reset(w.ResponseWriter)
		w.encoder = writer
	}
}

// close flushes the encoder and returns it to its pool.
func (w *responseWriter) close() {
	if w.encoder == nil {
		return
	}
	switch encoder := w.encoder.(type) {
	case *gzip.Writer:
		_ = encoder.Close()
		gzipWriters.Put(encoder)
	case *zstd.Encoder:
		_ = encoder.Close()
		zstdWriters.Put(encoder)
	}
	w.encoder = nil
}

// compressible reports whether a content type is worth compressing. Images,
// fonts, archives and streams are already compressed or must not be buffered.
func compressible(contentType string) bool {
	contentType = strings.ToLower(strings.TrimSpace(contentType))
	if contentType == "" {
		return true
	}
	if mediaType, _, _ := strings.Cut(contentType, ";"); mediaType == "text/event-stream" {
		return false
	}

	switch {
	case strings.HasPrefix(contentType, "text/"),
		strings.HasPrefix(contentType, "application/json"),
		strings.HasPrefix(contentType, "application/javascript"),
		strings.HasPrefix(contentType, "application/xml"),
		strings.HasPrefix(contentType, "application/x-ndjson"),
		strings.HasPrefix(contentType, "application/wasm"),
		strings.HasPrefix(contentType, "image/svg+xml"):
		return true
	default:
		return false
	}
}
