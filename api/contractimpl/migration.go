package contractimpl

import (
	"context"
	"net/http"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/migration/coddyimport"
	"auth/internal/migration/opencodeimport"
)

var (
	migrationMu          sync.Mutex
	migrationJob         = contract.MigrationCoddyJob{Status: "idle"}
	opencodeMigrationJob = contract.MigrationOpenCodeJob{Status: "idle"}
)

func boolOrDefault(ptr *bool, def bool) bool {
	if ptr == nil {
		return def
	}
	return *ptr
}

func snapshotMigrationJob() contract.MigrationCoddyJob {
	migrationMu.Lock()
	defer migrationMu.Unlock()
	cp := migrationJob
	if migrationJob.Result != nil {
		res := *migrationJob.Result
		cp.Result = &res
	}
	return cp
}

func (d Deps) migrationCoddyStatus() (*contract.MigrationCoddyJobResponse, error) {
	return &contract.MigrationCoddyJobResponse{Body: snapshotMigrationJob()}, nil
}

func (d Deps) migrationCoddyScan(req *contract.MigrationCoddyScanRequest) (*contract.MigrationCoddyScanResponse, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	res, err := coddyimport.Scan(db, coddyimport.ScanOptions{
		SourceDir:        req.Body.SourceDir,
		IncludeSubagents: boolOrDefault(req.Body.IncludeSubagents, true),
		IncludeArchived:  boolOrDefault(req.Body.IncludeArchived, true),
		IncludeScheduler: boolOrDefault(req.Body.IncludeScheduler, false),
	})
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, err.Error())
	}

	candidates := make([]contract.MigrationCoddyCandidate, 0, len(res.Candidates))
	for _, c := range res.Candidates {
		candidates = append(candidates, contract.MigrationCoddyCandidate{
			Path:         c.Path,
			SessionCount: c.SessionCount,
		})
	}
	projects := make([]contract.MigrationCoddyProject, 0, len(res.Projects))
	for _, p := range res.Projects {
		projects = append(projects, contract.MigrationCoddyProject{
			CWD:             p.CWD,
			SessionCount:    p.SessionCount,
			SubagentCount:   p.SubagentCount,
			AlreadyImported: p.AlreadyImported,
			Updatable:       p.Updatable,
			MessageCount:    p.MessageCount,
		})
	}
	sourceModels := res.SourceModels
	if sourceModels == nil {
		sourceModels = []string{}
	}

	return &contract.MigrationCoddyScanResponse{
		Body: contract.MigrationCoddyScanResult{
			SourceDir:        res.SourceDir,
			Candidates:       candidates,
			TotalSessions:    res.TotalSessions,
			SubagentSessions: res.SubagentSessions,
			ArchivedSessions: res.ArchivedSessions,
			SchedulerSkipped: res.SchedulerSkipped,
			AlreadyImported:  res.AlreadyImported,
			Updatable:        res.Updatable,
			TotalMessages:    res.TotalMessages,
			Projects:         projects,
			SourceModels:     sourceModels,
		},
	}, nil
}

func (d Deps) migrationCoddyRun(req *contract.MigrationCoddyRunRequest) (*contract.MigrationCoddyJobResponse, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	mode := coddyimport.ConflictMode(req.Body.Mode)
	if mode == "" {
		mode = coddyimport.ConflictSkip
	}

	migrationMu.Lock()
	if migrationJob.Status == "running" {
		snap := migrationJob
		migrationMu.Unlock()
		return &contract.MigrationCoddyJobResponse{Body: snap}, nil
	}
	if opencodeMigrationJob.Status == "running" {
		migrationMu.Unlock()
		return nil, huma.NewError(http.StatusConflict, "another migration job is currently running")
	}
	migrationJob = contract.MigrationCoddyJob{
		Status:    "running",
		SourceDir: req.Body.SourceDir,
	}
	snap := migrationJob
	migrationMu.Unlock()

	runCtx := d.Lifetime
	if runCtx == nil {
		runCtx = context.Background()
	}

	opts := coddyimport.ImportOptions{
		SourceDir:        req.Body.SourceDir,
		CWDs:             append([]string(nil), req.Body.CWDs...),
		IncludeSubagents: boolOrDefault(req.Body.IncludeSubagents, true),
		IncludeArchived:  boolOrDefault(req.Body.IncludeArchived, true),
		IncludeScheduler: boolOrDefault(req.Body.IncludeScheduler, false),
		Mode:             mode,
		ModelMap:         req.Body.ModelMap,
		SaveMedia:        StoreMedia,
		OnProgress: func(done, total int, title string) {
			migrationMu.Lock()
			migrationJob.Done = done
			migrationJob.Total = total
			migrationJob.CurrentTitle = title
			migrationMu.Unlock()
		},
	}

	go func() {
		res, runErr := coddyimport.Import(runCtx, db, opts)
		migrationMu.Lock()
		defer migrationMu.Unlock()
		if runErr != nil {
			migrationJob.Status = "failed"
			migrationJob.Error = runErr.Error()
			return
		}
		errs := make([]contract.MigrationCoddyError, 0, len(res.Errors))
		for _, e := range res.Errors {
			errs = append(errs, contract.MigrationCoddyError{
				SourceID: e.SourceID,
				Title:    e.Title,
				Error:    e.Error,
			})
		}
		migrationJob.Status = "completed"
		migrationJob.Done = migrationJob.Total
		migrationJob.CurrentTitle = ""
		migrationJob.Result = &contract.MigrationCoddyRunResult{
			SourceDir:        res.SourceDir,
			Imported:         res.Imported,
			Updated:          res.Updated,
			Skipped:          res.Skipped,
			Failed:           res.Failed,
			EntriesWritten:   res.EntriesWritten,
			MediaSaved:       res.MediaSaved,
			ProjectsResolved: res.ProjectsResolved,
			Errors:           errs,
		}
		if d.Search != nil && (res.Imported > 0 || res.Updated > 0 || res.EntriesWritten > 0) {
			d.Search.NotifyEntryAppended()
		}
	}()

	return &contract.MigrationCoddyJobResponse{Body: snap}, nil
}

func snapshotOpenCodeMigrationJob() contract.MigrationOpenCodeJob {
	migrationMu.Lock()
	defer migrationMu.Unlock()
	cp := opencodeMigrationJob
	if opencodeMigrationJob.Result != nil {
		res := *opencodeMigrationJob.Result
		cp.Result = &res
	}
	return cp
}

func (d Deps) migrationOpenCodeStatus() (*contract.MigrationOpenCodeJobResponse, error) {
	return &contract.MigrationOpenCodeJobResponse{Body: snapshotOpenCodeMigrationJob()}, nil
}

func (d Deps) migrationOpenCodeScan(req *contract.MigrationOpenCodeScanRequest) (*contract.MigrationOpenCodeScanResponse, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	res, err := opencodeimport.Scan(db, opencodeimport.ScanOptions{
		SourcePath:       req.Body.SourcePath,
		IncludeSubagents: boolOrDefault(req.Body.IncludeSubagents, true),
		IncludeArchived:  boolOrDefault(req.Body.IncludeArchived, true),
	})
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, err.Error())
	}

	candidates := make([]contract.MigrationOpenCodeCandidate, 0, len(res.Candidates))
	for _, c := range res.Candidates {
		candidates = append(candidates, contract.MigrationOpenCodeCandidate{
			Path:         c.Path,
			SessionCount: c.SessionCount,
		})
	}
	projects := make([]contract.MigrationOpenCodeProject, 0, len(res.Projects))
	for _, p := range res.Projects {
		projects = append(projects, contract.MigrationOpenCodeProject{
			CWD:             p.CWD,
			SessionCount:    p.SessionCount,
			SubagentCount:   p.SubagentCount,
			AlreadyImported: p.AlreadyImported,
			Updatable:       p.Updatable,
			MessageCount:    p.MessageCount,
		})
	}
	sourceModels := res.SourceModels
	if sourceModels == nil {
		sourceModels = []string{}
	}

	return &contract.MigrationOpenCodeScanResponse{
		Body: contract.MigrationOpenCodeScanResult{
			SourcePath:       res.SourcePath,
			Candidates:       candidates,
			TotalSessions:    res.TotalSessions,
			SubagentSessions: res.SubagentSessions,
			ArchivedSessions: res.ArchivedSessions,
			AlreadyImported:  res.AlreadyImported,
			Updatable:        res.Updatable,
			TotalMessages:    res.TotalMessages,
			Projects:         projects,
			SourceModels:     sourceModels,
		},
	}, nil
}

func (d Deps) migrationOpenCodeRun(req *contract.MigrationOpenCodeRunRequest) (*contract.MigrationOpenCodeJobResponse, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	mode := opencodeimport.ConflictMode(req.Body.Mode)
	if mode == "" {
		mode = opencodeimport.ConflictSkip
	}

	migrationMu.Lock()
	if opencodeMigrationJob.Status == "running" {
		snap := opencodeMigrationJob
		migrationMu.Unlock()
		return &contract.MigrationOpenCodeJobResponse{Body: snap}, nil
	}
	if migrationJob.Status == "running" {
		migrationMu.Unlock()
		return nil, huma.NewError(http.StatusConflict, "another migration job is currently running")
	}
	opencodeMigrationJob = contract.MigrationOpenCodeJob{
		Status:     "running",
		SourcePath: req.Body.SourcePath,
	}
	snap := opencodeMigrationJob
	migrationMu.Unlock()

	runCtx := d.Lifetime
	if runCtx == nil {
		runCtx = context.Background()
	}

	opts := opencodeimport.ImportOptions{
		SourcePath:       req.Body.SourcePath,
		CWDs:             append([]string(nil), req.Body.CWDs...),
		IncludeSubagents: boolOrDefault(req.Body.IncludeSubagents, true),
		IncludeArchived:  boolOrDefault(req.Body.IncludeArchived, true),
		Mode:             mode,
		ModelMap:         req.Body.ModelMap,
		SaveMedia:        StoreMedia,
		OnProgress: func(done, total int, title string) {
			migrationMu.Lock()
			opencodeMigrationJob.Done = done
			opencodeMigrationJob.Total = total
			opencodeMigrationJob.CurrentTitle = title
			migrationMu.Unlock()
		},
	}

	go func() {
		res, runErr := opencodeimport.Import(runCtx, db, opts)
		migrationMu.Lock()
		defer migrationMu.Unlock()
		if runErr != nil {
			opencodeMigrationJob.Status = "failed"
			opencodeMigrationJob.Error = runErr.Error()
			return
		}
		errs := make([]contract.MigrationOpenCodeError, 0, len(res.Errors))
		for _, e := range res.Errors {
			errs = append(errs, contract.MigrationOpenCodeError{
				SourceID: e.SourceID,
				Title:    e.Title,
				Error:    e.Error,
			})
		}
		opencodeMigrationJob.Status = "completed"
		opencodeMigrationJob.Done = opencodeMigrationJob.Total
		opencodeMigrationJob.CurrentTitle = ""
		opencodeMigrationJob.Result = &contract.MigrationOpenCodeRunResult{
			SourcePath:       res.SourcePath,
			Imported:         res.Imported,
			Updated:          res.Updated,
			Skipped:          res.Skipped,
			Failed:           res.Failed,
			EntriesWritten:   res.EntriesWritten,
			MediaSaved:       res.MediaSaved,
			ProjectsResolved: res.ProjectsResolved,
			Errors:           errs,
		}
		if d.Search != nil && (res.Imported > 0 || res.Updated > 0 || res.EntriesWritten > 0) {
			d.Search.NotifyEntryAppended()
		}
	}()

	return &contract.MigrationOpenCodeJobResponse{Body: snap}, nil
}
