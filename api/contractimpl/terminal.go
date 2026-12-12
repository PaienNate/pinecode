package contractimpl

import (
	"context"
	"errors"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/terminal"
)

func newTerminalManager() *terminal.Manager {
	return terminal.NewManager(terminal.ManagerConfig{
		DefaultShell: func() string {
			return agentConfig().Shell.Command
		},
		OnChange: func(snap terminal.Snapshot) {
			contract.PublishLocatedEvent("terminal.updated", snap.Directory, map[string]any{
				"info": terminalSessionDTO(snap),
			})
		},
	})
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
		ID:        snap.ID,
		Directory: snap.Directory,
		Title:     snap.Title,
		Shell:     snap.Shell,
		ShellPath: snap.ShellPath,
		Status:    contract.TerminalStatus(snap.Status),
		Cols:      snap.Cols,
		Rows:      snap.Rows,
		PID:       snap.PID,
		ExitCode:  snap.ExitCode,
		Time:      t,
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
