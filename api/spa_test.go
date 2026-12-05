package api

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"auth/utils"
	"github.com/gin-gonic/gin"
)

func TestStaticSPAFallbackServesDeepLinkWithoutRedirect(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<title>PineCode</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	mountStatic(router, &utils.AppConfig{UIOverwrite: dir})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/server/local/session/smoke", nil))
	if w.Code != 200 || w.Body.String() != "<title>PineCode</title>" {
		t.Fatalf("deep link: %d %s", w.Code, w.Body)
	}
}
