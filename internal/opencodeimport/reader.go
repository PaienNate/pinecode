package opencodeimport

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	_ "github.com/ncruces/go-sqlite3/driver"
)

const (
	defaultDBFileName = "opencode.db"
	maxSubagentDepth  = 32
)

// DefaultCandidates probes common local OpenCode database paths across Linux,
// macOS, and Windows and returns every existing database along with its
// top-level session count.
func DefaultCandidates() []SourceCandidate {
	var rawPaths []string

	if env := strings.TrimSpace(os.Getenv("OPENCODE_DB")); env != "" {
		rawPaths = append(rawPaths, env)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		rawPaths = append(rawPaths, filepath.Join(xdg, "opencode", defaultDBFileName))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		// xdg-basedir uses ~/.local/share on Linux, macOS, and Windows.
		rawPaths = append(rawPaths, filepath.Join(home, ".local", "share", "opencode", defaultDBFileName))
		if runtime.GOOS == "darwin" {
			rawPaths = append(rawPaths, filepath.Join(home, "Library", "Application Support", "opencode", defaultDBFileName))
		}
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		rawPaths = append(rawPaths, filepath.Join(localAppData, "opencode", defaultDBFileName))
	}
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		rawPaths = append(rawPaths, filepath.Join(appData, "opencode", defaultDBFileName))
	}

	seen := make(map[string]struct{}, len(rawPaths))
	out := make([]SourceCandidate, 0, len(rawPaths))
	for _, raw := range rawPaths {
		resolved, err := ResolveSourceDBPath(raw)
		if err != nil {
			continue
		}
		key := resolved
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		count, err := quickCountTopSessions(resolved)
		if err != nil {
			continue
		}
		out = append(out, SourceCandidate{
			Path:         resolved,
			SessionCount: count,
		})
	}
	return out
}

// ResolveSourceDBPath accepts either a direct path to an opencode.db file or a
// directory containing opencode.db, and returns the absolute file path.
func ResolveSourceDBPath(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", errors.New("opencode database path is empty")
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve opencode path %q: %w", trimmed, err)
	}
	info, err := os.Stat(abs) //nolint:gosec // user-supplied or probed opencode.db path
	if err != nil {
		return "", fmt.Errorf("opencode path %q: %w", abs, err)
	}
	if info.IsDir() {
		candidate := filepath.Join(abs, defaultDBFileName)
		fi, err := os.Stat(candidate) //nolint:gosec // probing opencode.db inside specified dir
		if err != nil || fi.IsDir() {
			return "", fmt.Errorf("opencode.db not found in directory %q", abs)
		}
		return candidate, nil
	}
	return abs, nil
}

// buildReadOnlyDSN constructs a cross-platform SQLite file URI (including
// Windows drive paths like file:C:/Users/.../opencode.db?mode=ro...).
func buildReadOnlyDSN(absPath string, immutable bool) string {
	slashed := filepath.ToSlash(absPath)
	escaped := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(slashed)

	values := url.Values{}
	values.Set("mode", "ro")
	if immutable {
		values.Set("immutable", "1")
	}
	values.Add("_pragma", "query_only(1)")
	values.Add("_pragma", "busy_timeout(5000)")
	values.Add("_pragma", "cache_size(-8192)")
	return "file:" + escaped + "?" + values.Encode()
}

func hasWALSidecar(dbPath string) bool {
	info, err := os.Stat(dbPath + "-wal")
	return err == nil && !info.IsDir() && info.Size() > 0
}

// openSourceDB opens an OpenCode SQLite database strictly read-only. If the
// database lives on read-only media (where SQLite cannot create a -shm file)
// and has no active non-empty -wal file, it retries with immutable=1.
func openSourceDB(dbPath string) (*sql.DB, error) {
	abs, err := ResolveSourceDBPath(dbPath)
	if err != nil {
		return nil, err
	}

	tryOpen := func(immutable bool) (*sql.DB, error) {
		dsn := buildReadOnlyDSN(abs, immutable)
		db, err := sql.Open("sqlite3", dsn)
		if err != nil {
			return nil, err
		}
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		var one int
		if err := db.QueryRow("SELECT 1 FROM sqlite_master LIMIT 1").Scan(&one); err != nil && !errors.Is(err, sql.ErrNoRows) {
			_ = db.Close()
			return nil, err
		}
		return db, nil
	}

	db, err := tryOpen(false)
	if err == nil {
		return db, nil
	}
	if !hasWALSidecar(abs) {
		if immDB, immErr := tryOpen(true); immErr == nil {
			return immDB, nil
		}
	}
	return nil, fmt.Errorf("open opencode db %q: %w", abs, err)
}

func quickCountTopSessions(dbPath string) (int, error) {
	db, err := openSourceDB(dbPath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()

	hasV2 := tableExists(db, "session_v2") && tableExists(db, "session_message")
	if hasV2 {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM session_v2 WHERE parent_id IS NULL OR parent_id = ''").Scan(&count); err == nil && count > 0 {
			return count, nil
		}
	}
	if tableExists(db, "session") {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM session WHERE parent_id IS NULL OR parent_id = ''").Scan(&count); err == nil {
			return count, nil
		}
	}
	if hasV2 {
		return 0, nil
	}
	return 0, errors.New("not a recognized opencode database (missing session_v2 / session table)")
}

func tableExists(db *sql.DB, name string) bool {
	var found string
	err := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name = ?", name).Scan(&found)
	return err == nil && found == name
}

func tableColumns(db *sql.DB, table string) map[string]bool {
	cols := make(map[string]bool)
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return cols
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk) == nil {
			cols[name] = true
		}
	}
	return cols
}

func loadProjects(db *sql.DB) map[string]ocProject {
	out := make(map[string]ocProject)
	if !tableExists(db, "project") {
		return out
	}
	rows, err := db.Query("SELECT id, worktree, COALESCE(vcs, ''), COALESCE(name, '') FROM project")
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p ocProject
		if rows.Scan(&p.ID, &p.Worktree, &p.Vcs, &p.Name) == nil {
			out[p.ID] = p
		}
	}
	return out
}

func loadMessageCounts(db *sql.DB, table string) map[string]int {
	out := make(map[string]int)
	if !tableExists(db, table) {
		return out
	}
	// Uses session_id index without scanning payload blobs.
	rows, err := db.Query("SELECT session_id, COUNT(*) FROM " + table + " GROUP BY session_id")
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var sid string
		var cnt int
		if rows.Scan(&sid, &cnt) == nil {
			out[sid] = cnt
		}
	}
	return out
}

func colExpr(cols map[string]bool, name, fallback string) string {
	if cols[name] {
		return "COALESCE(" + name + ", " + fallback + ")"
	}
	return fallback
}

// discoverSessions loads all sessions from session_v2 (preferred) plus any
// unmigrated legacy v1 sessions from the session table, computes parent-child
// depths, and filters according to options.
func discoverSessions(db *sql.DB, includeSubagents, includeArchived bool) (sessions []ocSession, archivedCount int, err error) {
	hasV2 := tableExists(db, "session_v2") && tableExists(db, "session_message")
	hasV1 := tableExists(db, "session") && tableExists(db, "message")
	if !hasV2 && !hasV1 {
		return nil, 0, errors.New("not a recognized opencode database (missing session_v2 and session tables)")
	}

	projects := loadProjects(db)
	seen := make(map[string]struct{})
	var all []ocSession

	if hasV2 {
		v2Counts := loadMessageCounts(db, "session_message")
		v2Rows, qErr := querySessionsTable(db, "session_v2", schemaV2, projects, v2Counts)
		if qErr != nil {
			return nil, 0, qErr
		}
		for _, s := range v2Rows {
			seen[s.ID] = struct{}{}
			all = append(all, s)
		}
	}

	if hasV1 {
		v1Counts := loadMessageCounts(db, "message")
		v1Rows, qErr := querySessionsTable(db, "session", schemaV1, projects, v1Counts)
		if qErr != nil && !hasV2 {
			return nil, 0, qErr
		}
		for _, s := range v1Rows {
			if _, dup := seen[s.ID]; dup {
				continue
			}
			seen[s.ID] = struct{}{}
			all = append(all, s)
		}
	}

	// Build parent lookup and compute depth so parents always come before children.
	byID := make(map[string]ocSession, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}

	isArchived := func(s ocSession) bool {
		if s.TimeArchived > 0 {
			return true
		}
		cur := s
		visited := map[string]bool{cur.ID: true}
		for depth := 0; cur.ParentID != "" && depth < maxSubagentDepth; depth++ {
			parent, ok := byID[cur.ParentID]
			if !ok || visited[parent.ID] {
				break
			}
			visited[parent.ID] = true
			if parent.TimeArchived > 0 {
				return true
			}
			cur = parent
		}
		return false
	}

	depthOf := func(s ocSession) int {
		depth := 0
		cur := s
		visited := map[string]bool{cur.ID: true}
		for cur.ParentID != "" && depth < maxSubagentDepth {
			parent, ok := byID[cur.ParentID]
			if !ok || visited[parent.ID] {
				break
			}
			visited[parent.ID] = true
			depth++
			cur = parent
		}
		return depth
	}

	filtered := make([]ocSession, 0, len(all))
	for _, s := range all {
		s.IsSubagent = strings.TrimSpace(s.ParentID) != ""
		s.Depth = depthOf(s)

		if !includeSubagents && s.IsSubagent {
			continue
		}
		if s.TimeArchived > 0 {
			archivedCount++
		}
		if !includeArchived && isArchived(s) {
			continue
		}
		filtered = append(filtered, s)
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Depth != filtered[j].Depth {
			return filtered[i].Depth < filtered[j].Depth
		}
		if filtered[i].TimeCreated != filtered[j].TimeCreated {
			return filtered[i].TimeCreated < filtered[j].TimeCreated
		}
		return filtered[i].ID < filtered[j].ID
	})

	return filtered, archivedCount, nil
}

func querySessionsTable(
	db *sql.DB,
	table string,
	schema schemaVersion,
	projects map[string]ocProject,
	msgCounts map[string]int,
) ([]ocSession, error) {
	cols := tableColumns(db, table)
	query := fmt.Sprintf(`SELECT
		id,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s,
		%s
	FROM %s`,
		colExpr(cols, "project_id", "''"),
		colExpr(cols, "parent_id", "''"),
		colExpr(cols, "slug", "''"),
		colExpr(cols, "directory", "''"),
		colExpr(cols, "path", "''"),
		colExpr(cols, "title", "''"),
		colExpr(cols, "version", "''"),
		colExpr(cols, "agent", "''"),
		colExpr(cols, "model", "''"),
		colExpr(cols, "cost", "0"),
		colExpr(cols, "tokens_input", "0"),
		colExpr(cols, "tokens_output", "0"),
		colExpr(cols, "tokens_reasoning", "0"),
		colExpr(cols, "tokens_cache_read", "0"),
		colExpr(cols, "tokens_cache_write", "0"),
		colExpr(cols, "time_created", "0"),
		colExpr(cols, "time_updated", "0"),
		colExpr(cols, "time_archived", "0"),
		colExpr(cols, "time_idle", "0"),
		colExpr(cols, "time_viewed", "0"),
		colExpr(cols, "idle_outcome", "''"),
		table,
	)

	rows, err := db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	var out []ocSession
	for rows.Next() {
		var s ocSession
		if err := rows.Scan(
			&s.ID,
			&s.ProjectID,
			&s.ParentID,
			&s.Slug,
			&s.Directory,
			&s.Subpath,
			&s.Title,
			&s.Version,
			&s.Agent,
			&s.ModelRaw,
			&s.Cost,
			&s.TokensInput,
			&s.TokensOutput,
			&s.TokensReasoning,
			&s.TokensCacheRead,
			&s.TokensCacheWrite,
			&s.TimeCreated,
			&s.TimeUpdated,
			&s.TimeArchived,
			&s.TimeIdle,
			&s.TimeViewed,
			&s.IdleOutcome,
		); err != nil {
			return nil, fmt.Errorf("scan %s: %w", table, err)
		}
		s.Schema = schema
		if p, ok := projects[s.ProjectID]; ok {
			s.ProjectWorktree = p.Worktree
		}
		s.MessageCount = msgCounts[s.ID]
		out = append(out, s)
	}
	return out, rows.Err()
}

// loadSessionMessagesV2 reads all v2 messages for one session ordered by seq.
func loadSessionMessagesV2(db *sql.DB, sessionID string) ([]ocMessageRow, error) {
	rows, err := db.Query(
		`SELECT id, type, seq, time_created, time_updated, data
		 FROM session_message
		 WHERE session_id = ?
		 ORDER BY seq ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("query session_message for %s: %w", sessionID, err)
	}
	defer func() { _ = rows.Close() }()

	var out []ocMessageRow
	for rows.Next() {
		var r ocMessageRow
		if err := rows.Scan(&r.ID, &r.Type, &r.Seq, &r.TimeCreated, &r.TimeUpdated, &r.Data); err != nil {
			return nil, fmt.Errorf("scan session_message for %s: %w", sessionID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// loadSessionMessagesV1 synthesizes v2-shaped ocMessageRow slices from legacy
// OpenCode v1 message + part tables so the same conversion pipeline handles both.
func loadSessionMessagesV1(db *sql.DB, sessionID string) ([]ocMessageRow, error) {
	type v1Msg struct {
		id          string
		timeCreated int64
		timeUpdated int64
		data        string
	}
	msgRows, err := db.Query(
		`SELECT id, time_created, time_updated, data
		 FROM message
		 WHERE session_id = ?
		 ORDER BY time_created ASC, id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("query v1 message for %s: %w", sessionID, err)
	}
	var msgs []v1Msg
	for msgRows.Next() {
		var m v1Msg
		if scanErr := msgRows.Scan(&m.id, &m.timeCreated, &m.timeUpdated, &m.data); scanErr != nil {
			_ = msgRows.Close()
			return nil, fmt.Errorf("scan v1 message for %s: %w", sessionID, scanErr)
		}
		msgs = append(msgs, m)
	}
	_ = msgRows.Close()
	if err := msgRows.Err(); err != nil {
		return nil, err
	}

	partsByMsg := make(map[string][]string)
	if tableExists(db, "part") {
		pRows, pErr := db.Query(
			`SELECT message_id, data
			 FROM part
			 WHERE session_id = ?
			 ORDER BY time_created ASC, id ASC`,
			sessionID,
		)
		if pErr == nil {
			for pRows.Next() {
				var mid, pdata string
				if pRows.Scan(&mid, &pdata) == nil {
					partsByMsg[mid] = append(partsByMsg[mid], pdata)
				}
			}
			_ = pRows.Close()
		}
	}

	var out []ocMessageRow
	var seq int64
	lastWasAssistant := false

	for _, m := range msgs {
		var raw map[string]any
		if json.Unmarshal([]byte(m.data), &raw) != nil {
			continue
		}
		role, _ := raw["role"].(string)
		parts := partsByMsg[m.id]

		switch role {
		case "user":
			if lastWasAssistant {
				idleBytes, _ := json.Marshal(ocIdleData{
					Time:    ocTime{Created: float64(m.timeCreated)},
					Outcome: "succeeded",
				})
				out = append(out, ocMessageRow{
					ID:          m.id + "_idle",
					Type:        "idle",
					Seq:         seq,
					TimeCreated: m.timeCreated,
					TimeUpdated: m.timeCreated,
					Data:        string(idleBytes),
				})
				seq++
				lastWasAssistant = false
			}
			var texts []string
			var files []ocFileAttachment
			for _, ps := range parts {
				var p map[string]any
				if json.Unmarshal([]byte(ps), &p) != nil {
					continue
				}
				switch strField(p, "type") {
				case "text":
					if t := strField(p, "text"); t != "" {
						texts = append(texts, t)
					}
				case "file":
					files = append(files, ocFileAttachment{
						URL:  strField(p, "url"),
						Mime: strField(p, "mime"),
						Name: strField(p, "filename"),
					})
				}
			}
			userData := ocUserData{
				Text:  strings.Join(texts, "\n"),
				Time:  ocTime{Created: float64(m.timeCreated)},
				Files: files,
			}
			encoded, _ := json.Marshal(userData)
			out = append(out, ocMessageRow{
				ID:          m.id,
				Type:        "user",
				Seq:         seq,
				TimeCreated: m.timeCreated,
				TimeUpdated: m.timeUpdated,
				Data:        string(encoded),
			})
			seq++

		case "assistant":
			assist := ocAssistantData{
				Agent: strField(raw, "agent"),
				Time: ocTime{
					Created:   float64(m.timeCreated),
					Completed: float64(m.timeUpdated),
				},
			}
			if cost, ok := raw["cost"].(float64); ok {
				assist.Cost = cost
			}
			if finish := strField(raw, "finish"); finish != "" {
				assist.Finish = finish
			}
			provID := strField(raw, "providerID")
			modID := strField(raw, "modelID")
			if provID != "" || modID != "" {
				assist.Model = &ocModelRef{ProviderID: provID, ID: modID}
			}
			if tokRaw, ok := raw["tokens"]; ok {
				if b, mErr := json.Marshal(tokRaw); mErr == nil {
					var tok ocTokens
					if json.Unmarshal(b, &tok) == nil {
						assist.Tokens = &tok
					}
				}
			}
			if errRaw, ok := raw["error"]; ok && errRaw != nil {
				if b, mErr := json.Marshal(errRaw); mErr == nil {
					var oe ocError
					if json.Unmarshal(b, &oe) == nil {
						assist.Error = &oe
					}
				}
			}

			for _, ps := range parts {
				var p map[string]any
				if json.Unmarshal([]byte(ps), &p) != nil {
					continue
				}
				switch strField(p, "type") {
				case "reasoning":
					part := ocContentPart{Type: "reasoning", Text: strField(p, "text")}
					if tm, ok := p["time"].(map[string]any); ok {
						part.Time = &ocTime{
							Created:   floatField(tm, "start"),
							Completed: floatField(tm, "end"),
						}
					}
					assist.Content = append(assist.Content, part)
				case "text":
					assist.Content = append(assist.Content, ocContentPart{
						Type: "text",
						Text: strField(p, "text"),
					})
				case "tool":
					toolPart := ocContentPart{
						Type: "tool",
						ID:   strField(p, "callID"),
						Name: strField(p, "tool"),
					}
					if stRaw, ok := p["state"]; ok {
						if b, mErr := json.Marshal(stRaw); mErr == nil {
							var st ocToolState
							if json.Unmarshal(b, &st) == nil {
								toolPart.State = &st
								if st.Time != nil && toolPart.Time == nil {
									toolPart.Time = &ocTime{
										Created:   st.Time.Start,
										Completed: st.Time.End,
									}
								}
							}
						}
					}
					assist.Content = append(assist.Content, toolPart)
				}
			}

			encoded, _ := json.Marshal(assist)
			out = append(out, ocMessageRow{
				ID:          m.id,
				Type:        "assistant",
				Seq:         seq,
				TimeCreated: m.timeCreated,
				TimeUpdated: m.timeUpdated,
				Data:        string(encoded),
			})
			seq++
			lastWasAssistant = true
		}
	}

	return out, nil
}

func strField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func floatField(m map[string]any, key string) float64 {
	v, _ := m[key].(float64)
	return v
}
