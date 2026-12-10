package search

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/ncruces/go-sqlite3/embed"
	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := gorm.Open(gormlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddl := []string{
		`CREATE TABLE project (id TEXT PRIMARY KEY, worktree TEXT NOT NULL, name TEXT, time_created INTEGER, time_updated INTEGER)`,
		`CREATE TABLE session (id TEXT PRIMARY KEY, project_id TEXT NOT NULL, directory TEXT NOT NULL, title TEXT, slug TEXT NOT NULL, version TEXT NOT NULL, time_created INTEGER, time_updated INTEGER)`,
		`CREATE TABLE session_entry (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, parent_id TEXT, seq INTEGER NOT NULL, type TEXT NOT NULL, created INTEGER NOT NULL, data TEXT)`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

func seedTestData(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now().UnixMilli()
	if err := db.Exec(`INSERT INTO project (id, worktree, name, time_created, time_updated) VALUES (?, ?, ?, ?, ?), (?, ?, ?, ?, ?)`,
		"proj_alpha", "/work/pinecode", "PineCode", now, now,
		"proj_beta", "/work/docs", "DocsSite", now, now,
	).Error; err != nil {
		t.Fatalf("insert projects: %v", err)
	}
	if err := db.Exec(`INSERT INTO session (id, project_id, directory, title, slug, version, time_created, time_updated) VALUES (?, ?, ?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?, ?, ?)`,
		"ses_1", "proj_alpha", "/work/pinecode", "部署回滚排查记录", "s1", "1", now-3600_000, now-1000,
		"ses_2", "proj_beta", "/work/docs", "前端路由重构讨论", "s2", "1", now-7200_000, now-5000,
	).Error; err != nil {
		t.Fatalf("insert sessions: %v", err)
	}

	entries := []struct {
		id, sid string
		seq     int64
		created int64
		data    string
	}{
		{"msg_u1", "ses_1", 1, now - 3000, `{"role":"user","promptPayload":{"text":"昨天线上部署超时了，怎么安全回滚？"}}`},
		{"msg_a1", "ses_1", 2, now - 2500, `{"role":"assistant","content":[{"type":"thinking","thinking":"SECRET_THINKING_ONLY_TOKEN"},{"type":"toolCall","id":"tc1","name":"bash","arguments":"SECRET_TOOL_CALL_TOKEN"},{"type":"text","text":"建议先冻结流量，然后执行版本回滚脚本并核对数据库迁移水位。"}]}`},
		{"msg_tr1", "ses_1", 3, now - 2400, `{"role":"toolResult","toolCallId":"tc1","content":"SECRET_TOOL_RESULT_TOKEN"}`},
		{"msg_goal", "ses_1", 4, now - 2300, `{"role":"user","goal_turn":{"kind":"continue"},"content":"SECRET_GOAL_TURN_TOKEN"}`},
		{"msg_u2", "ses_2", 1, now - 6000, `{"role":"user","content":"讨论一下 SolidJS 路由懒加载和回滚兼容方案"}`},
		{"msg_a2", "ses_2", 2, now - 5500, `{"role":"assistant","content":[{"type":"text","text":"可以把 search 页面做成独立 lazy route，不增加首屏体积。"}]}`},
	}
	for _, e := range entries {
		if err := db.Exec(`INSERT INTO session_entry (id, session_id, seq, type, created, data) VALUES (?, ?, ?, 'message', ?, ?)`,
			e.id, e.sid, e.seq, e.created, e.data,
		).Error; err != nil {
			t.Fatalf("insert entry: %v", err)
		}
	}
}

func waitReady(t *testing.T, m *Manager) Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := m.Status()
		if st.State == StateReady && st.Index.LastIndexedRowID >= st.Index.MaxDBRowID {
			return st
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for search ready, last status=%+v", m.Status())
	return Status{}
}

func TestExtractMessageTextFiltersToolsAndThinking(t *testing.T) {
	role, text, ok := ExtractMessageText(`{"role":"assistant","content":[{"type":"thinking","thinking":"secret"},{"type":"toolCall","name":"bash"},{"type":"text","text":"Hello world"}]}`)
	if !ok || role != "assistant" || text != "Hello world" {
		t.Fatalf("unexpected extract result: ok=%v role=%q text=%q", ok, role, text)
	}
	if _, _, ok := ExtractMessageText(`{"role":"toolResult","content":"ignored"}`); ok {
		t.Fatal("toolResult should be skipped")
	}
	if _, _, ok := ExtractMessageText(`{"role":"user","goal_turn":{"kind":"continue"},"content":"auto"}`); ok {
		t.Fatal("goal_turn should be skipped")
	}
}

func TestBuildSnippetHighlightsMatches(t *testing.T) {
	segs := BuildSnippet("前面是一段很长的铺垫文本，用来测试全局搜索高亮窗口是否能够准确切到关键词附近并高亮显示。", "全局搜索", 40)
	var full strings.Builder
	matchedAny := false
	for _, s := range segs {
		full.WriteString(s.Text)
		if s.Match && s.Text == "全局搜索" {
			matchedAny = true
		}
	}
	if !matchedAny {
		t.Fatalf("expected '全局搜索' to be highlighted, got %+v", segs)
	}
}

func TestManagerLifecycleBackfillSearchAndClear(t *testing.T) {
	db := openTestDB(t)
	seedTestData(t, db)
	dataDir := t.TempDir()

	mgr := NewManager(dataDir, func() (*gorm.DB, error) { return db, nil })
	mgr.Start(context.Background())
	defer func() { _ = mgr.Close() }()

	// 1. Default disabled: zero index files, DB overview still reported.
	st := mgr.Status()
	if st.Enabled || st.State != StateDisabled {
		t.Fatalf("expected disabled by default, got %+v", st)
	}
	if st.Index.IndexExists || st.Index.DiskBytes != 0 {
		t.Fatalf("expected no index on disk when disabled, got %+v", st.Index)
	}
	if st.Index.TotalDBMessages != 6 || st.Index.TotalDBSessions != 2 {
		t.Fatalf("expected DB overview counts (6 msgs, 2 sessions), got %+v", st.Index)
	}

	// 2. Enable triggers historical backfill.
	if _, err := mgr.SetEnabled(true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	st = waitReady(t, mgr)
	if st.Index.IndexedDocs != 4 || st.Index.UserDocs != 2 || st.Index.AssistantDocs != 2 || st.Index.SkippedDocs != 2 {
		t.Fatalf("unexpected doc counts after backfill: %+v", st.Index)
	}
	if !st.Index.IndexExists || st.Index.DiskBytes == 0 {
		t.Fatalf("expected non-zero disk usage after backfill: %+v", st.Index)
	}

	// 3. Thinking / toolCall / toolResult / goal_turn must NOT be searchable.
	for _, forbidden := range []string{"SECRET_THINKING_ONLY_TOKEN", "SECRET_TOOL_CALL_TOKEN", "SECRET_TOOL_RESULT_TOKEN", "SECRET_GOAL_TURN_TOKEN"} {
		res, err := mgr.Search(context.Background(), QueryRequest{Query: forbidden})
		if err != nil {
			t.Fatalf("search forbidden %s: %v", forbidden, err)
		}
		if res.TotalHits != 0 {
			t.Fatalf("expected 0 hits for %s, got %d", forbidden, res.TotalHits)
		}
	}

	// 4. Chinese 2-char search "回滚": ses_1 matches BOTH title and 2 messages, so ses_1 ranks #1 ahead of ses_2.
	res, err := mgr.Search(context.Background(), QueryRequest{Query: "回滚", GroupBy: "session"})
	if err != nil {
		t.Fatalf("search 回滚: %v", err)
	}
	if res.TotalSessions != 2 || len(res.Sessions) != 2 {
		t.Fatalf("expected 2 sessions for 回滚, got %+v", res)
	}
	if res.Sessions[0].SessionID != "ses_1" || !res.Sessions[0].TitleMatched {
		t.Fatalf("expected ses_1 ranked first with TitleMatched=true, got %+v", res.Sessions[0])
	}
	// Verify assistant match resolves turnMessageID to msg_u1.
	foundAssistant := false
	for _, m := range res.Sessions[0].Matches {
		if m.MessageID == "msg_a1" {
			foundAssistant = true
			if m.TurnMessageID != "msg_u1" {
				t.Fatalf("expected assistant msg_a1 turnMessageID=msg_u1, got %q", m.TurnMessageID)
			}
		}
	}
	if !foundAssistant {
		t.Fatalf("expected msg_a1 in ses_1 matches: %+v", res.Sessions[0].Matches)
	}

	// 5. Role filter ("assistant" only).
	aRes, err := mgr.Search(context.Background(), QueryRequest{Query: "回滚", Role: "assistant", GroupBy: "message"})
	if err != nil {
		t.Fatalf("search assistant: %v", err)
	}
	if len(aRes.Messages) != 1 || aRes.Messages[0].MessageID != "msg_a1" {
		t.Fatalf("expected only msg_a1 for assistant filter, got %+v", aRes.Messages)
	}

	// 6. Project filter.
	pRes, err := mgr.Search(context.Background(), QueryRequest{Query: "回滚", ProjectID: "proj_beta"})
	if err != nil {
		t.Fatalf("search project filter: %v", err)
	}
	if len(pRes.Sessions) != 1 || pRes.Sessions[0].SessionID != "ses_2" {
		t.Fatalf("expected only ses_2 for proj_beta, got %+v", pRes.Sessions)
	}

	// 7. Query stats reflect hits and zero-hits.
	st = mgr.Status()
	if st.Query.TotalQueries != 7 || st.Query.HitQueries != 3 || st.Query.ZeroHitQueries != 4 {
		t.Fatalf("unexpected query stats: %+v", st.Query)
	}

	// 8. Live incremental append + rename + delete.
	now := time.Now().UnixMilli()
	if err := db.Exec(`INSERT INTO session_entry (id, session_id, seq, type, created, data) VALUES (?, ?, ?, 'message', ?, ?)`,
		"msg_u3", "ses_2", 3, now, `{"role":"user","content":"新增测试关键词 量子纠缠排查"}`,
	).Error; err != nil {
		t.Fatalf("insert new entry: %v", err)
	}
	mgr.NotifyEntryAppended()
	waitReady(t, mgr)

	incRes, err := mgr.Search(context.Background(), QueryRequest{Query: "量子纠缠"})
	if err != nil || incRes.TotalHits != 1 {
		t.Fatalf("expected incremental hit for 量子纠缠, err=%v res=%+v", err, incRes)
	}

	// Rename session title.
	if err := db.Exec(`UPDATE session SET title = ? WHERE id = ?`, "独一无二的新标题", "ses_2").Error; err != nil {
		t.Fatalf("update title: %v", err)
	}
	mgr.NotifySessionTitleChanged("ses_2")
	time.Sleep(80 * time.Millisecond)
	titleRes, err := mgr.Search(context.Background(), QueryRequest{Query: "独一无二"})
	if err != nil || len(titleRes.Sessions) != 1 || titleRes.Sessions[0].SessionID != "ses_2" {
		t.Fatalf("expected title match after rename, err=%v res=%+v", err, titleRes)
	}

	// Delete session from DB and notify.
	db.Exec(`DELETE FROM session_entry WHERE session_id = ?`, "ses_2")
	db.Exec(`DELETE FROM session WHERE id = ?`, "ses_2")
	mgr.NotifySessionDeleted("ses_2")
	time.Sleep(80 * time.Millisecond)
	delRes, err := mgr.Search(context.Background(), QueryRequest{Query: "量子纠缠"})
	if err != nil || delRes.TotalHits != 0 {
		t.Fatalf("expected 0 hits after session deletion, err=%v res=%+v", err, delRes)
	}

	// 9. Disable preserves index on disk.
	if _, err := mgr.SetEnabled(false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	st = mgr.Status()
	if st.Enabled || st.State != StateDisabled || !st.Index.IndexExists {
		t.Fatalf("disable should keep index on disk, got %+v", st)
	}

	// 10. Clear removes directory from disk and zeroes stats.
	if _, err := mgr.Clear(); err != nil {
		t.Fatalf("clear: %v", err)
	}
	st = mgr.Status()
	if st.Enabled || st.Index.IndexExists || st.Index.DiskBytes != 0 || st.Index.IndexedDocs != 0 || st.Query.TotalQueries != 0 {
		t.Fatalf("clear should wipe disk and stats, got %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dataDir, searchDirName)); !os.IsNotExist(err) {
		t.Fatalf("expected search dir to be deleted, stat err=%v", err)
	}
}
