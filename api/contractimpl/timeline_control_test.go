package contractimpl

import (
	"context"
	"strings"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"
)

func TestCommittedEventNamesActualBoundary(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.SessionInboxModel{}); err != nil {
		t.Fatal(err)
	}
	d := Deps{DB: db}
	for i, id := range []string{"msg_z", "msg_m", "msg_a"} {
		if err := session.Append(db, "ses_test", session.Entry{Type: "message", ID: id, Created: int64(i + 1), Data: map[string]string{"role": "user", "content": id}}); err != nil {
			t.Fatal(err)
		}
		if err := inboxAdmit(db, "ses_test", id, "user", "queue", int64(i+1), map[string]any{"text": id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.sessionRevertStage(context.Background(), &contract.SessionRevertStageRequest{SessionID: "ses_test", Body: contract.SessionRevertStageRequestBody{MessageID: "msg_m"}}); err != nil {
		t.Fatal(err)
	}
	events, stop := contract.SubscribeEvents()
	defer stop()
	if _, err := d.sessionRevertCommit(&contract.SessionRevertCommitRequest{SessionID: "ses_test"}); err != nil {
		t.Fatal(err)
	}
	var to any
	for len(events) > 0 {
		e := <-events
		if e["type"] == "session.revert.committed" {
			to = e["data"].(map[string]any)["to"]
		}
	}
	if to != "msg_m" {
		t.Errorf("boundary=%v", to)
	}
	pending, err := inboxPending(db, "ses_test")
	if err != nil || len(pending) != 1 || pending[0].ID != "msg_z" {
		t.Errorf("pending=%v err=%v", pending, err)
	}
	rows, err := session.ListEntries(db, "ses_test", "asc", 0)
	if err != nil || len(rows) != 1 || rows[0].ID != "msg_z" {
		t.Errorf("rows=%v err=%v", rows, err)
	}
}

func TestCompactionPublishesAndProjectsSameResult(t *testing.T) {
	db := newCompactionDB(t)
	appendMessage(t, db, "msg_long", piagent.UserMessage{Content: piagent.UserText(strings.Repeat("old question ", 500))})
	events, stop := contract.SubscribeEvents()
	defer stop()
	result, err := runCompaction(context.Background(), db, "ses_test", &fakeSummarizer{summary: "summary"}, compactionSettings{force: true, model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []any
	for len(events) > 0 {
		e := <-events
		kinds = append(kinds, e["type"])
		if e["type"] == "session.compaction.started" && e["data"].(map[string]any)["inputID"] != result.EntryID {
			t.Error("wrong live id")
		}
	}
	if len(kinds) < 2 || kinds[0] != "session.compaction.started" || kinds[len(kinds)-1] != "session.compaction.ended" {
		t.Errorf("events=%v", kinds)
	}
	rows, err := session.ListEntries(db, "ses_test", "asc", 0)
	if err != nil {
		t.Fatal(err)
	}
	msgs := projectEntries(rows)
	m := msgs[len(msgs)-1].Value.(map[string]any)
	if m["status"] != "completed" || m["summary"] != "summary" || m["id"] != result.EntryID {
		t.Errorf("projected=%v", m)
	}
}
