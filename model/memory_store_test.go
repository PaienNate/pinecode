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
