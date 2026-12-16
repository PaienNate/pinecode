package model

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"

	"auth/internal/core/memory"
)

func TestMemoryStorePreservesMillisTimestampsAcrossUpsertsAndDream(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "memory.db")
	db, err := gorm.Open(gormlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&MemoryItemModel{}, &MemoryProposalModel{}, &MemoryRunModel{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	store := NewMemoryStoreWithDB(db)
	mgr := memory.NewManager(store, memory.DefaultConfig)
	ctx := context.Background()

	created, err := mgr.Create(ctx, memory.CreateInput{
		Scope:      memory.ScopeGlobal,
		Tier:       memory.TierWorking,
		Kind:       memory.KindFact,
		Title:      "毫秒时间戳回归测试",
		Content:    "多次保存和 Dream 整理后不应因为 GORM autoUpdateTime 覆盖为秒而被误判衰减进入阴影。",
		Importance: 0.8,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Simulate an update / embedding rebuild upsert.
	if err := store.UpsertItem(ctx, *created); err != nil {
		t.Fatalf("second upsert: %v", err)
	}

	got, err := store.GetItem(ctx, created.ID)
	if err != nil || got == nil {
		t.Fatalf("get item: err=%v got=%v", err, got)
	}
	if got.CreatedAt < 1e12 || got.UpdatedAt < 1e12 {
		t.Fatalf("expected Unix millisecond timestamps (>=1e12), got createdAt=%d updatedAt=%d", got.CreatedAt, got.UpdatedAt)
	}

	// Running Dream immediately must NOT shadow a freshly created memory!
	run, err := mgr.RunDream(ctx, "manual", true)
	if err != nil {
		t.Fatalf("run dream: %v", err)
	}
	if run.ShadowedCount != 0 {
		t.Fatalf("fresh memory must not be shadowed by dream, got shadowed=%d", run.ShadowedCount)
	}
	after, err := mgr.Get(ctx, created.ID, false)
	if err != nil || after == nil {
		t.Fatalf("get after dream: err=%v after=%v", err, after)
	}
	if after.Tier == memory.TierShadow {
		t.Fatalf("expected item to stay active, got shadow (%s)", after.ArchiveReason)
	}
	if after.Strength < 0.99 || time.UnixMilli(after.UpdatedAt).Year() < 2025 {
		t.Fatalf("unexpected strength/timestamp after dream: strength=%.3f updatedAt=%d", after.Strength, after.UpdatedAt)
	}
}

func TestMemoryStoreCursorAndRecoverInterruptedRuns(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "memory_runs.db")
	db, err := gorm.Open(gormlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&MemoryItemModel{}, &MemoryProposalModel{}, &MemoryRunModel{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	store := NewMemoryStoreWithDB(db)
	ctx := context.Background()

	t0 := time.Date(2026, 12, 14, 21, 23, 0, 0, time.UTC).UnixMilli()
	t1 := t0 + 60_000
	t2 := t0 + 120_000

	if err := store.UpsertRun(ctx, memory.Run{
		ID:        "drm_zombie",
		Trigger:   "manual",
		Status:    "running",
		Phase:     "extract",
		StartedAt: t0,
	}); err != nil {
		t.Fatalf("seed zombie run: %v", err)
	}
	if err := store.UpsertRun(ctx, memory.Run{
		ID:         "drm_partial",
		Trigger:    "auto",
		Status:     "failed",
		Phase:      "extract",
		StartedAt:  t1,
		FinishedAt: t1 + 5000,
		CursorAt:   t1 - 10_000,
	}); err != nil {
		t.Fatalf("seed partial run: %v", err)
	}

	recovered, err := store.RecoverInterruptedRuns(ctx, "服务重启回收", t2)
	if err != nil {
		t.Fatalf("recover interrupted runs: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("expected 1 recovered running row, got %d", recovered)
	}

	cursor, err := store.LastCursorAt(ctx)
	if err != nil {
		t.Fatalf("last cursor: %v", err)
	}
	if cursor != t1-10_000 {
		t.Fatalf("expected cursor %d, got %d", t1-10_000, cursor)
	}

	runs, err := store.ListRuns(ctx, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	var foundZombie bool
	for _, r := range runs {
		if r.ID == "drm_zombie" {
			foundZombie = true
			if r.Status != "failed" || r.Phase != "interrupted" || r.DurationMs != t2-t0 || r.Error != "服务重启回收" {
				t.Fatalf("unexpected recovered zombie row: %+v", r)
			}
		}
	}
	if !foundZombie {
		t.Fatalf("zombie run missing from list: %+v", runs)
	}
}
