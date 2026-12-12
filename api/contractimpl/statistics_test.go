package contractimpl

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/llm/statistics"
	"auth/model"
)

func TestStatisticsPageSettingsAndClear(t *testing.T) {
	db, err := gorm.Open(gormlite.Open(filepath.Join(t.TempDir(), "stats.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.ProjectModel{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := db.Create(&model.ProjectModel{
		ID:       "proj_hash_123",
		Name:     "",
		Worktree: "/home/pinenut/GolandProjects/pinecode",
	}).Error; err != nil {
		t.Fatalf("create project: %v", err)
	}

	store := statistics.New(t.TempDir())
	now := time.Now().UTC().Truncate(time.Second)
	inTok := statistics.Int(100_000)
	outTok := statistics.Int(20_000)
	cachedTok := statistics.Int(50_000)
	active := statistics.Int(4_500)
	if err := store.Append(statistics.Event{
		ID:       "turn-1",
		Session:  "ses_1",
		Project:  "proj_hash_123",
		Source:   "workbench",
		Provider: "geminiacp",
		Model:    "gemini-4-neon",
		Kind:     "turn",
		At:       now,
		ActiveMS: active,
		Requests: 1,
	}); err != nil {
		t.Fatalf("append turn: %v", err)
	}
	if err := store.Append(statistics.Event{
		ID:       "turn-1:call:1",
		Session:  "ses_1",
		Project:  "proj_hash_123",
		Source:   "workbench",
		Provider: "geminiacp",
		Model:    "gemini-4-neon",
		Kind:     "call",
		At:       now,
		Input:    inTok,
		Output:   outTok,
		Cached:   cachedTok,
	}); err != nil {
		t.Fatalf("append call: %v", err)
	}

	d := Deps{DB: db, Statistics: store}

	// 1. Update custom price & timezone via settings endpoint.
	enabled := true
	tz := "Asia/Shanghai"
	cachedRate := 0.5
	setReq := &contract.StatisticsSettingsUpdateRequest{}
	setReq.Body.Enabled = &enabled
	setReq.Body.Timezone = &tz
	setReq.Body.Prices = map[string]statistics.Price{
		"gemini-4-neon": {Input: 2.0, Output: 10.0, Cached: &cachedRate},
	}
	setResAny, err := d.statisticsSettingsUpdate(setReq)
	if err != nil {
		t.Fatalf("statisticsSettingsUpdate: %v", err)
	}
	setRes := setResAny.(*contract.StatisticsSettingsResponse).Body
	if setRes.Disabled || setRes.Timezone != "Asia/Shanghai" || setRes.Prices["gemini-4-neon"].Input != 2.0 {
		t.Fatalf("unexpected settings: %+v", setRes)
	}

	// 2. Query full page and verify project name resolution + per-day costUsd.
	pageAny, err := d.statisticsPage(&contract.StatisticsReportRequest{Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatalf("statisticsPage: %v", err)
	}
	page := pageAny.(*contract.StatisticsPageResponse).Body
	if page.ProjectNames["proj_hash_123"] != "pinecode" {
		t.Fatalf("expected project name pinecode, got %+v", page.ProjectNames)
	}
	if len(page.Report.Days) != 1 || page.Report.Days[0].CostUSD == nil || *page.Report.Days[0].CostUSD <= 0 {
		t.Fatalf("expected per-day costUsd > 0, got %+v", page.Report.Days)
	}
	if page.Report.Totals.Requests != 1 || page.Report.Totals.Calls != 1 {
		t.Fatalf("unexpected totals: %+v", page.Report.Totals)
	}

	// 3. Clear all statistics.
	if _, err := d.statisticsClear(&contract.StatisticsClearRequest{Keep: "none"}); err != nil {
		t.Fatalf("statisticsClear: %v", err)
	}
	afterAny, err := d.statisticsPage(&contract.StatisticsReportRequest{Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatalf("statisticsPage after clear: %v", err)
	}
	after := afterAny.(*contract.StatisticsPageResponse).Body
	if after.Report.Totals.Requests != 0 || len(after.Report.Days) != 0 {
		t.Fatalf("expected empty report after clear, got %+v", after.Report)
	}
}
