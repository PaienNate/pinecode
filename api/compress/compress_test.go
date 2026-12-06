package compress_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"

	"auth/api/compress"
)

func newRouter(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(compress.Request(), compress.Response())
	router.GET("/", handler)
	router.POST("/", handler)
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

func get(t *testing.T, router *gin.Engine, acceptEncoding string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	if acceptEncoding != "" {
		request.Header.Set("Accept-Encoding", acceptEncoding)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestResponseNegotiatesZstdOverGzip(t *testing.T) {
	router := newRouter(jsonHandler)

	recorder := get(t, router, "gzip, zstd")

	if got := recorder.Header().Get("Content-Encoding"); got != "zstd" {
		t.Fatalf("content-encoding = %q, want zstd", got)
	}
	if got := recorder.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("vary = %q", got)
	}
	if body := decode(t, "zstd", recorder.Body.Bytes()); !strings.Contains(body, "pinecode") {
		t.Fatalf("body = %q", body)
	}
}

func TestResponseFallsBackToGzip(t *testing.T) {
	router := newRouter(jsonHandler)

	recorder := get(t, router, "gzip")

	if got := recorder.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content-encoding = %q, want gzip", got)
	}
	if body := decode(t, "gzip", recorder.Body.Bytes()); !strings.Contains(body, "pinecode") {
		t.Fatalf("body = %q", body)
	}
}

func TestResponseStaysUncompressedWithoutAcceptEncoding(t *testing.T) {
	router := newRouter(jsonHandler)

	recorder := get(t, router, "")

	if got := recorder.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding = %q, want none", got)
	}
	if !strings.Contains(recorder.Body.String(), "pinecode") {
		t.Fatalf("body = %q", recorder.Body.String())
	}
}

func TestResponseLeavesSmallAndStreamedBodiesAlone(t *testing.T) {
	router := newRouter(func(c *gin.Context) {
		c.String(http.StatusOK, "tiny")
	})
	if got := get(t, router, "gzip").Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("small body content-encoding = %q", got)
	}

	stream := newRouter(func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.String(http.StatusOK, strings.Repeat("data: one\n\n", 100))
	})
	recorder := get(t, stream, "gzip")
	if got := recorder.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("stream content-encoding = %q", got)
	}
	if !strings.Contains(recorder.Body.String(), "data: one") {
		t.Fatalf("stream body = %q", recorder.Body.String())
	}
}

func TestResponseLeavesCompressedTypesAlone(t *testing.T) {
	router := newRouter(func(c *gin.Context) {
		c.Header("Content-Type", "image/png")
		c.String(http.StatusOK, strings.Repeat("pngbytes", 200))
	})

	if got := get(t, router, "gzip").Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("png content-encoding = %q", got)
	}
}

func TestRequestReadsGzipAndZstdBodies(t *testing.T) {
	router := newRouter(echoHandler)
	payload := strings.Repeat("decompress me ", 100)

	for _, testCase := range []struct {
		encoding string
		body     []byte
	}{
		{"gzip", gzipped(t, payload)},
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

func TestRequestRejectsAnUnknownEncoding(t *testing.T) {
	router := newRouter(echoHandler)

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("payload"))
	request.Header.Set("Content-Encoding", "br")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415", recorder.Code)
	}
}
