package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"auth/utils"
)

func TestStaticDeepLink(t *testing.T) {
	dir := t.TempDir()
	const index = "<!doctype html><html><head><title>PineCode</title></head><body>app</body></html>"
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	mountStatic(router, &utils.AppConfig{UIOverwrite: dir})
	for _, path := range []string{"/", "/files", "/server/example/session/example"} {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("deep link = %d, location %q", recorder.Code, recorder.Header().Get("Location"))
			}
			body := recorder.Body.String()
			if !strings.Contains(body, versionMeta()) {
				t.Fatalf("body misses the version meta: %q", body)
			}
			if !strings.Contains(body, "<title>PineCode</title>") {
				t.Fatalf("body lost the document: %q", body)
			}
		})
	}
	t.Run("/api/unknown", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/unknown", nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("API status = %d", recorder.Code)
		}
	})
}

func TestStaticIndexWithoutHeadIsServedUnchanged(t *testing.T) {
	dir := t.TempDir()
	const index = "<!doctype html><title>PineCode</title>"
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	mountStatic(router, &utils.AppConfig{UIOverwrite: dir})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if recorder.Body.String() != index {
		t.Fatalf("body = %q, want it unchanged", recorder.Body.String())
	}
}

func TestStaticMissingIndexIsNotFound(t *testing.T) {
	dir := t.TempDir()
	router := gin.New()
	mountStatic(router, &utils.AppConfig{UIOverwrite: dir})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an unbuilt UI", recorder.Code)
	}
}
