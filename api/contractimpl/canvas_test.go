package contractimpl_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools/canvastool"
)

func TestCanvasFrames(t *testing.T) {
	app, dir := newApp(t)
	if err := os.Mkdir(filepath.Join(dir, "demo"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("demo/index.html", `<!doctype html><link rel="stylesheet" href="style.css"><h1>Canvas</h1>`)
	write("demo/style.css", "h1 { color: red }")
	write("demo/.env", "secret")
	code, raw := post(t, app, "/api/session", map[string]string{"title": "Canvas fixture"})
	if code != 200 {
		t.Fatalf("session %d %s", code, raw)
	}
	var session struct{ Data struct{ ID string } }
	if err := json.Unmarshal(raw, &session); err != nil || session.Data.ID == "" {
		t.Fatalf("session %s / %v", raw, err)
	}
	path := "/api/session/" + session.Data.ID + "/canvas/"
	code, raw = post(t, app, path+"show", map[string]string{"path": "demo/index.html"})
	if code != 200 {
		t.Fatalf("show %d %s", code, raw)
	}
	var ref struct{ File, Frame string }
	if err := json.Unmarshal(raw, &ref); err != nil || ref.Frame == "" {
		t.Fatalf("show %s / %v", raw, err)
	}
	frame := func() (url, stamp string) {
		t.Helper()
		code, raw := post(t, app, path+"frame", ref)
		if code != 200 {
			t.Fatalf("frame %d %s", code, raw)
		}
		var out struct{ URL, Stamp string }
		if err := json.Unmarshal(raw, &out); err != nil || out.URL == "" || out.Stamp == "" {
			t.Fatalf("frame %s / %v", raw, err)
		}
		return out.URL, out.Stamp
	}
	url, stamp := frame()
	code, raw = get(t, app, url)
	if code != 200 || !strings.Contains(string(raw), "bridge.js") {
		t.Fatalf("page %d %s", code, raw)
	}
	family := strings.TrimSuffix(url, "index.html")
	code, raw = get(t, app, family+"style.css")
	if code != 200 || !strings.Contains(string(raw), "color: red") {
		t.Fatalf("stylesheet %d %s", code, raw)
	}
	for _, path := range []string{family + ".env", family + "missing", family + "%2e%2e/secret"} {
		if code, _ := get(t, app, path); code < 400 {
			t.Fatalf("unexpected status %d for %s", code, path)
		}
	}
	token := strings.Split(strings.Trim(family, "/"), "/")[3]
	code, raw = post(t, app, path+"frame", map[string]string{"file": ref.File, "frame": ref.Frame, "token": token})
	var renewed struct{ URL, Stamp string }
	if err := json.Unmarshal(raw, &renewed); err != nil || code != 200 || renewed.URL != url || renewed.Stamp != stamp {
		t.Fatalf("unchanged frame must renew its original resource URL: code=%d, same URL=%t, same stamp=%t, error=%v", code, renewed.URL == url, renewed.Stamp == stamp, err)
	}

	report := func(route string) int {
		code, _ := post(t, app, route+"report", map[string]any{"token": token, "stamp": stamp, "loaded": true, "title": "Browser"})
		return code
	}
	if code := report(path); code != 204 {
		t.Fatalf("report %d", code)
	}
	if code := report("/api/session/another/canvas/"); code != 403 {
		t.Fatalf("cross-session report %d", code)
	}
	inspect := func() string {
		t.Helper()
		args, _ := json.Marshal(map[string]string{"file": ref.File, "frame": ref.Frame})
		out, err := canvastool.InspectTool().Execute(context.Background(), string(args), &tooling.Env{CWD: dir, CanvasSession: session.Data.ID})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := inspect(); !strings.Contains(got, "Browser") {
		t.Fatalf("initial report: %s", got)
	} else {
		t.Logf("canvas_inspect read the current browser report: %s", got)
	}
	code, raw = post(t, app, path+"report", map[string]any{"token": token, "stamp": stamp, "loaded": true, "closed": true})
	if code != 204 {
		t.Fatalf("close %d %s", code, raw)
	}
	if got := inspect(); !strings.Contains(got, "No report") {
		t.Fatalf("closed frame diagnostics: %s", got)
	}
	if code, _ := get(t, app, url); code != 404 {
		t.Fatalf("closed resource %d", code)
	}
	if code := report(path); code != 404 {
		t.Fatalf("late report after close %d", code)
	}
	t.Log("closing the frame revoked its resource URL and canvas_inspect returned no report")
	url, stamp = frame()
	token = strings.Split(strings.Trim(url, "/"), "/")[3]
	if code := report(path); code != 204 {
		t.Fatalf("reopened report %d", code)
	}

	write("demo/style.css", "h1 { color: blue }")
	if got := inspect(); !strings.Contains(got, "No report") {
		t.Fatalf("stale diagnostics: %s", got)
	} else {
		t.Logf("canvas_inspect after resource change: %s", got)
	}
	if code := report(path); code != 409 {
		t.Fatalf("stale report %d", code)
	}
	if _, current := frame(); current == stamp {
		t.Fatal("stamp did not change")
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox allow-scripts") {
		t.Fatalf("missing sandbox: %v", rec.Header())
	}
	closeStale := map[string]any{"token": token, "stamp": stamp, "loaded": true, "closed": true}
	if code, raw := post(t, app, "/api/session/another/canvas/report", closeStale); code != 403 {
		t.Fatalf("cross-session stale close: %d %s", code, raw)
	}
	if code, _ := get(t, app, url); code != 200 {
		t.Fatalf("lease should remain open after unauthorized close: %d", code)
	}
	if code, raw := post(t, app, path+"report", closeStale); code != 204 {
		t.Fatalf("owner close after resource change: %d %s", code, raw)
	}
	if code, _ := get(t, app, url); code != 404 {
		t.Fatalf("resource after stale close: %d", code)
	}
	if got := inspect(); got != "No report from an open canvas frame." {
		t.Fatalf("diagnostics after stale close: %s", got)
	}
	t.Log("resource changed before close: another session denied (403), owner revoked old lease (204), old URL 404, canvas_inspect no report")
}
