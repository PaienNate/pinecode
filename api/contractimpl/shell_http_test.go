package contractimpl_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"auth/api/contract"
	"auth/service/session"
)

func TestSessionShellLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX shell syntax")
	}
	app, dir, db := newAppWithDB(t)
	row, err := session.Create(db, session.CreateInput{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	code, body := post(t, app, "/api/session/"+row.ID+"/shell", map[string]string{"id": "sh_fixture", "command": "printf fixture-output; exit 3"})
	if code != 204 {
		t.Fatalf("start: %d %s", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, body = get(t, app, "/api/shell/sh_fixture")
		var info contract.ShellGetResponseBody
		if err := json.Unmarshal(body, &info); err != nil || code != 200 {
			t.Fatalf("get: %d %s (%v)", code, body, err)
		}
		if info.Data.Status == "exited" {
			if info.Data.Exit == nil || *info.Data.Exit != 3 || info.Data.Cwd != dir {
				t.Fatalf("unexpected shell: %s", body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("command did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	code, body = get(t, app, "/api/shell/sh_fixture/output?cursor=8&limit=6")
	var output contract.ShellOutputResponseBody
	if err := json.Unmarshal(body, &output); err != nil || code != 200 || output.Data.Output != "output" || output.Data.Cursor != 14 {
		t.Fatalf("output: %d %s (%v)", code, body, err)
	}
	code, body = get(t, app, "/api/shell")
	if code != 200 || strings.Contains(string(body), "sh_fixture") {
		t.Fatalf("completed shell still listed as running: %d %s", code, body)
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/shell/sh_fixture", nil))
	if w.Code != 204 {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	code, body = get(t, app, "/api/shell/sh_fixture")
	if code != 404 {
		t.Fatalf("get removed shell: %d %s", code, body)
	}
}
