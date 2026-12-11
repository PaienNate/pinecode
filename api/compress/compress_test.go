package compress_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"

	"auth/api/compress"
)

func newRouter(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(compress.Middleware())
	router.GET("/", handler)
	router.POST("/", handler)
	router.GET("/api/event", handler)
	router.GET("/api/experimental/media/:hash", handler)
	router.GET("/assets/:name", handler)
	return router
}

func jsonHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"body": strings.Repeat("pinecode ", 200)})
}

func echoHandler(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.String(http.StatusBadRequest, err.Error())
		return
	}
	c.String(http.StatusOK, string(body))
}

func gzipped(t *testing.T, payload string) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := gzip.NewWriter(&out)
	if _, err := writer.Write([]byte(payload)); err != nil {
		t.Fatalf("gzip: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return out.Bytes()
}

func brotlied(t *testing.T, payload string) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := brotli.NewWriterLevel(&out, 4)
	if _, err := writer.Write([]byte(payload)); err != nil {
		t.Fatalf("brotli: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("brotli close: %v", err)
	}
	return out.Bytes()
}

func zstded(t *testing.T, payload string) []byte {
	t.Helper()
	var out bytes.Buffer
	writer, err := zstd.NewWriter(&out)
	if err != nil {
		t.Fatalf("zstd writer: %v", err)
	}
	if _, err := writer.Write([]byte(payload)); err != nil {
		t.Fatalf("zstd write: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("zstd close: %v", err)
	}
	return out.Bytes()
}

func decode(t *testing.T, encoding string, body []byte) string {
	t.Helper()
	switch encoding {
	case "gzip":
		reader, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Fatalf("gzip reader: %v", err)
		}
		defer reader.Close()
		decoded, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("gzip read: %v", err)
		}
		return string(decoded)
	case "br":
		decoded, err := io.ReadAll(brotli.NewReader(bytes.NewReader(body)))
		if err != nil {
			t.Fatalf("brotli read: %v", err)
		}
		return string(decoded)
	case "zstd":
		reader, err := zstd.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Fatalf("zstd reader: %v", err)
		}
		defer reader.Close()
		decoded, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("zstd read: %v", err)
		}
		return string(decoded)
	default:
		return string(body)
	}
}

func getPath(t *testing.T, router *gin.Engine, target, acceptEncoding string, extraHeaders map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	if acceptEncoding != "" {
		request.Header.Set("Accept-Encoding", acceptEncoding)
	}
	for k, v := range extraHeaders {
		request.Header.Set(k, v)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestResponsePriorityZstdThenBrotliThenGzip(t *testing.T) {
	router := newRouter(jsonHandler)

	// ZSTD wins over Brotli and Gzip when client accepts all equally.
	rec := getPath(t, router, "/", "gzip, br, zstd", nil)
	if got := rec.Header().Get("Content-Encoding"); got != "zstd" {
		t.Fatalf("content-encoding = %q, want zstd", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("vary = %q", got)
	}
	if body := decode(t, "zstd", rec.Body.Bytes()); !strings.Contains(body, "pinecode") {
		t.Fatalf("body = %q", body)
	}

	// Brotli wins over Gzip when ZSTD is absent.
	rec = getPath(t, router, "/", "gzip, br", nil)
	if got := rec.Header().Get("Content-Encoding"); got != "br" {
		t.Fatalf("content-encoding = %q, want br", got)
	}
	if body := decode(t, "br", rec.Body.Bytes()); !strings.Contains(body, "pinecode") {
		t.Fatalf("body = %q", body)
	}

	// Gzip fallback works.
	rec = getPath(t, router, "/", "gzip", nil)
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content-encoding = %q, want gzip", got)
	}
	if body := decode(t, "gzip", rec.Body.Bytes()); !strings.Contains(body, "pinecode") {
		t.Fatalf("body = %q", body)
	}

	// Deflate is disabled.
	rec = getPath(t, router, "/", "deflate", nil)
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("deflate content-encoding = %q, want empty", got)
	}
}

func TestResponseStaysUncompressedWithoutAcceptEncoding(t *testing.T) {
	router := newRouter(jsonHandler)

	recorder := getPath(t, router, "/", "", nil)
	if got := recorder.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding = %q, want none", got)
	}
	if !strings.Contains(recorder.Body.String(), "pinecode") {
		t.Fatalf("body = %q", recorder.Body.String())
	}
}

func TestResponseSkipsSmallSSEMediaRangeAndPrecompressedAssets(t *testing.T) {
	small := newRouter(func(c *gin.Context) {
		c.String(http.StatusOK, "tiny")
	})
	if got := getPath(t, small, "/", "zstd, br, gzip", nil).Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("small body content-encoding = %q", got)
	}

	stream := newRouter(func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.String(http.StatusOK, strings.Repeat("data: one\n\n", 100))
	})
	// /api/event must skip compression even when Accept is */* (e.g. curl).
	rec := getPath(t, stream, "/api/event", "zstd, gzip", map[string]string{"Accept": "*/*"})
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("/api/event content-encoding = %q", got)
	}
	if !strings.Contains(rec.Body.String(), "data: one") {
		t.Fatalf("/api/event body = %q", rec.Body.String())
	}

	// Any route with Accept: text/event-stream must skip compression.
	if got := getPath(t, stream, "/", "gzip", map[string]string{"Accept": "text/event-stream"}).Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("event-stream accept content-encoding = %q", got)
	}

	// Pre-compressed static assets, media endpoint, and Range requests skip compression.
	large := newRouter(jsonHandler)
	if got := getPath(t, large, "/assets/logo.png", "zstd, gzip", nil).Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("png content-encoding = %q", got)
	}
	if got := getPath(t, large, "/api/experimental/media/abc123", "zstd, gzip", nil).Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("media content-encoding = %q", got)
	}
	if got := getPath(t, large, "/", "zstd, gzip", map[string]string{"Range": "bytes=0-100"}).Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("range content-encoding = %q", got)
	}
}

func TestRequestReadsGzipBrotliAndZstdBodies(t *testing.T) {
	router := newRouter(echoHandler)
	payload := strings.Repeat("decompress me ", 100)

	for _, testCase := range []struct {
		encoding string
		body     []byte
	}{
		{"gzip", gzipped(t, payload)},
		{"br", brotlied(t, payload)},
		{"zstd", zstded(t, payload)},
	} {
		t.Run(testCase.encoding, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(testCase.body))
			request.Header.Set("Content-Encoding", testCase.encoding)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
			}
			if recorder.Body.String() != payload {
				t.Fatalf("body = %q, want the plain payload", recorder.Body.String())
			}
		})
	}
}

func TestRequestRejectsUnsupportedOrStackedEncodings(t *testing.T) {
	router := newRouter(echoHandler)

	for _, encoding := range []string{"deflate", "lz4", "gzip, zstd"} {
		t.Run(encoding, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("payload"))
			request.Header.Set("Content-Encoding", encoding)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusUnsupportedMediaType {
				t.Fatalf("encoding %q status = %d, want 415", encoding, recorder.Code)
			}
		})
	}
}
