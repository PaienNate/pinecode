package sysmon

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMonitorSnapshotAndRingBuffer(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "auth.db")
	logDir := filepath.Join(tmp, "logs")
	if err := os.WriteFile(dbPath, make([]byte, 1024), 0o600); err != nil {
		t.Fatalf("write db: %v", err)
	}
	if err := os.WriteFile(dbPath+"-wal", make([]byte, 512), 0o600); err != nil {
		t.Fatalf("write wal: %v", err)
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "app.log"), make([]byte, 2048), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	m := New(Config{
		StartedAt:       time.Now().Add(-5 * time.Second),
		DataDir:         tmp,
		DBPath:          dbPath,
		LogDir:          logDir,
		HistoryCapacity: 3,
		TickInterval:    50 * time.Millisecond,
	})

	snap := m.Snapshot()
	if snap.Process.PID <= 0 {
		t.Fatalf("expected positive PID, got %d", snap.Process.PID)
	}
	if snap.Process.Goroutines <= 0 {
		t.Fatalf("expected positive goroutines, got %d", snap.Process.Goroutines)
	}
	if snap.Host.CPUThreads <= 0 {
		t.Fatalf("expected positive CPUThreads, got %d", snap.Host.CPUThreads)
	}
	if snap.Storage.DBBytes != 1536 {
		t.Fatalf("DBBytes = %d, want 1536", snap.Storage.DBBytes)
	}
	if snap.Storage.LogBytes != 2048 {
		t.Fatalf("LogBytes = %d, want 2048", snap.Storage.LogBytes)
	}
	if len(snap.History) != 1 {
		t.Fatalf("initial history len = %d, want 1", len(snap.History))
	}

	// Verify ring buffer wraps cleanly at capacity 3.
	m.mu.Lock()
	for i := range 5 {
		m.pushSampleLocked(Sample{Timestamp: int64(100 + i), Goroutines: i + 1})
	}
	hist := m.copyHistoryLocked()
	m.mu.Unlock()

	if len(hist) != 3 {
		t.Fatalf("ring len = %d, want 3", len(hist))
	}
	if hist[0].Timestamp != 102 || hist[1].Timestamp != 103 || hist[2].Timestamp != 104 {
		t.Fatalf("unexpected ring order: %+v", hist)
	}
}

func TestMonitorTriggerGC(t *testing.T) {
	t.Parallel()

	m := New(Config{DataDir: t.TempDir(), HistoryCapacity: 4})
	res := m.TriggerGC()
	if res.DurationMS < 0 {
		t.Fatalf("negative GC duration: %v", res.DurationMS)
	}
}
