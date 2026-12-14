package model

import (
	"fmt"
	"path/filepath"
	"testing"

	"auth/utils"
)

// TestSQLiteTuningIsApplied pins the performance settings: a future change that
// drops a pragma or collapses the read pool back into the writer should fail
// here rather than only showing up as slow queries in production.
func TestSQLiteTuningIsApplied(t *testing.T) {
	dir := t.TempDir()
	cfg := &utils.AppConfig{
		DSN:         filepath.Join(dir, "tuning.db"),
		DBLogLevel:  1, // silent
		AutoMigrate: true,
	}
	if err := DBInit(cfg); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	defer DBClose()

	cases := []struct{ pragma, want string }{
		{"journal_mode", "wal"},   // readers never block the writer
		{"busy_timeout", "15000"}, // wait for a lock instead of failing
		{"synchronous", "1"},      // NORMAL
		{"cache_size", "-4096"},   // 4 MiB page cache per connection
		{"temp_store", "0"},       // DEFAULT/FILE to avoid bloating WASM linear memory
		{"journal_size_limit", "67108864"},
	}
	for _, tc := range cases {
		var got any
		if err := GetDB().Raw("PRAGMA " + tc.pragma).Row().Scan(&got); err != nil {
			t.Fatalf("read pragma %s: %v", tc.pragma, err)
		}
		if value := fmt.Sprint(got); value != tc.want {
			t.Errorf("pragma %s = %q, want %q", tc.pragma, value, tc.want)
		}
	}

	if GetReadDB() == GetDB() {
		t.Fatal("read handle is the write handle; the pools must be separate")
	}

	writePool, err := GetDB().DB()
	if err != nil {
		t.Fatalf("write pool: %v", err)
	}
	if got := writePool.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("write pool max open = %d, want 1 (SQLite has a single writer)", got)
	}

	readPool, err := GetReadDB().DB()
	if err != nil {
		t.Fatalf("read pool: %v", err)
	}
	if got := readPool.Stats().MaxOpenConnections; got < 2 {
		t.Errorf("read pool max open = %d, want at least 2", got)
	}
}

// TestSQLiteReadsSeeWrites covers the split-handle hazard: both pools open the
// same file, so a row written through the write handle must be visible on the
// read handle immediately when WAL is on.
func TestSQLiteReadsSeeWrites(t *testing.T) {
	dir := t.TempDir()
	cfg := &utils.AppConfig{
		DSN:         filepath.Join(dir, "visible.db"),
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := DBInit(cfg); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	defer DBClose()

	row := ProjectModel{ID: "test", Worktree: dir, Sandboxes: "[]"}
	if err := GetDB().Create(&row).Error; err != nil {
		t.Fatalf("write: %v", err)
	}

	var read ProjectModel
	if err := GetReadDB().Where("id = ?", "test").First(&read).Error; err != nil {
		t.Fatalf("read back through the read handle: %v", err)
	}
	if read.Worktree != dir {
		t.Errorf("worktree = %q, want %q", read.Worktree, dir)
	}
}
