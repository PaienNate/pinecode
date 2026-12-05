package contractimpl_test

import (
	"strings"
	"testing"
)

func TestPromptSettingsRoundTrip(t *testing.T) {
	app, _ := newApp(t)
	path := "/api/config/prompts"
	status, body := get(t, app, path)
	if status != 200 || !strings.Contains(string(body), "PineCode") {
		t.Fatalf("list: %d %.200s", status, body)
	}
	set := func(text string) int {
		status, _ := post(t, app, path+"/agent", map[string]any{"source": text})
		return status
	}
	if s := set("先核对工作目录 {{.CWD}}。"); s != 200 {
		t.Fatalf("save: %d", s)
	}
	if s := set("{{.NotSupported}}"); s < 400 {
		t.Fatalf("invalid accepted: %d", s)
	}
	_, body = get(t, app, path)
	if !strings.Contains(string(body), "先核对工作目录") {
		t.Fatal("last valid setting lost")
	}
	status, _ = post(t, app, path+"/agent", map[string]any{"reset": true})
	if status != 200 {
		t.Fatal(status)
	}
	_, body = get(t, app, path)
	if strings.Contains(string(body), "先核对工作目录") {
		t.Fatal("override not reset")
	}
}
