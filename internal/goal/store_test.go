package goal

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"

	"auth/model"
	"auth/service/session"
)

func TestGoalStore(t *testing.T) {
	db, err := gorm.Open(gormlite.Open(filepath.Join(t.TempDir(), "goal.db")))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err = db.AutoMigrate(&model.SessionModel{}, &model.SessionEntryModel{}); err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&model.SessionModel{ID: "s"}).Error; err != nil {
		t.Fatal(err)
	}
	s := Store{Boot: "first", MaxRounds: 8}
	g, err := s.Apply(db, "s", Command{Action: "set", Objective: "ship", TokenBudget: 500}, "")
	if err != nil || g.Status != "active" {
		t.Fatalf("set: %+v %v", g, err)
	}
	old := *g
	if _, err = s.Apply(db, "s", Command{Action: "set", Objective: "lost"}, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("unguarded replacement: %v", err)
	}
	rows := make([]session.Entry, 230)
	for i := range rows {
		rows[i] = session.Entry{Type: "idle"}
	}
	if err = session.Append(db, "s", rows...); err != nil {
		t.Fatal(err)
	}
	s.Boot = "second"
	p, err := s.Apply(db, "s", Command{Action: "status"}, "")
	if err != nil || p.Status != "paused" || p.ID != old.ID {
		t.Fatalf("restart: %+v %v", p, err)
	}
	if err = s.Save(db, "s", &old, &old); !errors.Is(err, ErrConflict) {
		t.Fatal("stale write:", err)
	}
	g, err = s.Apply(db, "s", Command{Action: "resume"}, "")
	if err != nil || g.Boot != "second" || g.TokenBudget != 500 {
		t.Fatalf("resume: %+v %v", g, err)
	}
	next := *g
	next.Rounds++
	if err = s.Save(db, "s", g, &next); err != nil {
		t.Fatal(err)
	}
	g, err = Latest(db, "s")
	if err != nil || g.Rounds != 1 {
		t.Fatalf("event: %+v %v", g, err)
	}
	if _, err = s.Apply(db, "s", Command{Action: "clear"}, ""); err != nil {
		t.Fatal(err)
	}
	g, err = Latest(db, "s")
	if err != nil || g != nil {
		t.Fatalf("clear: %+v %v", g, err)
	}
}
