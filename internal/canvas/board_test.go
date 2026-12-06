package canvas

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCanvasShow(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "demo"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo/index.html"), []byte("<!doctype html><h1>demo</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "existing.canvas"), []byte(`{"custom":42,"nodes":[{"id":"text","type":"text","x":0,"y":0,"width":200,"height":100,"text":"hello","other":true}],"edges":[{"id":"edge","fromNode":"text","toNode":"text"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	req := ShowRequest{Path: "demo/index.html", File: "existing.canvas"}
	first, err := Show(dir, req)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := Show(dir, req)
	if err != nil || repeat != first {
		t.Fatalf("repeat = %+v / %v", repeat, err)
	}
	req.Device = "phone"
	second, err := Show(dir, req)
	if err != nil || second.Frame == first.Frame {
		t.Fatalf("phone = %+v / %v", second, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "existing.canvas"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Custom int
		Nodes  []map[string]any
		Edges  []map[string]any
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Custom != 42 || len(doc.Nodes) != 3 || doc.Nodes[0]["other"] != true || len(doc.Edges) != 1 || doc.Nodes[2]["width"] != float64(390) {
		t.Fatalf("changed document: %s", data)
	}
	frame, err := Lookup(dir, first.File, first.Frame)
	if err != nil || frame.Page != "demo/index.html" || frame.Root != "demo" {
		t.Fatalf("lookup: %+v / %v", frame, err)
	}
	for _, invalid := range []ShowRequest{{Path: "../else.html"}, {Path: "demo/index.html", File: "../else.canvas"}, {Path: "demo/index.html", Root: "."}} {
		if _, err := Show(dir, invalid); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "index.html"), []byte("no"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	if _, err := Show(dir, ShowRequest{Path: "outside/index.html"}); err == nil {
		t.Fatal("accepted outside page")
	}
}
