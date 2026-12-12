package contractimpl

import (
	"context"
	"strings"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/core/goal"
	"auth/model"
)

// The execution gate stays held until the worker finishes writing its final
// events and entries, even after the provider has acknowledged cancellation.
func (d Deps) sessionWait(ctx context.Context, req *contract.ExperimentalSessionWaitRequest) (*contract.ExperimentalSessionWaitResponse, error) {
	id := string(req.SessionID)
	db, err := d.rdb()
	if err != nil {
		return nil, err
	}
	if _, err := d.sessionAt(db.WithContext(ctx), id); err != nil {
		return nil, err
	}
	if err := d.Runs.acquire(ctx, id); err != nil {
		return nil, err
	}
	d.Runs.release(id)
	return &contract.ExperimentalSessionWaitResponse{}, nil
}

// sessionInterrupt stops the session's running turn.
//
// This is the operation the composer calls when the reader presses Stop: the
// send button turns into a stop button while a turn runs, and pressing it has
// to end the turn rather than let it run to completion. The turn is reachable
// because prompt registers its agent for exactly as long as it runs.
//
// An interrupt that finds nothing running reports `interrupted: false` instead
// of failing. A repeated Stop, or a Stop that races the turn's own end, is a
// reader clicking a button that is already doing what it asks — an error toast
// would be a lie, and the composer uses the false to know it must not take the
// reader's prompt back.
func (d Deps) sessionInterrupt(_ context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionInterruptRequest)
	if !ok {
		return nil, humaBadRequest("invalid interrupt request")
	}

	sessionID := string(req.SessionID)
	resume := strings.TrimSpace(req.Resume) == "true"

	// A Stop never consumes pending rows. An explicit resume may deliver steers,
	// but queued next-turn work waits for a new admission.
	interrupted := d.Runs.interrupt(sessionID, resume)
	if !interrupted {
		interrupted = abortACPDetachedTurn(sessionID)
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}
	// Cascade stop across any active descendant subagent sessions so stopping a
	// parent turn does not leave orphaned workers consuming tokens or tools.
	if d.stopDescendantSessions(db, sessionID) {
		interrupted = true
	}
	if _, err := d.goalAction(db, sessionID, goal.Command{Action: "interrupt"}, "Interrupted by user"); err != nil {
		return nil, err
	}
	return &contract.SessionInterruptResponse2{
		Body: contract.SessionInterruptResponse{Interrupted: interrupted},
	}, nil
}

func (d Deps) stopDescendantSessions(db *gorm.DB, rootID string) bool {
	if db == nil || rootID == "" {
		return false
	}
	visited := map[string]bool{rootID: true}
	queue := []string{rootID}
	anyStopped := false

	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		var children []model.SessionModel
		if err := db.Select("id").Where("parent_id = ?", parent).Find(&children).Error; err != nil {
			continue
		}
		for _, child := range children {
			if visited[child.ID] {
				continue
			}
			visited[child.ID] = true
			queue = append(queue, child.ID)
			if d.Runs.interrupt(child.ID, false) || abortACPDetachedTurn(child.ID) {
				anyStopped = true
			}
			permissions.CancelSession(child.ID)
			forms.CancelSession(child.ID)
			if d.Jobs != nil {
				d.Jobs.CancelSession(child.ID)
			}
		}
	}
	return anyStopped
}
