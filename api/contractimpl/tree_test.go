package contractimpl

import (
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/service/session"
)

func TestBranchHistoryExcludesSiblingAndItsFold(t *testing.T) {
	db := newCompactionDB(t)
	const id = "ses_test"
	appendMessage(t, db, "msg_a", piagent.UserMessage{Content: piagent.UserText("shared")})
	appendMessage(t, db, "msg_c", piagent.UserMessage{Content: piagent.UserText("private C")})
	appendFold(t, db, "cmp_c", "summary C", "cmp_c")
	if err := session.Append(db, id, session.Entry{ID: "msg_d", ParentID: "msg_a", Type: "message", Data: map[string]string{"role": "user", "content": "private D"}}); err != nil {
		t.Fatal(err)
	}
	rows, err := session.ListEntries(db, id, "asc", 0)
	if err != nil || len(rows) != 2 || rows[0].ID != "msg_a" || rows[1].ID != "msg_d" {
		t.Fatalf("visible entries = %d, err %v", len(rows), err)
	}
	items, fold, err := replayItems(db, id)
	if err != nil || fold.Summary != "" || len(items) != 2 || items[1].EntryID != "msg_d" {
		t.Fatalf("replay=%+v summary=%q err=%v", items, fold.Summary, err)
	}
}
