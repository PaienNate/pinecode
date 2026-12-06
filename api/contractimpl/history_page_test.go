package contractimpl_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"auth/service/session"
)

func TestToolHistoryAcrossPagesAndGet(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	status, body := post(t, app, "/api/session", map[string]any{"location": map[string]string{"directory": dir}})
	var s struct{ Data struct{ ID string } }
	if err := json.Unmarshal(body, &s); err != nil || status != 200 || s.Data.ID == "" {
		t.Fatalf("create: %s", body)
	}
	if err := session.Append(db, s.Data.ID, session.Entry{ID: "msg_user", Type: "message", Data: map[string]any{"role": "user", "content": "hi"}}, session.Entry{ID: "msg_tool", Type: "message", Data: json.RawMessage(`{"role":"assistant","content":[{"type":"toolCall","id":"c","name":"test"}]}`)}, session.Entry{Type: "message", Data: json.RawMessage(`{"role":"toolResult","toolCallId":"c","content":[{"type":"text","text":"settled result"}]}`)}); err != nil {
		t.Fatal(err)
	}
	base := "/api/session/" + s.Data.ID + "/message"
	status, body = get(t, app, base+"?order=desc&limit=1")
	var page struct {
		Cursor struct{ Next string }
		Data   []struct{ ID string }
	}
	if err := json.Unmarshal(body, &page); err != nil || status != 200 || len(page.Data) != 1 || page.Data[0].ID != "msg_tool" || page.Cursor.Next == "" || !strings.Contains(string(body), "settled result") {
		t.Fatalf("first page: %s", body)
	}
	status, body = get(t, app, base+"?cursor="+url.QueryEscape(page.Cursor.Next))
	if status != 200 || !strings.Contains(string(body), "msg_user") || strings.Contains(string(body), "msg_tool") {
		t.Fatalf("older page: %s", body)
	}
	status, body = get(t, app, base+"/msg_tool")
	if status != 200 || !strings.Contains(string(body), "settled result") {
		t.Fatalf("single: %s", body)
	}
}
