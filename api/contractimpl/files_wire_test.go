package contractimpl_test

import (
	"bytes"
	"errors"
	"io"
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

// fs.list takes an absolute path as "list this folder", the same way fs.read
// takes an absolute path as "read this file". An absolute path that does not
// exist under the location directory (for example a virtual "/api/..." prefix
// the UI passes) must not fail with "path is outside workspace": the reference
// contract lists it and keeps entry paths relative to the location.
func TestFileListAbsolutePathOutsideLocation(t *testing.T) {
	app, dir := newApp(t)
	query := "&location%5Bdirectory%5D=" + url.QueryEscape(dir)

	// An absolute path that exists: the sibling of the location directory.
	sibling := filepath.Join(filepath.Dir(dir), "sibling-"+filepath.Base(dir))
	if err := os.MkdirAll(sibling, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sibling, "inside.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	code, body := get(t, app, "/api/fs/list?path="+url.QueryEscape(sibling)+query)
	if code != 200 {
		t.Fatalf("absolute existing dir list = %d: %s", code, body)
	}
	if !bytes.Contains(body, []byte("inside.txt")) {
		t.Fatalf("list body missing entry: %s", body)
	}

	// An absolute path that does not exist on the host at all (the /api case):
	// it must fail as "not found", never as "path is outside workspace" (400).
	missing := filepath.Join(string(filepath.Separator), "pinecode-nonexistent-"+filepath.Base(dir), "child")
	code, body = get(t, app, "/api/fs/list?path="+url.QueryEscape(missing)+query)
	if code == http.StatusBadRequest || bytes.Contains(body, []byte("outside workspace")) {
		t.Fatalf("absolute missing dir list = %d (must not be outside workspace): %s", code, body)
	}
}

// The server works on the machine it runs on: a location may name any directory,
// which is what lets the project picker open a folder the process was not
// started in.
func TestFileLocationMayOpenAnyDirectory(t *testing.T) {
	app, _ := newApp(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "fixture"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	code, body := get(t, app, "/api/fs/content?path=fixture&location%5Bdirectory%5D="+url.QueryEscape(outside))
	if code != 200 || string(body) != "private" {
		t.Fatalf("outside directory returned %d: %s", code, body)
	}
}

func TestWorkspaceUpload(t *testing.T) {
	app, dir := newApp(t)
	parent := filepath.Join(dir, "sub")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	upload := func(path string, body io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/fs/upload?path="+url.QueryEscape(path), body)
		req.Header.Set("Content-Type", "application/octet-stream")
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec
	}
	data := []byte{0, 2, 255}
	if rec := upload("sub/file.bin", bytes.NewReader(data)); rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	if rec := upload("sub/file.bin", bytes.NewReader([]byte("replace"))); rec.Code != 409 {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body)
	}
	if raw, err := os.ReadFile(filepath.Join(parent, "file.bin")); err != nil || !bytes.Equal(raw, data) {
		t.Fatalf("file = %x, err = %v", raw, err)
	}
	outcomes := make(chan int, 2)
	for range 2 {
		go func() { outcomes <- upload("sub/race.bin", bytes.NewReader(data)).Code }()
	}
	a, b := <-outcomes, <-outcomes
	if (a != 200 || b != 409) && (a != 409 || b != 200) {
		t.Fatalf("concurrent statuses: %d and %d", a, b)
	}
	if rec := upload("sub/big.bin", bytes.NewReader(make([]byte, (20<<20)+1))); rec.Code != 413 {
		t.Fatalf("oversize: %d", rec.Code)
	}
	if rec := upload("sub/partial.bin", io.MultiReader(bytes.NewReader(data), interruptedUpload{})); rec.Code < 400 {
		t.Fatalf("interrupted upload: %d", rec.Code)
	}
	if rec := upload("missing/file.bin", bytes.NewReader(data)); rec.Code < 400 {
		t.Fatalf("missing parent: %d", rec.Code)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries after rejected uploads: %v, err = %v", entries, err)
	}
}

type interruptedUpload struct{}

func (interruptedUpload) Read([]byte) (int, error) { return 0, errors.New("upload disconnected") }

func TestPersonalFiles(t *testing.T) {
	app, workspace := newApp(t)
	personal := t.TempDir()
	t.Setenv("PINECODE_PERSONAL_FILE_ROOT", personal)
	call := func(method, route string, body []byte, authenticated bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, route, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/octet-stream")
		if authenticated {
			req.SetBasicAuth("opencode", "test-password")
		}
		res := httptest.NewRecorder()
		app.ServeHTTP(res, req)
		return res
	}
	check := func(got *httptest.ResponseRecorder, want int) {
		t.Helper()
		if got.Code != want {
			t.Fatalf("status = %d, want %d: %s", got.Code, want, got.Body)
		}
	}
	const base = "/api/personal/files/"
	check(call(http.MethodGet, base+"list", nil, true), 200)
	check(call(http.MethodPost, base+"mkdir?path=docs", nil, true), 204)
	data := []byte{0, 10, 255}
	check(call(http.MethodPost, base+"upload?path=docs/note.bin", data, true), 200)
	check(call(http.MethodPost, base+"upload?path=docs/note.bin", nil, true), 409)
	check(call(http.MethodPost, base+"upload?path=docs/empty.bin", nil, true), 200)
	list := call(http.MethodGet, base+"list?path=docs", nil, true)
	check(list, 200)
	if !bytes.Contains(list.Body.Bytes(), []byte("docs/note.bin")) {
		t.Fatal(list.Body.String())
	}
	download := call(http.MethodGet, base+"download?path=docs/note.bin", nil, true)
	check(download, 200)
	if !bytes.Equal(download.Body.Bytes(), data) || download.Header().Get("Content-Disposition") == "" {
		t.Fatalf("download = %v %x", download.Header(), download.Body.Bytes())
	}
	// The file API serves the machine, so a personal-files folder is readable
	// like any other directory.
	content := call(http.MethodGet, "/api/fs/content?path=docs/note.bin&location%5Bdirectory%5D="+url.QueryEscape(personal), nil, true)
	check(content, 200)
	if !bytes.Equal(content.Body.Bytes(), data) {
		t.Fatalf("content = %x, want %x", content.Body.Bytes(), data)
	}
	if err := os.WriteFile(filepath.Join(workspace, "secret"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(workspace, filepath.Join(personal, "external")); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{base + "list?path=..", base + "download?path=external/secret"} {
		if got := call(http.MethodGet, route, nil, true); got.Code < 400 {
			t.Fatalf("outside root: %s = %d", route, got.Code)
		}
	}
	// Unset PINECODE_PERSONAL_FILE_ROOT defaults to the process user's home directory
	// and allows managing any host directory (including outside home).
	home := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "hello.txt"), []byte("hi"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PINECODE_PERSONAL_FILE_ROOT", "")
	t.Setenv("HOME", home)
	homeList := call(http.MethodGet, base+"list", nil, true)
	check(homeList, 200)
	if !bytes.Contains(homeList.Body.Bytes(), []byte("hello.txt")) {
		t.Fatalf("home list missing hello.txt: %s", homeList.Body.String())
	}
	otherSub := filepath.Join(other, "created")
	check(call(http.MethodPost, base+"mkdir?path="+url.QueryEscape(otherSub), nil, true), 204)
	otherFile := filepath.Join(otherSub, "out.bin")
	check(call(http.MethodPost, base+"upload?path="+url.QueryEscape(otherFile), data, true), 200)
	otherList := call(http.MethodGet, base+"list?path="+url.QueryEscape(otherSub), nil, true)
	check(otherList, 200)
	if !bytes.Contains(otherList.Body.Bytes(), []byte("out.bin")) {
		t.Fatalf("other list missing out.bin: %s", otherList.Body.String())
	}
	otherDownload := call(http.MethodGet, base+"download?path="+url.QueryEscape(otherFile), nil, true)
	check(otherDownload, 200)
	if !bytes.Equal(otherDownload.Body.Bytes(), data) {
		t.Fatalf("other download = %x, want %x", otherDownload.Body.Bytes(), data)
	}
}

func TestFileMkdirAndRename(t *testing.T) {
	app, dir := newApp(t)
	query := "?location%5Bdirectory%5D=" + url.QueryEscape(dir)

	// Relative mkdir inside workspace
	if code, body := post(t, app, "/api/fs/mkdir"+query, map[string]string{"path": "alpha"}); code != 200 {
		t.Fatalf("mkdir relative: %d %s", code, body)
	}
	if info, err := os.Stat(filepath.Join(dir, "alpha")); err != nil || !info.IsDir() {
		t.Fatalf("alpha dir missing: info=%v err=%v", info, err)
	}
	// Duplicate mkdir -> 409
	if code, body := post(t, app, "/api/fs/mkdir"+query, map[string]string{"path": "alpha"}); code != 409 {
		t.Fatalf("mkdir duplicate: want 409 got %d %s", code, body)
	}
	// Traversal rejected
	if code, body := post(t, app, "/api/fs/mkdir"+query, map[string]string{"path": "../escape"}); code < 400 {
		t.Fatalf("mkdir traversal: want 4xx got %d %s", code, body)
	}

	// Absolute mkdir (used by Open Project dialog on any host path)
	hostRoot := t.TempDir()
	absFolder := filepath.Join(hostRoot, "New Folder")
	if code, body := post(t, app, "/api/fs/mkdir"+query, map[string]string{"path": absFolder}); code != 200 {
		t.Fatalf("mkdir absolute: %d %s", code, body)
	}
	if info, err := os.Stat(absFolder); err != nil || !info.IsDir() {
		t.Fatalf("absFolder missing: info=%v err=%v", info, err)
	}

	// Absolute rename (used by Open Project dialog)
	absRenamed := filepath.Join(hostRoot, "Renamed Project")
	if code, body := post(t, app, "/api/fs/rename"+query, map[string]string{"from": absFolder, "to": absRenamed}); code != 200 {
		t.Fatalf("rename absolute: %d %s", code, body)
	}
	if _, err := os.Stat(absFolder); !os.IsNotExist(err) {
		t.Fatalf("old absFolder still exists: %v", err)
	}
	if info, err := os.Stat(absRenamed); err != nil || !info.IsDir() {
		t.Fatalf("absRenamed missing: info=%v err=%v", info, err)
	}

	// Relative rename and conflict
	if code, body := post(t, app, "/api/fs/mkdir"+query, map[string]string{"path": "beta"}); code != 200 {
		t.Fatalf("mkdir beta: %d %s", code, body)
	}
	if code, body := post(t, app, "/api/fs/rename"+query, map[string]string{"from": "alpha", "to": "beta"}); code != 409 {
		t.Fatalf("rename conflict: want 409 got %d %s", code, body)
	}
	if code, body := post(t, app, "/api/fs/rename"+query, map[string]string{"from": "alpha", "to": "gamma"}); code != 200 {
		t.Fatalf("rename relative: %d %s", code, body)
	}
	if info, err := os.Stat(filepath.Join(dir, "gamma")); err != nil || !info.IsDir() {
		t.Fatalf("gamma missing: info=%v err=%v", info, err)
	}
}
