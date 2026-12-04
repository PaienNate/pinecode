package attachment

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
)

func TestGetContentTypeByExtension(t *testing.T) {
	safe := map[string]string{
		"photo.jpg": "image/jpeg",
		"pic.PNG":   "image/png",
		"anim.webp": "image/webp",
	}
	for fn, want := range safe {
		if got := getContentTypeByExtension(fn); got != want {
			t.Fatalf("getContentTypeByExtension(%q) = %q, want %q", fn, got, want)
		}
	}

	forcedDownload := []string{"evil.html", "xss.svg", "payload.js", "doc.pdf", "data.xml", "noext"}
	for _, fn := range forcedDownload {
		if got := getContentTypeByExtension(fn); got != "application/octet-stream" {
			t.Fatalf("getContentTypeByExtension(%q) = %q, want application/octet-stream", fn, got)
		}
	}
}

func TestSetDownloadHeaders(t *testing.T) {
	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("test", "1.0.0"))
	type dlInput struct {
		Fn string `query:"fn"`
	}
	huma.Register(api, huma.Operation{
		Method: http.MethodGet,
		Path:   "/test-dl",
	}, func(ctx context.Context, input *dlInput) (*huma.StreamResponse, error) {
		return &huma.StreamResponse{
			Body: func(hctx huma.Context) {
				setDownloadHeaders(hctx, input.Fn, 12)
				_, _ = hctx.BodyWriter().Write([]byte("hello world!"))
			},
		}, nil
	})

	req := httptest.NewRequest(http.MethodGet, "/test-dl?fn=evil.html", nil)
	resp := serveRequest(t, app, req)
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header: %q", resp.Header.Get("X-Content-Type-Options"))
	}
	if resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("unexpected content-type: %q", resp.Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("unexpected content-disposition: %q", resp.Header.Get("Content-Disposition"))
	}

	req2 := httptest.NewRequest(http.MethodGet, "/test-dl?fn=bad%0d%0aname.html", nil)
	resp2 := serveRequest(t, app, req2)
	cd2 := resp2.Header.Get("Content-Disposition")
	if !strings.HasPrefix(cd2, "attachment") || strings.ContainsAny(cd2, "\r\n") {
		t.Fatalf("unsafe content-disposition: %q", cd2)
	}
}

// serveRequest runs one request through the router and returns its response.
func serveRequest(t *testing.T, router *gin.Engine, req *http.Request) *http.Response {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder.Result()
}
