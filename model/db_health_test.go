package model

import (
	"context"
	"path/filepath"
	"testing"

	"auth/utils"
)

func TestProbeDBHealth(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "health.db")
	cfg := &utils.AppConfig{
		DSN:         dbPath,
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := DBInit(cfg); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	defer DBClose()

	rep := ProbeDBHealth(context.Background(), GetDB(), dbPath)
	if !rep.OK {
		t.Fatalf("expected healthy probe, got %+v", rep)
	}
	if rep.DBBytes <= 0 || rep.PageSize <= 0 {
		t.Fatalf("expected non-zero DBBytes/PageSize, got %+v", rep)
	}
}
