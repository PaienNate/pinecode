package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"auth/internal/host/version"
	"auth/utils"
)

const spaIndex = "<!doctype html><html><head><title>PineCode</title></head><body><div id=root></div></body></html>"

func versionMeta() string {
	return `<meta name="pinecode-version" content="` + version.Short() + `">`
}

func TestStaticSPAFallbackServesDeepLinkWithoutRedirect(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(spaIndex), 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	mountStatic(router, &utils.AppConfig{UIOverwrite: dir})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/server/local/session/smoke", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("deep link: %d %s", w.Code, w.Body)
	}
	if location := w.Header().Get("Location"); location != "" {
		t.Fatalf("deep link redirected to %q", location)
	}
	if !strings.Contains(w.Body.String(), versionMeta()) {
		t.Fatalf("deep link misses the version meta: %s", w.Body)
	}
}

func TestStaticSPAServesVersionOnRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(spaIndex), 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	mountStatic(router, &utils.AppConfig{UIOverwrite: dir})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("root: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), versionMeta()) {
		t.Fatalf("root misses the version meta: %s", w.Body)
	}
	if !strings.Contains(w.Body.String(), "<title>PineCode</title>") {
		t.Fatalf("root lost the document: %s", w.Body)
	}
}
