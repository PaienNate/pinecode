package contractimpl_test

import (
	"strings"
	"testing"

	"auth/model"
	"auth/service/session"
)

func TestTreeNavigationAndRetiredFork(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	if err := db.AutoMigrate(&model.SessionInboxModel{}); err != nil {
		t.Fatal(err)
	}
	s, err := session.Create(db, session.CreateInput{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/session/" + s.ID
	for _, pair := range [][2]string{{"msg_a", ""}, {"msg_c", ""}, {"msg_d", "msg_a"}} {
		if err := session.Append(db, s.ID, session.Entry{ID: pair[0], ParentID: pair[1], Type: "message", Data: map[string]string{"role": "user", "content": pair[0]}}); err != nil {
			t.Fatal(err)
		}
	}
	code, body := get(t, app, base+"/tree")
	if code != 200 || !strings.Contains(string(body), `"leafID":"msg_d"`) || !strings.Contains(string(body), "msg_c") {
		t.Fatalf("tree %d %s", code, body)
	}
	nav := func(target, expected string) int {
		c, _ := post(t, app, base+"/tree", map[string]string{"entryID": target, "expectedLeaf": expected})
		return c
	}
	if c := nav("msg_c", "msg_d"); c != 204 {
		t.Fatalf("navigate %d", c)
	}
	if c := nav("msg_a", "msg_d"); c != 409 {
		t.Fatalf("stale %d", c)
	}
	if c := nav("unknown", "msg_c"); c != 404 {
		t.Fatalf("unknown %d", c)
	}
	code, body = get(t, app, base+"/message")
	if code != 200 || !strings.Contains(string(body), "msg_c") || strings.Contains(string(body), "msg_d") {
		t.Fatalf("messages %s", body)
	}
	if code, body := post(t, app, base+"/revert/stage", map[string]string{"messageID": "msg_c"}); code != 200 {
		t.Fatalf("stage %d %s", code, body)
	}
	if code, body := post(t, app, base+"/revert/commit", nil); code != 204 {
		t.Fatalf("commit %d %s", code, body)
	}
	if c := nav("msg_d", "msg_a"); c != 204 {
		t.Fatalf("sibling lost after revert: %d", c)
	}
	if code, _ := post(t, app, base+"/fork", map[string]string{}); code != 404 {
		t.Fatalf("obsolete fork route: %d", code)
	}
}
