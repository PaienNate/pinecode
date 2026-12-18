package opencodeimport

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/model"
	"auth/service/session"
	"auth/utils"
)

func openTestTargetDB(t *testing.T) {
	t.Helper()
	cfg := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "pinecode-test.db"),
		AutoMigrate: true,
	}
	if err := model.DBInit(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)
}

func createSampleOpenCodeV2DB(t *testing.T, workDir, deletedWorktree string) string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "opencode.db")
	src, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()

	ddl := `
CREATE TABLE project (
	id text PRIMARY KEY,
	worktree text NOT NULL,
	vcs text,
	name text
);
CREATE TABLE session_v2 (
	id text PRIMARY KEY,
	project_id text NOT NULL,
	parent_id text,
	slug text NOT NULL,
	directory text NOT NULL,
	path text,
	title text,
	version text NOT NULL,
	agent text,
	model text,
	cost real DEFAULT 0 NOT NULL,
	tokens_input integer DEFAULT 0 NOT NULL,
	tokens_output integer DEFAULT 0 NOT NULL,
	tokens_reasoning integer DEFAULT 0 NOT NULL,
	tokens_cache_read integer DEFAULT 0 NOT NULL,
	tokens_cache_write integer DEFAULT 0 NOT NULL,
	time_created integer NOT NULL,
	time_updated integer NOT NULL,
	time_archived integer,
	time_idle integer,
	time_viewed integer,
	idle_outcome text
);
CREATE TABLE session_message (
	id text PRIMARY KEY,
	session_id text NOT NULL,
	type text NOT NULL,
	seq integer NOT NULL,
	time_created integer NOT NULL,
	time_updated integer NOT NULL,
	data text NOT NULL
);
CREATE UNIQUE INDEX session_message_session_seq_idx ON session_message (session_id, seq);
`
	if _, err := src.Exec(ddl); err != nil {
		t.Fatal(err)
	}

	if _, err := src.Exec(`INSERT INTO project (id, worktree, vcs, name) VALUES (?, ?, 'git', 'demo')`, "proj_1", workDir); err != nil {
		t.Fatal(err)
	}

	modelJSON := `{"id":"deepseek-flash","providerID":"deepseek","variant":"default"}`
	// Main session (uses deletedWorktree to verify fallback to project.worktree).
	if _, err := src.Exec(`
		INSERT INTO session_v2 (
			id, project_id, parent_id, slug, directory, path, title, version, agent, model,
			cost, tokens_input, tokens_output, tokens_reasoning, tokens_cache_read, tokens_cache_write,
			time_created, time_updated, time_archived, time_idle, time_viewed, idle_outcome
		) VALUES (?, ?, NULL, 'glowing-moon', ?, '', 'Main OpenCode Session', '2.0.27', 'build', ?,
			0.12, 1634, 500, 120, 44544, 0,
			1795000000000, 1795000050000, NULL, 1795000050010, 1795000051000, 'succeeded')
	`, "ses_oc_main", "proj_1", deletedWorktree, modelJSON); err != nil {
		t.Fatal(err)
	}

	// Child subagent session.
	if _, err := src.Exec(`
		INSERT INTO session_v2 (
			id, project_id, parent_id, slug, directory, path, title, version, agent, model,
			cost, tokens_input, tokens_output, tokens_reasoning, tokens_cache_read, tokens_cache_write,
			time_created, time_updated, time_archived, time_idle, time_viewed, idle_outcome
		) VALUES (?, ?, ?, 'swift-owl', ?, '', 'Explore subagent', '2.0.27', 'explore', ?,
			0.01, 200, 50, 0, 1000, 0,
			1795000010000, 1795000020000, NULL, 1795000020005, NULL, 'succeeded')
	`, "ses_oc_sub", "proj_1", "ses_oc_main", workDir, modelJSON); err != nil {
		t.Fatal(err)
	}

	// Archived session.
	if _, err := src.Exec(`
		INSERT INTO session_v2 (
			id, project_id, parent_id, slug, directory, path, title, version, agent, model,
			cost, tokens_input, tokens_output, tokens_reasoning, tokens_cache_read, tokens_cache_write,
			time_created, time_updated, time_archived, time_idle, time_viewed, idle_outcome
		) VALUES (?, ?, NULL, 'old-pine', ?, '', 'Archived Session', '2.0.27', 'plan', ?,
			0, 10, 10, 0, 0, 0,
			1794000000000, 1794000010000, 1794000020000, 1794000010005, NULL, 'succeeded')
	`, "ses_oc_arch", "proj_1", workDir, modelJSON); err != nil {
		t.Fatal(err)
	}

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	userData := map[string]any{
		"text": "Check this screenshot and run tests",
		"time": map[string]any{"created": 1795000001000},
		"files": []map[string]any{{
			"data": base64.StdEncoding.EncodeToString(pngBytes),
			"mime": "image/png",
			"name": "shot.png",
		}},
	}
	compactionData := map[string]any{
		"time":    map[string]any{"created": 1795000002000},
		"status":  "completed",
		"reason":  "auto",
		"summary": "Earlier discussion summarized.",
		"cost":    0.02,
	}
	assistantToolData := map[string]any{
		"agent":     "build",
		"model":     map[string]any{"id": "deepseek-flash", "providerID": "deepseek", "variant": "default"},
		"finish":    "tool-calls",
		"rawFinish": "tool_calls",
		"cost":      0.08,
		"time": map[string]any{
			"created":    1795000003000,
			"firstToken": 1795000003400,
			"streamed":   1795000004000,
			"completed":  1795000009000,
		},
		"tokens": map[string]any{
			"input":     1634,
			"output":    500,
			"reasoning": 120,
			"cache":     map[string]any{"read": 44544, "write": 100},
		},
		"snapshot": map[string]any{
			"files": []string{"main.go"},
		},
		"content": []map[string]any{
			{
				"type": "reasoning",
				"text": "Let's inspect the file and run shell command.",
				"time": map[string]any{"created": 1795000003100, "completed": 1795000003500},
			},
			{
				"type": "text",
				"text": "Running checks now.",
			},
			{
				"type": "tool",
				"id":   "call_bash_1",
				"name": "bash",
				"state": map[string]any{
					"status":   "completed",
					"input":    map[string]any{"command": "go test ./..."},
					"content":  []map[string]any{{"type": "text", "text": "ok all tests"}},
					"metadata": map[string]any{"exit": 0, "truncated": false},
				},
				"time": map[string]any{"created": 1795000004000, "ran": 1795000004100, "completed": 1795000006000},
			},
			{
				"type": "tool",
				"id":   "call_read_1",
				"name": "read",
				"state": map[string]any{
					"status": "error",
					"input":  map[string]any{"filePath": "missing.go"},
					"error":  map[string]any{"type": "unknown", "message": "file not found"},
				},
				"time": map[string]any{"created": 1795000006000, "completed": 1795000006200},
			},
			{
				"type": "tool",
				"id":   "call_orphan_1",
				"name": "shell",
				"state": map[string]any{
					"status": "running",
					"input":  map[string]any{"command": "sleep 99"},
				},
			},
		},
	}
	idleData := map[string]any{
		"time":    map[string]any{"created": 1795000010000},
		"outcome": "succeeded",
	}
	systemData := map[string]any{
		"text": "The available tools have changed.",
		"time": map[string]any{"created": 1795000000500},
	}

	insertMsg := func(sid, id, typ string, seq int64, tc, tu int64, payload any) {
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := src.Exec(
			`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, sid, typ, seq, tc, tu, string(b),
		); err != nil {
			t.Fatal(err)
		}
	}

	insertMsg("ses_oc_main", "msg_0", "system", 0, 1795000000500, 1795000000500, systemData)
	insertMsg("ses_oc_main", "msg_1", "user", 1, 1795000001000, 1795000001000, userData)
	insertMsg("ses_oc_main", "msg_2", "compaction", 2, 1795000002000, 1795000002000, compactionData)
	insertMsg("ses_oc_main", "msg_3", "assistant", 3, 1795000003000, 1795000009000, assistantToolData)
	insertMsg("ses_oc_main", "msg_4", "idle", 4, 1795000010000, 1795000010000, idleData)

	insertMsg("ses_oc_sub", "msg_s1", "user", 0, 1795000010100, 1795000010100, map[string]any{
		"text": "Find callers",
		"time": map[string]any{"created": 1795000010100},
	})
	insertMsg("ses_oc_sub", "msg_s2", "assistant", 1, 1795000010200, 1795000015000, map[string]any{
		"agent":   "explore",
		"finish":  "stop",
		"time":    map[string]any{"created": 1795000010200, "completed": 1795000015000},
		"content": []map[string]any{{"type": "text", "text": "Found 2 callers."}},
	})

	insertMsg("ses_oc_arch", "msg_a1", "user", 0, 1794000001000, 1794000001000, map[string]any{
		"text": "Old question",
		"time": map[string]any{"created": 1794000001000},
	})

	return dbPath
}

func TestScanAndImportOpenCodeV2EndToEnd(t *testing.T) {
	openTestTargetDB(t)
	db := model.GetDB()

	prov := model.ProviderModel{
		ID:          "prov_deepseek",
		Name:        "deepseek",
		DisplayName: "DeepSeek",
		Type:        "deepseek",
		BaseURL:     "https://api.deepseek.com",
	}
	if err := db.Create(&prov).Error; err != nil {
		t.Fatal(err)
	}

	workDir := t.TempDir()
	deletedWorktree := filepath.Join(workDir, ".worktrees", "removed-branch")
	srcPath := createSampleOpenCodeV2DB(t, workDir, deletedWorktree)

	// Verify directory-path resolution works too (pass parent directory instead of file).
	resolved, err := ResolveSourceDBPath(filepath.Dir(srcPath))
	if err != nil {
		t.Fatalf("ResolveSourceDBPath(dir) failed: %v", err)
	}
	if resolved != srcPath {
		t.Fatalf("resolved = %q, want %q", resolved, srcPath)
	}

	// 1. Scan excluding archived.
	scanNoArch, err := Scan(db, ScanOptions{
		SourcePath:       srcPath,
		IncludeSubagents: true,
		IncludeArchived:  false,
	})
	if err != nil {
		t.Fatalf("Scan(no archived) failed: %v", err)
	}
	if scanNoArch.TotalSessions != 1 || scanNoArch.SubagentSessions != 1 || scanNoArch.ArchivedSessions != 1 {
		t.Fatalf("unexpected scan counts: %+v", scanNoArch)
	}

	// 2. Scan including archived.
	scanAll, err := Scan(db, ScanOptions{
		SourcePath:       srcPath,
		IncludeSubagents: true,
		IncludeArchived:  true,
	})
	if err != nil {
		t.Fatalf("Scan(all) failed: %v", err)
	}
	if scanAll.TotalSessions != 2 || scanAll.SubagentSessions != 1 {
		t.Fatalf("unexpected scanAll counts: %+v", scanAll)
	}
	if len(scanAll.Projects) != 1 || scanAll.Projects[0].CWD != workDir {
		t.Fatalf("expected deleted worktree to collapse into %q, got %+v", workDir, scanAll.Projects)
	}
	if len(scanAll.SourceModels) != 1 || scanAll.SourceModels[0] != "deepseek/deepseek-flash" {
		t.Fatalf("unexpected source models: %+v", scanAll.SourceModels)
	}

	// 3. Import all sessions.
	mediaSaved := 0
	res, err := Import(context.Background(), db, ImportOptions{
		SourcePath:       srcPath,
		IncludeSubagents: true,
		IncludeArchived:  true,
		Mode:             ConflictSkip,
		SaveMedia: func(mimeType string, data []byte) (string, error) {
			mediaSaved++
			return "hash_png_1", nil
		},
	})
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if res.Imported != 3 || res.Failed != 0 || res.Skipped != 0 {
		t.Fatalf("unexpected import result: %+v", res)
	}
	if res.MediaSaved != 1 || mediaSaved != 1 {
		t.Fatalf("expected 1 saved media, got res=%d callback=%d", res.MediaSaved, mediaSaved)
	}

	// 4. Verify main session row & parent-child relationship.
	mainID := DeterministicSessionID("ses_oc_main")
	subID := DeterministicSessionID("ses_oc_sub")
	archID := DeterministicSessionID("ses_oc_arch")

	mainSess, err := session.Get(db, mainID)
	if err != nil {
		t.Fatalf("get main session: %v", err)
	}
	if mainSess.Directory != workDir {
		t.Fatalf("mainSess.Directory = %q, want fallback %q", mainSess.Directory, workDir)
	}
	if !strings.Contains(mainSess.Model, `"prov_deepseek/deepseek-flash"`) {
		t.Fatalf("mainSess.Model = %q, expected resolved prov_deepseek/deepseek-flash", mainSess.Model)
	}
	if mainSess.TokensInput != 1634 || mainSess.TokensOutput != 500 || mainSess.TokensCacheR != 44544 {
		t.Fatalf("unexpected token aggregates on main session: %+v", mainSess)
	}

	subSess, err := session.Get(db, subID)
	if err != nil {
		t.Fatalf("get sub session: %v", err)
	}
	if subSess.ParentID != mainID {
		t.Fatalf("subSess.ParentID = %q, want %q", subSess.ParentID, mainID)
	}

	archSess, err := session.Get(db, archID)
	if err != nil {
		t.Fatalf("get archived session: %v", err)
	}
	if archSess.TimeArchived != 1794000020000 {
		t.Fatalf("archSess.TimeArchived = %d, want 1794000020000", archSess.TimeArchived)
	}

	// 5. Verify entries of main session: user + compaction + assistant + 3 toolResults + idle = 7 entries.
	entries, err := session.ListEntries(db, mainID, "asc", 0)
	if err != nil {
		t.Fatalf("ListEntries(main): %v", err)
	}
	if len(entries) != 7 {
		t.Fatalf("expected 7 entries (user, compaction, assistant, 3 toolResult, idle), got %d", len(entries))
	}

	// Verify compaction firstKeptEntryID points to assistant entry.
	var compData map[string]any
	if err := json.Unmarshal([]byte(entries[1].Data), &compData); err != nil {
		t.Fatal(err)
	}
	if compData["firstKeptEntryID"] != entries[2].ID {
		t.Fatalf("compaction firstKeptEntryID = %v, want %s", compData["firstKeptEntryID"], entries[2].ID)
	}

	// Verify assistant entry token usage adds cache & reasoning back so PineCode's
	// subtraction in tokensFromPayload yields the exact OpenCode values.
	var assistRaw map[string]any
	if err := json.Unmarshal([]byte(entries[2].Data), &assistRaw); err != nil {
		t.Fatal(err)
	}
	usage := assistRaw["usage"].(map[string]any)
	netIn := usage["input"].(float64) - usage["cacheRead"].(float64) - usage["cacheWrite"].(float64)
	netOut := usage["output"].(float64) - usage["reasoning"].(float64)
	if netIn != 1634 || netOut != 500 {
		t.Fatalf("token round-trip mismatch: netIn=%v (want 1634), netOut=%v (want 500)", netIn, netOut)
	}
	if assistRaw["firstToken"].(float64) != 1795000003400 || assistRaw["streamed"].(float64) != 1795000004000 {
		t.Fatalf("unexpected timing on assistant entry: %+v", assistRaw)
	}

	// Verify every "message" entry decodes cleanly via piagent.DecodeAgentMessage
	// and tool names/arguments were normalized (bash->shell, filePath->path).
	var assistantDecoded piagent.AssistantMessage
	var toolResultCount int
	for _, e := range entries {
		if e.Type != "message" {
			continue
		}
		decoded, decErr := piagent.DecodeAgentMessage(json.RawMessage(e.Data))
		if decErr != nil {
			t.Fatalf("DecodeAgentMessage(%s) failed: %v", e.ID, decErr)
		}
		switch m := decoded.(type) {
		case piagent.AssistantMessage:
			assistantDecoded = m
		case piagent.ToolResultMessage:
			toolResultCount++
			if m.ToolCallID == "call_bash_1" && (m.ToolName != "shell" || m.IsError) {
				t.Fatalf("call_bash_1 toolResult unexpected: %+v", m)
			}
			if m.ToolCallID == "call_read_1" && !m.IsError {
				t.Fatalf("call_read_1 should be error: %+v", m)
			}
			if m.ToolCallID == "call_orphan_1" && !m.IsError {
				t.Fatalf("call_orphan_1 should be synthetic error: %+v", m)
			}
		}
	}
	if toolResultCount != 3 {
		t.Fatalf("expected 3 ToolResultMessages, got %d", toolResultCount)
	}
	// Check normalized tool calls on assistant.
	foundShell := false
	foundReadPath := false
	for _, block := range assistantDecoded.Content {
		tc, ok := block.(piagent.ToolCall)
		if !ok {
			continue
		}
		if tc.ID == "call_bash_1" && tc.Name == "shell" {
			foundShell = true
		}
		if tc.ID == "call_read_1" && tc.Name == "read" && strings.Contains(string(tc.Arguments), `"path":"missing.go"`) {
			foundReadPath = true
		}
	}
	if !foundShell || !foundReadPath {
		t.Fatalf("tool normalization failed: foundShell=%v foundReadPath=%v content=%+v", foundShell, foundReadPath, assistantDecoded.Content)
	}

	// Verify idle entry picked up snapshot.files.
	var idleRaw map[string]any
	if err := json.Unmarshal([]byte(entries[6].Data), &idleRaw); err != nil {
		t.Fatal(err)
	}
	if files, ok := idleRaw["files"].([]any); !ok || len(files) != 1 || files[0] != "main.go" {
		t.Fatalf("expected snapshot files on idle entry, got %+v", idleRaw)
	}

	// 6. Repeat import with ConflictSkip should skip all 3.
	resSkip, err := Import(context.Background(), db, ImportOptions{
		SourcePath:       srcPath,
		IncludeSubagents: true,
		IncludeArchived:  true,
		Mode:             ConflictSkip,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resSkip.Skipped != 3 || resSkip.Imported != 0 || resSkip.Updated != 0 {
		t.Fatalf("expected 3 skipped, got %+v", resSkip)
	}

	// 7. Repeat import with ConflictOverwrite should update all 3 cleanly.
	resOverwrite, err := Import(context.Background(), db, ImportOptions{
		SourcePath:       srcPath,
		IncludeSubagents: true,
		IncludeArchived:  true,
		Mode:             ConflictOverwrite,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resOverwrite.Updated != 3 || resOverwrite.Failed != 0 {
		t.Fatalf("expected 3 updated, got %+v", resOverwrite)
	}
}

func TestOpenCodeV1FallbackImport(t *testing.T) {
	openTestTargetDB(t)
	db := model.GetDB()

	workDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "opencode-v1.db")
	src, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()

	_, err = src.Exec(`
CREATE TABLE project (id text PRIMARY KEY, worktree text NOT NULL, vcs text, name text);
CREATE TABLE session (
	id text PRIMARY KEY,
	project_id text NOT NULL,
	parent_id text,
	slug text NOT NULL,
	directory text NOT NULL,
	title text NOT NULL,
	version text NOT NULL,
	time_created integer NOT NULL,
	time_updated integer NOT NULL
);
CREATE TABLE message (
	id text PRIMARY KEY,
	session_id text NOT NULL,
	time_created integer NOT NULL,
	time_updated integer NOT NULL,
	data text NOT NULL
);
CREATE TABLE part (
	id text PRIMARY KEY,
	message_id text NOT NULL,
	session_id text NOT NULL,
	time_created integer NOT NULL,
	time_updated integer NOT NULL,
	data text NOT NULL
);
`)
	if err != nil {
		t.Fatal(err)
	}

	_, _ = src.Exec(`INSERT INTO project VALUES ('p1', ?, 'git', 'v1proj')`, workDir)
	_, _ = src.Exec(`INSERT INTO session VALUES ('ses_v1_1', 'p1', NULL, 'legacy-slug', ?, 'Legacy V1 Chat', '1.14.0', 1776825278000, 1776825290000)`, workDir)
	_, _ = src.Exec(`INSERT INTO message VALUES ('m1', 'ses_v1_1', 1776825278100, 1776825278100, '{"role":"user"}')`)
	_, _ = src.Exec(`INSERT INTO part VALUES ('pt1', 'm1', 'ses_v1_1', 1776825278110, 1776825278110, '{"type":"text","text":"Hello v1"}')`)
	_, _ = src.Exec(`INSERT INTO message VALUES ('m2', 'ses_v1_1', 1776825279000, 1776825285000, '{"role":"assistant","agent":"build","providerID":"deepseek","modelID":"deepseek-chat","cost":0.01,"tokens":{"input":10,"output":20,"reasoning":0,"cache":{"read":100,"write":0}}}')`)
	_, _ = src.Exec(`INSERT INTO part VALUES ('pt2', 'm2', 'ses_v1_1', 1776825279100, 1776825279100, '{"type":"tool","tool":"glob","callID":"tc1","state":{"status":"completed","input":{"pattern":"*.go"},"output":"main.go"}}')`)
	_, _ = src.Exec(`INSERT INTO part VALUES ('pt3', 'm2', 'ses_v1_1', 1776825280000, 1776825280000, '{"type":"text","text":"Found main.go"}')`)

	res, err := Import(context.Background(), db, ImportOptions{
		SourcePath:       dbPath,
		IncludeSubagents: true,
		IncludeArchived:  true,
		Mode:             ConflictSkip,
	})
	if err != nil {
		t.Fatalf("v1 import failed: %v", err)
	}
	if res.Imported != 1 || res.Failed != 0 {
		t.Fatalf("unexpected v1 import result: %+v", res)
	}
	entries, err := session.ListEntries(db, DeterministicSessionID("ses_v1_1"), "asc", 0)
	if err != nil {
		t.Fatal(err)
	}
	// user + assistant + toolResult + synthetic trailing idle = 4 entries
	if len(entries) != 4 {
		t.Fatalf("expected 4 v1 entries, got %d", len(entries))
	}
}

func TestBuildReadOnlyDSN(t *testing.T) {
	dsn := buildReadOnlyDSN("/home/user/with #1?%20/opencode.db", false)
	if !strings.HasPrefix(dsn, "file:/home/user/with %231%3F%2520/opencode.db?") {
		t.Fatalf("unexpected escaped DSN: %s", dsn)
	}
	if !strings.Contains(dsn, "mode=ro") || !strings.Contains(dsn, "query_only") {
		t.Fatalf("expected mode=ro and query_only pragma: %s", dsn)
	}
	imm := buildReadOnlyDSN("/tmp/opencode.db", true)
	if !strings.Contains(imm, "immutable=1") {
		t.Fatalf("expected immutable=1 in DSN: %s", imm)
	}
}
