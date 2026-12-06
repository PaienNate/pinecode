package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"auth/utils"
	"github.com/gin-gonic/gin"
)

func TestStaticDeepLink(t *testing.T) {
	dir := t.TempDir()
	const index = "<!doctype html><title>PineCode</title>"
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	mountStatic(router, &utils.AppConfig{UIOverwrite: dir})
	for _, path := range []string{"/files", "/server/example/session/example", "/api/unknown"} {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
			if path == "/api/unknown" {
				if recorder.Code != 404 {
					t.Fatalf("API status = %d", recorder.Code)
				}
			} else if recorder.Code != 200 || recorder.Body.String() != index {
				t.Fatalf("deep link = %d %q, location %q", recorder.Code, recorder.Body.String(), recorder.Header().Get("Location"))
			}
		})
	}
}
