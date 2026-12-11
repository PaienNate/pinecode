package opencodeimport

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"auth/model"
	"auth/service/project"
)

// Scan inspects an OpenCode SQLite database without writing anything.
func Scan(db *gorm.DB, opts ScanOptions) (*ScanResult, error) {
	candidates := DefaultCandidates()
	sourcePath := strings.TrimSpace(opts.SourcePath)
	if sourcePath == "" && len(candidates) > 0 {
		sourcePath = candidates[0].Path
	}

	res := &ScanResult{
		SourcePath:   sourcePath,
		Candidates:   candidates,
		Projects:     []ProjectSummary{},
		SourceModels: []string{},
	}
	if sourcePath == "" {
		return res, nil
	}

	resolvedPath, err := ResolveSourceDBPath(sourcePath)
	if err != nil {
		return nil, err
	}
	res.SourcePath = resolvedPath

	srcDB, err := openSourceDB(resolvedPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = srcDB.Close() }()

	sessions, archivedCount, err := discoverSessions(srcDB, opts.IncludeSubagents, opts.IncludeArchived)
	if err != nil {
		return nil, err
	}
	existing := loadExistingImportState(db)

	projMap := make(map[string]*ProjectSummary)
	modelSet := make(map[string]struct{})
	res.ArchivedSessions = archivedCount

	for _, s := range sessions {
		groupDir, _ := resolveSessionDirs(s)
		ps, ok := projMap[groupDir]
		if !ok {
			ps = &ProjectSummary{CWD: groupDir}
			projMap[groupDir] = ps
		}

		if s.IsSubagent {
			res.SubagentSessions++
			ps.SubagentCount++
		} else {
			res.TotalSessions++
			ps.SessionCount++
		}
		res.TotalMessages += s.MessageCount
		ps.MessageCount += s.MessageCount

		if sel := formatModelSelector(parseSessionModelRef(s.ModelRaw)); sel != "" {
			modelSet[sel] = struct{}{}
		}

		targetID := DeterministicSessionID(s.ID)
		if prevUpdated, exists := existing[targetID]; exists {
			res.AlreadyImported++
			ps.AlreadyImported++
			if s.TimeUpdated > prevUpdated {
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

// Import migrates matching OpenCode sessions into PineCode's SQLite DB.
func Import(ctx context.Context, db *gorm.DB, opts ImportOptions) (*ImportResult, error) {
	if db == nil {
		return nil, errors.New("opencodeimport: database is required")
	}
	sourcePath := strings.TrimSpace(opts.SourcePath)
	if sourcePath == "" {
		return nil, errors.New("opencodeimport: sourcePath is required")
	}
	resolvedPath, err := ResolveSourceDBPath(sourcePath)
	if err != nil {
		return nil, err
	}

	mode := opts.Mode
	if mode == "" {
		mode = ConflictSkip
	}

	srcDB, err := openSourceDB(resolvedPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = srcDB.Close() }()

	sessions, _, err := discoverSessions(srcDB, opts.IncludeSubagents, opts.IncludeArchived)
	if err != nil {
		return nil, err
	}

	// Optional CWD filter (selecting a parent's project also includes its child subagents).
	if len(opts.CWDs) > 0 {
		allowed := make(map[string]struct{}, len(opts.CWDs))
		for _, c := range opts.CWDs {
			allowed[normalizeCWDKey(c)] = struct{}{}
		}
		allowedParents := make(map[string]struct{})
		filtered := make([]ocSession, 0, len(sessions))
		for _, s := range sessions {
			groupDir, _ := resolveSessionDirs(s)
			key := normalizeCWDKey(groupDir)
			if !s.IsSubagent {
				if _, ok := allowed[key]; ok {
					allowedParents[s.ID] = struct{}{}
					filtered = append(filtered, s)
				}
			} else {
				_, cwdOK := allowed[key]
				_, parentOK := allowedParents[s.ParentID]
				if cwdOK || parentOK {
					allowedParents[s.ID] = struct{}{}
					filtered = append(filtered, s)
				}
			}
		}
		sessions = filtered
	}

	var providerRows []model.ProviderModel
	_ = db.Find(&providerRows).Error
	providers := newProviderIndex(providerRows)

	existing := loadExistingImportState(db)
	projectCache := make(map[string]string)

	writeDB := db.Session(&gorm.Session{Logger: logger.Discard})
	_ = writeDB.Exec("PRAGMA cache_size = -65536").Error
	defer func() {
		_ = writeDB.Exec("PRAGMA cache_size = -4096").Error
	}()

	result := &ImportResult{
		SourcePath: resolvedPath,
		Errors:     []SessionError{},
	}

	type pendingWrite struct {
		src       ocSession
		converted *convertedSession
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

		// Fallback to one transaction per session so a single bad session never
		// blocks healthy siblings.
		for _, item := range batch {
			if singleErr := persistConverted(writeDB, item.converted, item.exists); singleErr != nil {
				result.Failed++
				result.Errors = append(result.Errors, SessionError{
					SourceID: item.src.ID,
					Title:    item.src.Title,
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

	total := len(sessions)
	for i, s := range sessions {
		if ctx != nil && ctx.Err() != nil {
			flushBatch()
			return result, ctx.Err()
		}
		if opts.OnProgress != nil {
			opts.OnProgress(i+1, total, strings.TrimSpace(s.Title))
		}

		targetID := DeterministicSessionID(s.ID)
		prevUpdated, exists := existing[targetID]
		if exists {
			switch mode {
			case ConflictSkip:
				result.Skipped++
				continue
			case ConflictUpdate:
				if s.TimeUpdated <= prevUpdated {
					result.Skipped++
					continue
				}
			case ConflictOverwrite:
				// Proceed to replace existing session.
			}
		}

		groupDir, sessionDir := resolveSessionDirs(s)
		projectID, ok := projectCache[groupDir]
		if !ok {
			proj, pErr := project.Resolve(writeDB, groupDir)
			if pErr != nil {
				result.Failed++
				result.Errors = append(result.Errors, SessionError{
					SourceID: s.ID,
					Title:    s.Title,
					Error:    fmt.Sprintf("resolve project %q: %v", groupDir, pErr),
				})
				continue
			}
			projectID = proj.ID
			projectCache[groupDir] = projectID
		}

		var msgs []ocMessageRow
		var mErr error
		if s.Schema == schemaV2 {
			msgs, mErr = loadSessionMessagesV2(srcDB, s.ID)
		} else {
			msgs, mErr = loadSessionMessagesV1(srcDB, s.ID)
		}
		if mErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, SessionError{
				SourceID: s.ID,
				Title:    s.Title,
				Error:    mErr.Error(),
			})
			continue
		}

		converted, cErr := convertSession(s, msgs, projectID, sessionDir, providers, opts)
		if cErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, SessionError{
				SourceID: s.ID,
				Title:    s.Title,
				Error:    cErr.Error(),
			})
			continue
		}

		batch = append(batch, pendingWrite{src: s, converted: converted, exists: exists})
		batchEntries += len(converted.Entries)
		if len(batch) >= 20 || batchEntries >= 4000 {
			flushBatch()
		}
	}

	flushBatch()
	result.ProjectsResolved = len(projectCache)
	return result, nil
}

func persistConverted(db *gorm.DB, c *convertedSession, replace bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		return persistConvertedTx(tx, c, replace)
	})
}

func persistConvertedTx(tx *gorm.DB, c *convertedSession, replace bool) error {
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
	defer func() { _ = stmt.Close() }()
	for i := range c.Entries {
		e := &c.Entries[i]
		if _, err := stmt.Exec(e.ID, e.SessionID, e.ParentID, e.Seq, e.Type, e.Created, e.Data); err != nil {
			return fmt.Errorf("insert entry %s: %w", e.ID, err)
		}
	}
	return nil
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
		Where("id LIKE ?", "ses_opencode_%").
		Find(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ID] = r.TimeUpdated
	}
	return out
}
