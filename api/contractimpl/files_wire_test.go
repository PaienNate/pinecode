package contractimpl_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestFileBytesAndUnsupportedMutation(t *testing.T) {
	app, dir := newApp(t)
	query := "?location%5Bdirectory%5D=" + url.QueryEscape(dir)
	data := []byte{0, 1, 2, 255}
	request := httptest.NewRequest(http.MethodPost, "/api/experimental/fs/write"+query+"&path=sub%2Fbytes.bin", bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/octet-stream")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, request)
	if w.Code != 200 {
		t.Fatalf("write %d %s", w.Code, w.Body.String())
	}
	raw, err := os.ReadFile(filepath.Join(dir, "sub", "bytes.bin"))
	if err != nil || !bytes.Equal(raw, data) {
		t.Fatalf("file=%x err=%v", raw, err)
	}
	status, raw := get(t, app, "/api/fs/content"+query+"&path=sub%2Fbytes.bin")
	if status != 200 || !bytes.Equal(raw, data) {
		t.Fatalf("read %d %x", status, raw)
	}
	status, _ = get(t, app, "/api/fs/content"+query+"&path=..%2Foutside")
	if status < 400 {
		t.Fatalf("outside read status %d", status)
	}
}
func TestMissingWriteDoesNotReportSuccess(t *testing.T) {
	app, _ := newApp(t)
	code, body := post(t, app, "/api/session/ses_no/background", nil)
	if code != 501 {
		t.Fatalf("unsupported write %d %s", code, body)
	}
}

func TestFileLocationCannotGrantItselfAccess(t *testing.T) {
	app, _ := newApp(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "fixture"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	code, body := get(t, app, "/api/fs/content?path=fixture&location%5Bdirectory%5D="+url.QueryEscape(outside))
	if code != 403 {
		t.Fatalf("outside workspace returned %d: %s", code, body)
	}
}
