package coddyimport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"auth/model"
	"auth/service/project"
)

const maxSubagentDepth = 32

// DefaultCandidates probes common local coddy-agent session directories and
// returns every directory that exists on disk along with its top-level bundle count.
func DefaultCandidates() []SourceCandidate {
	seen := make(map[string]struct{})
	var rawPaths []string

	if env := strings.TrimSpace(os.Getenv("CODDY_HOME")); env != "" {
		rawPaths = append(rawPaths, filepath.Join(env, "sessions"))
	}
	rawPaths = append(rawPaths, "/opt/coddy/home/sessions")
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		rawPaths = append(rawPaths, filepath.Join(home, ".coddy", "sessions"))
	}

	out := make([]SourceCandidate, 0, len(rawPaths))
	for _, p := range rawPaths {
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		if _, dup := seen[abs]; dup {
			continue
		}
		seen[abs] = struct{}{}

		info, err := os.Stat(abs) //nolint:gosec // probing known local coddy-agent session directories
		if err != nil || !info.IsDir() {
			continue
		}
		count := countTopBundles(abs)
		out = append(out, SourceCandidate{Path: abs, SessionCount: count})
	}
	return out
}

func countTopBundles(root string) int {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	count := 0
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		if fi, err := os.Stat(filepath.Join(root, ent.Name(), "session.json")); err == nil && !fi.IsDir() { //nolint:gosec // ent.Name() is a single directory entry from ReadDir(root)
			count++
		}
	}
	return count
}

// Scan inspects a coddy-agent sessions directory without writing anything.
func Scan(db *gorm.DB, opts ScanOptions) (*ScanResult, error) {
	candidates := DefaultCandidates()
	sourceDir := strings.TrimSpace(opts.SourceDir)
	if sourceDir == "" && len(candidates) > 0 {
		sourceDir = candidates[0].Path
	}

	res := &ScanResult{
		SourceDir:    sourceDir,
		Candidates:   candidates,
		Projects:     []ProjectSummary{},
		SourceModels: []string{},
	}
	if sourceDir == "" {
		return res, nil
	}

	info, err := os.Stat(sourceDir)
	if err != nil {
		return nil, fmt.Errorf("coddy sessions dir %q: %w", sourceDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("coddy sessions path %q is not a directory", sourceDir)
	}

	bundles, schedulerSkipped, archivedCount, err := discoverBundles(sourceDir, opts.IncludeSubagents, opts.IncludeArchived, opts.IncludeScheduler)
	if err != nil {
		return nil, err
	}
	existing := loadExistingImportState(db)

	projMap := make(map[string]*ProjectSummary)
	modelSet := make(map[string]struct{})

	res.SchedulerSkipped = schedulerSkipped
	res.ArchivedSessions = archivedCount

	for _, b := range bundles {
		cwd := normalizeCWD(b.Meta.CWD)
		ps, ok := projMap[cwd]
		if !ok {
			ps = &ProjectSummary{CWD: cwd}
			projMap[cwd] = ps
		}

		if b.IsSubagent {
			res.SubagentSessions++
			ps.SubagentCount++
		} else {
			res.TotalSessions++
			ps.SessionCount++
		}
		res.TotalMessages += b.EstimatedMsgs
		ps.MessageCount += b.EstimatedMsgs

		if sel := strings.TrimSpace(b.Meta.SelectedModelID); sel != "" {
			modelSet[sel] = struct{}{}
		}

		targetID := DeterministicSessionID(b.SourceID)
		if prevUpdated, exists := existing[targetID]; exists {
			res.AlreadyImported++
			ps.AlreadyImported++
			srcUpdated := parseTimeMillis(b.Meta.UpdatedAt, 0)
			if srcUpdated > prevUpdated {
				res.Updatable++
				ps.Updatable++
			}
		}
	}

	projects := make([]ProjectSummary, 0, len(projMap))
	for _, ps := range projMap {
		projects = append(projects, *ps)
	}
	sort.Slice(projects, func(i, j int) bool {
		if projects[i].SessionCount != projects[j].SessionCount {
			return projects[i].SessionCount > projects[j].SessionCount
		}
		return projects[i].CWD < projects[j].CWD
	})
	res.Projects = projects

	models := make([]string, 0, len(modelSet))
	for m := range modelSet {
		models = append(models, m)
	}
	sort.Strings(models)
	res.SourceModels = models

	return res, nil
}

// Import migrates matching coddy-agent session bundles into PineCode's SQLite DB.
func Import(ctx context.Context, db *gorm.DB, opts ImportOptions) (*ImportResult, error) {
	if db == nil {
		return nil, errors.New("coddyimport: database is required")
	}
	sourceDir := strings.TrimSpace(opts.SourceDir)
	if sourceDir == "" {
		return nil, errors.New("coddyimport: sourceDir is required")
	}
	info, err := os.Stat(sourceDir)
	if err != nil {
		return nil, fmt.Errorf("coddy sessions dir %q: %w", sourceDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("coddy sessions path %q is not a directory", sourceDir)
	}

	mode := opts.Mode
	if mode == "" {
		mode = ConflictSkip
	}

	bundles, _, _, err := discoverBundles(sourceDir, opts.IncludeSubagents, opts.IncludeArchived, opts.IncludeScheduler)
	if err != nil {
		return nil, err
	}

	// Optional CWD filter (parent CWD also carries its child subagents).
	if len(opts.CWDs) > 0 {
		allowed := make(map[string]struct{}, len(opts.CWDs))
		for _, c := range opts.CWDs {
			allowed[normalizeCWD(c)] = struct{}{}
		}
		allowedParents := make(map[string]struct{})
		filtered := make([]discoveredBundle, 0, len(bundles))
		for _, b := range bundles {
			if !b.IsSubagent {
				if _, ok := allowed[normalizeCWD(b.Meta.CWD)]; ok {
					allowedParents[b.SourceID] = struct{}{}
					filtered = append(filtered, b)
				}
			} else {
				_, cwdOK := allowed[normalizeCWD(b.Meta.CWD)]
				_, parentOK := allowedParents[b.ParentSourceID]
				if cwdOK || parentOK {
					allowedParents[b.SourceID] = struct{}{}
					filtered = append(filtered, b)
				}
			}
		}
		bundles = filtered
	}

	var providerRows []model.ProviderModel
	_ = db.Find(&providerRows).Error
	providers := newProviderIndex(providerRows)

	existing := loadExistingImportState(db)
	projectCache := make(map[string]string)

	// Silence GORM slow-query formatting during bulk migration and temporarily
	// give SQLite a 64 MiB page cache so large imports avoid thrashing pages.
	writeDB := db.Session(&gorm.Session{Logger: logger.Discard})
	_ = writeDB.Exec("PRAGMA cache_size = -65536").Error
	defer func() {
		_ = writeDB.Exec("PRAGMA cache_size = -4096").Error
	}()

	result := &ImportResult{
		SourceDir: sourceDir,
		Errors:    []SessionError{},
	}

	type pendingWrite struct {
		bundle    discoveredBundle
		converted *convertedBundle
		exists    bool
	}
	var batch []pendingWrite
	batchEntries := 0

	flushBatch := func() {
		if len(batch) == 0 {
			return
		}
		err := writeDB.Transaction(func(tx *gorm.DB) error {
			for _, item := range batch {
				if err := persistConvertedTx(tx, item.converted, item.exists); err != nil {
					return err
				}
			}
			return nil
		})
		if err == nil {
			for _, item := range batch {
				existing[item.converted.Session.ID] = item.converted.Session.TimeUpdated
				if item.exists {
					result.Updated++
				} else {
					result.Imported++
				}
				result.EntriesWritten += len(item.converted.Entries)
				result.MediaSaved += item.converted.MediaSaved
			}
			batch = batch[:0]
			batchEntries = 0
			return
		}
		// Fallback to one transaction per session so a single bad bundle never
		// blocks healthy siblings.
		for _, item := range batch {
			if singleErr := persistConverted(writeDB, item.converted, item.exists); singleErr != nil {
				result.Failed++
				result.Errors = append(result.Errors, SessionError{
					SourceID: item.bundle.SourceID,
					Title:    item.bundle.Meta.Title,
					Error:    singleErr.Error(),
				})
				continue
			}
			existing[item.converted.Session.ID] = item.converted.Session.TimeUpdated
			if item.exists {
				result.Updated++
			} else {
				result.Imported++
			}
			result.EntriesWritten += len(item.converted.Entries)
			result.MediaSaved += item.converted.MediaSaved
		}
		batch = batch[:0]
		batchEntries = 0
	}

	total := len(bundles)
	for i, b := range bundles {
		if ctx != nil && ctx.Err() != nil {
			flushBatch()
			return result, ctx.Err()
		}
		if opts.OnProgress != nil {
			title := strings.TrimSpace(b.Meta.TitlePinned)
			if title == "" {
				title = strings.TrimSpace(b.Meta.Title)
			}
			opts.OnProgress(i+1, total, title)
		}

		targetID := DeterministicSessionID(b.SourceID)
		prevUpdated, exists := existing[targetID]
		if exists {
			switch mode {
			case ConflictSkip:
				result.Skipped++
				continue
			case ConflictUpdate:
				srcUpdated := parseTimeMillis(b.Meta.UpdatedAt, 0)
				if srcUpdated <= prevUpdated {
					result.Skipped++
					continue
				}
			case ConflictOverwrite:
				// Proceed to replace the existing session.
			}
		}

		dir := normalizeCWD(b.Meta.CWD)
		projectID, ok := projectCache[dir]
		if !ok {
			proj, pErr := project.Resolve(writeDB, dir)
			if pErr != nil {
				result.Failed++
				result.Errors = append(result.Errors, SessionError{
					SourceID: b.SourceID,
					Title:    b.Meta.Title,
					Error:    fmt.Sprintf("resolve project %q: %v", dir, pErr),
				})
				continue
			}
			projectID = proj.ID
			projectCache[dir] = projectID
		}

		converted, cErr := convertBundle(b, projectID, dir, providers, opts)
		if cErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, SessionError{
				SourceID: b.SourceID,
				Title:    b.Meta.Title,
				Error:    cErr.Error(),
			})
			continue
		}

		batch = append(batch, pendingWrite{bundle: b, converted: converted, exists: exists})
		batchEntries += len(converted.Entries)
		if len(batch) >= 20 || batchEntries >= 4000 {
			flushBatch()
		}
	}

	flushBatch()
	result.ProjectsResolved = len(projectCache)
	return result, nil
}

func persistConverted(db *gorm.DB, c *convertedBundle, replace bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		return persistConvertedTx(tx, c, replace)
	})
}

func persistConvertedTx(tx *gorm.DB, c *convertedBundle, replace bool) error {
	if replace {
		if err := tx.Where("session_id = ?", c.Session.ID).Delete(&model.SessionEntryModel{}).Error; err != nil {
			return fmt.Errorf("clear existing entries: %w", err)
		}
		if err := tx.Where("id = ?", c.Session.ID).Delete(&model.SessionModel{}).Error; err != nil {
			return fmt.Errorf("clear existing session: %w", err)
		}
	}
	if err := tx.Create(&c.Session).Error; err != nil {
		return fmt.Errorf("insert session %s: %w", c.Session.ID, err)
	}
	if len(c.Entries) == 0 {
		return nil
	}
	sqlTx, ok := tx.Statement.ConnPool.(interface {
		Prepare(query string) (*sql.Stmt, error)
	})
	if !ok {
		if err := tx.CreateInBatches(&c.Entries, 200).Error; err != nil {
			return fmt.Errorf("insert entries for %s: %w", c.Session.ID, err)
		}
		return nil
	}
	stmt, err := sqlTx.Prepare(`INSERT INTO session_entry (id, session_id, parent_id, seq, type, created, data) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare entry insert for %s: %w", c.Session.ID, err)
	}
	defer stmt.Close()
	for i := range c.Entries {
		e := &c.Entries[i]
		if _, err := stmt.Exec(e.ID, e.SessionID, e.ParentID, e.Seq, e.Type, e.Created, e.Data); err != nil {
			return fmt.Errorf("insert entry %s: %w", e.ID, err)
		}
	}
	return nil
}

func discoverBundles(
	root string,
	includeSubagents bool,
	includeArchived bool,
	includeScheduler bool,
) (bundles []discoveredBundle, schedulerSkipped int, archivedCount int, err error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("read coddy sessions dir: %w", err)
	}

	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(root, ent.Name())
		meta, ok := readSessionMeta(dir)
		if !ok {
			continue
		}
		sourceID := strings.TrimSpace(meta.ID)
		if sourceID == "" {
			sourceID = ent.Name()
		}
		if meta.SchedulerRun || strings.HasPrefix(ent.Name(), "sched_") {
			if !includeScheduler {
				schedulerSkipped++
				continue
			}
		}
		if meta.Archived {
			archivedCount++
			if !includeArchived {
				continue
			}
		}

		est := estimateMessages(dir, meta)
		bundles = append(bundles, discoveredBundle{
			Dir:           dir,
			SourceID:      sourceID,
			Meta:          meta,
			IsSubagent:    false,
			Depth:         0,
			EstimatedMsgs: est,
		})

		if includeSubagents {
			children := discoverChildBundles(dir, sourceID, meta.CWD, 1)
			bundles = append(bundles, children...)
		}
	}

	// Stable order: parents before children (by Depth ASC), then oldest to newest
	// so timestamps and parent relationships stay predictable.
	sort.SliceStable(bundles, func(i, j int) bool {
		if bundles[i].Depth != bundles[j].Depth {
			return bundles[i].Depth < bundles[j].Depth
		}
		return bundles[i].SourceID < bundles[j].SourceID
	})

	return bundles, schedulerSkipped, archivedCount, nil
}

func discoverChildBundles(parentDir, parentSourceID, fallbackCWD string, depth int) []discoveredBundle {
	if depth > maxSubagentDepth {
		return nil
	}
	subRoot := filepath.Join(parentDir, "subagents")
	entries, err := os.ReadDir(subRoot)
	if err != nil {
		return nil
	}
	var out []discoveredBundle
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(subRoot, ent.Name())
		meta, ok := readSessionMeta(dir)
		if !ok {
			continue
		}
		sourceID := strings.TrimSpace(meta.ID)
		if sourceID == "" {
			sourceID = ent.Name()
		}
		if strings.TrimSpace(meta.CWD) == "" {
			meta.CWD = fallbackCWD
		}
		parent := strings.TrimSpace(meta.ParentSessionID)
		if parent == "" {
			parent = parentSourceID
		}
		out = append(out, discoveredBundle{
			Dir:            dir,
			SourceID:       sourceID,
			ParentSourceID: parent,
			Meta:           meta,
			IsSubagent:     true,
			Depth:          depth,
			EstimatedMsgs:  estimateMessages(dir, meta),
		})
		out = append(out, discoverChildBundles(dir, sourceID, meta.CWD, depth+1)...)
	}
	return out
}

func readSessionMeta(dir string) (coddyMeta, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		return coddyMeta{}, false
	}
	var m coddyMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		return coddyMeta{}, false
	}
	return m, true
}

func estimateMessages(dir string, meta coddyMeta) int {
	if meta.MessageCount != nil && *meta.MessageCount >= 0 {
		return *meta.MessageCount
	}
	msgs, err := readMessagesFile(dir)
	if err != nil {
		return 0
	}
	return len(msgs)
}

func normalizeCWD(cwd string) string {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return defaultImportCWD
	}
	return filepath.Clean(trimmed)
}

func loadExistingImportState(db *gorm.DB) map[string]int64 {
	out := make(map[string]int64)
	if db == nil {
		return out
	}
	var rows []struct {
		ID          string `gorm:"column:id"`
		TimeUpdated int64  `gorm:"column:time_updated"`
	}
	if err := db.Model(&model.SessionModel{}).
		Select("id, time_updated").
		Where("id LIKE ?", "ses_coddy_%").
		Find(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ID] = r.TimeUpdated
	}
	return out
}
