package contractimpl

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm/clause"

	"auth/api/contract"
	"auth/internal/workspace/terminal"
	"auth/model"
)

func newTerminalManager(d Deps) *terminal.Manager {
	return terminal.NewManager(terminal.ManagerConfig{
		DefaultShell: func() string {
			return agentConfig().Shell.Command
		},
		OnChange: func(snap terminal.Snapshot) {
			if snap.Status == terminal.StatusRunning {
				persistTerminalRestoreSnapshot(d, snap)
			}
			contract.PublishLocatedEvent("terminal.updated", snap.Directory, map[string]any{
				"info": terminalSessionDTO(snap),
			})
		},
	})
}

func persistTerminalRestoreSnapshot(d Deps, snap terminal.Snapshot) {
	db, err := d.db()
	if err != nil || db == nil || snap.ID == "" {
		return
	}
	cwd := snap.CurrentCWD
	if cwd == "" {
		cwd = snap.Directory
	}
	row := model.TerminalRestoreModel{
		ID:         snap.ID,
		Directory:  snap.Directory,
		CurrentCWD: cwd,
		Title:      snap.Title,
		Shell:      snap.ShellPath,
		Cols:       snap.Cols,
		Rows:       snap.Rows,
		UpdatedAt:  time.Now().UnixMilli(),
	}
	_ = db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}

func deleteTerminalRestoreSnapshot(d Deps, id string) {
	db, err := d.db()
	if err != nil || db == nil || id == "" {
		return
	}
	_ = db.Where("id = ?", id).Delete(&model.TerminalRestoreModel{}).Error
}

func terminalSessionDTO(snap terminal.Snapshot) contract.TerminalSession {
	t := contract.TerminalSessionTime{
		Created:    float64(snap.CreatedAt.UnixMilli()),
		LastActive: float64(snap.LastActive.UnixMilli()),
	}
	if !snap.EndedAt.IsZero() {
		ended := float64(snap.EndedAt.UnixMilli())
		t.Ended = &ended
	}
	return contract.TerminalSession{
		ID:         snap.ID,
		Directory:  snap.Directory,
		CurrentCWD: snap.CurrentCWD,
		Title:      snap.Title,
		Shell:      snap.Shell,
		ShellPath:  snap.ShellPath,
		Status:     contract.TerminalStatus(snap.Status),
		Cols:       snap.Cols,
		Rows:       snap.Rows,
		PID:        snap.PID,
		ExitCode:   snap.ExitCode,
		Time:       t,
	}
}

func (d Deps) terminalList(req *contract.TerminalListRequest) (any, error) {
	if d.Terminals == nil {
		return &contract.TerminalListResponse{
			Body: contract.TerminalListResponseBody{Data: []contract.TerminalSession{}},
		}, nil
	}
	dir := strings.TrimSpace(req.Directory)
	if dir != "" {
		resolved, err := d.resolve(dir)
		if err != nil {
			return nil, err
		}
		dir = resolved
	}
	list := d.Terminals.List(dir)
	out := make([]contract.TerminalSession, 0, len(list))
	for _, snap := range list {
		out = append(out, terminalSessionDTO(snap))
	}
	return &contract.TerminalListResponse{
		Body: contract.TerminalListResponseBody{Data: out},
	}, nil
}

func (d Deps) terminalCreate(ctx context.Context, req *contract.TerminalCreateRequest) (any, error) {
	if d.Terminals == nil {
		return nil, huma.Error503ServiceUnavailable("terminal manager unavailable")
	}
	dir, err := d.resolve(strings.TrimSpace(req.Body.Directory))
	if err != nil {
		return nil, err
	}
	root, err := d.fileRoot(dir)
	if err != nil {
		return nil, err
	}
	root.Close()

	cols := 0
	if req.Body.Cols != nil {
		cols = *req.Body.Cols
	}
	rows := 0
	if req.Body.Rows != nil {
		rows = *req.Body.Rows
	}
	sess, err := d.Terminals.Create(ctx, terminal.CreateParams{
		Directory: dir,
		Title:     derefString(req.Body.Title),
		Shell:     derefString(req.Body.Shell),
		Cols:      cols,
		Rows:      rows,
	})
	if err != nil {
		if errors.Is(err, terminal.ErrCapacityExceeded) {
			return nil, huma.Error409Conflict(err.Error())
		}
		return nil, humaBadRequest(err.Error())
	}
	return &contract.TerminalCreateResponse{
		Body: contract.TerminalCreateResponseBody{Data: terminalSessionDTO(sess.Snapshot())},
	}, nil
}

func (d Deps) terminalUpdate(req *contract.TerminalUpdateRequest) (any, error) {
	if d.Terminals == nil {
		return nil, humaNotFound("terminal not found")
	}
	title := strings.TrimSpace(req.Body.Title)
	if title == "" {
		return nil, humaBadRequest("title is required")
	}
	snap, err := d.Terminals.Rename(req.ID, title)
	if err != nil {
		if errors.Is(err, terminal.ErrNotFound) {
			return nil, humaNotFound("terminal not found")
		}
		return nil, err
	}
	return &contract.TerminalUpdateResponse{
		Body: contract.TerminalUpdateResponseBody{Data: terminalSessionDTO(snap)},
	}, nil
}

func (d Deps) terminalDelete(req *contract.TerminalDeleteRequest) (any, error) {
	deleteTerminalRestoreSnapshot(d, req.ID)
	if d.Terminals == nil {
		return &contract.TerminalDeleteResponse{}, nil
	}
	if _, err := d.Terminals.Delete(req.ID); err != nil {
		if errors.Is(err, terminal.ErrNotFound) {
			return &contract.TerminalDeleteResponse{}, nil
		}
		return nil, err
	}
	return &contract.TerminalDeleteResponse{}, nil
}

func (d Deps) terminalRestoreList(ctx context.Context, req *contract.TerminalRestoreListRequest) (any, error) {
	db, err := d.db()
	if err != nil || db == nil {
		return &contract.TerminalRestoreListResponse{ //nolint:nilerr // degrade cleanly when DB is unavailable in tests
			Body: contract.TerminalRestoreListResponseBody{Data: []contract.TerminalRestoreEntry{}},
		}, nil
	}
	q := db.WithContext(ctx).Model(&model.TerminalRestoreModel{}).Order("updated_at ASC")
	if dir := strings.TrimSpace(req.Directory); dir != "" {
		resolved, rErr := d.resolve(dir)
		if rErr != nil {
			return nil, rErr
		}
		q = q.Where("directory = ?", resolved)
	}
	var rows []model.TerminalRestoreModel
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	// Exclude terminals that are currently live in memory.
	live := map[string]bool{}
	if d.Terminals != nil {
		for _, snap := range d.Terminals.List("") {
			if snap.Status == terminal.StatusRunning || snap.Status == terminal.StatusStarting {
				live[snap.ID] = true
			}
		}
	}
	out := make([]contract.TerminalRestoreEntry, 0, len(rows))
	for _, r := range rows {
		if live[r.ID] {
			continue
		}
		out = append(out, contract.TerminalRestoreEntry{
			ID:         r.ID,
			Directory:  r.Directory,
			CurrentCWD: r.CurrentCWD,
			Title:      r.Title,
			Shell:      r.Shell,
			Cols:       r.Cols,
			Rows:       r.Rows,
			UpdatedAt:  float64(r.UpdatedAt),
		})
	}
	return &contract.TerminalRestoreListResponse{
		Body: contract.TerminalRestoreListResponseBody{Data: out},
	}, nil
}

func (d Deps) terminalRestoreApply(ctx context.Context, req *contract.TerminalRestoreApplyRequest) (any, error) {
	if d.Terminals == nil {
		return nil, huma.Error503ServiceUnavailable("terminal manager unavailable")
	}
	db, err := d.db()
	if err != nil || db == nil {
		return &contract.TerminalRestoreApplyResponse{ //nolint:nilerr // degrade cleanly when DB is unavailable in tests
			Body: contract.TerminalRestoreApplyResponseBody{Data: []contract.TerminalSession{}},
		}, nil
	}
	q := db.WithContext(ctx).Model(&model.TerminalRestoreModel{}).Order("updated_at ASC")
	if dir := strings.TrimSpace(req.Body.Directory); dir != "" {
		resolved, rErr := d.resolve(dir)
		if rErr != nil {
			return nil, rErr
		}
		q = q.Where("directory = ?", resolved)
	}
	var rows []model.TerminalRestoreModel
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}

	live := map[string]bool{}
	for _, snap := range d.Terminals.List("") {
		if snap.Status == terminal.StatusRunning || snap.Status == terminal.StatusStarting {
			live[snap.ID] = true
		}
	}

	restored := make([]contract.TerminalSession, 0, len(rows))
	for _, r := range rows {
		if live[r.ID] {
			continue
		}
		deleteTerminalRestoreSnapshot(d, r.ID)
		targetDir := r.CurrentCWD
		if info, statErr := os.Stat(targetDir); statErr != nil || !info.IsDir() {
			targetDir = r.Directory
		}
		if info, statErr := os.Stat(targetDir); statErr != nil || !info.IsDir() {
			continue
		}
		sess, cErr := d.Terminals.Create(ctx, terminal.CreateParams{
			Directory: targetDir,
			Title:     r.Title,
			Shell:     r.Shell,
			Cols:      r.Cols,
			Rows:      r.Rows,
		})
		if cErr != nil {
			continue
		}
		restored = append(restored, terminalSessionDTO(sess.Snapshot()))
	}
	return &contract.TerminalRestoreApplyResponse{
		Body: contract.TerminalRestoreApplyResponseBody{Data: restored},
	}, nil
}

func (d Deps) terminalRestoreClear(ctx context.Context, req *contract.TerminalRestoreClearRequest) (any, error) {
	db, err := d.db()
	if err != nil || db == nil {
		return &contract.TerminalRestoreClearResponse{}, nil //nolint:nilerr // degrade cleanly when DB is unavailable in tests
	}
	q := db.WithContext(ctx).Model(&model.TerminalRestoreModel{})
	if dir := strings.TrimSpace(req.Directory); dir != "" {
		resolved, rErr := d.resolve(dir)
		if rErr != nil {
			return nil, rErr
		}
		q = q.Where("directory = ?", resolved)
	}
	_ = q.Delete(&model.TerminalRestoreModel{}).Error
	return &contract.TerminalRestoreClearResponse{}, nil
}
