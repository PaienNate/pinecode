package contractimpl

import (
	"context"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/core/goal"
	"auth/model"
	"auth/service/session"
)

// stopAbandonGrace is how long a Stop waits for the turn's own goroutine to
// settle before the session is closed on its behalf. A stream stops in
// milliseconds; a tool that reached a wait cancellation cannot reach — a mutex,
// a pipe read — does not stop at all, and its deferred end and release never
// run. Without closing the turn from outside, the session stays busy for good
// and every later prompt queues behind a turn nobody can stop.
const stopAbandonGrace = 8 * time.Second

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
	// A repeated Stop finds the turn already marked, but the mark alone cannot
	// end a turn whose tool is blocked on something cancellation cannot reach.
	// Arming the watchdog on every Stop is what lets the second click finish the
	// job the first one started.
	if d.Runs.active(sessionID) != nil {
		d.abandonIfUnsettled(sessionID)
	}
	return &contract.SessionInterruptResponse2{
		Body: contract.SessionInterruptResponse{Interrupted: interrupted},
	}, nil
}

// abandonIfUnsettled arms a one-shot watchdog after a Stop: a turn that is
// still published once the grace is over is closed the way finishEarly closes
// an interrupted turn, and the session's gate is freed for the next prompt.
func (d Deps) abandonIfUnsettled(sessionID string) {
	stopped := d.Runs.active(sessionID)
	if stopped == nil {
		return
	}
	time.AfterFunc(stopAbandonGrace, func() {
		// A later turn may have replaced the stopped one; its own Stop arms its
		// own watchdog, so this timer is no longer about it.
		if d.Runs.active(sessionID) != stopped {
			return
		}
		run := d.Runs.abandonTurn(sessionID)
		if run == nil {
			return
		}
		log.Printf("session %s: turn started at %s did not settle within %s of Stop; closing it and releasing the session",
			sessionID, run.started.Format(time.RFC3339), stopAbandonGrace)
		db, err := d.db()
		if err != nil {
			return
		}
		closeInterruptedTurn(db, sessionID)
	})
}

// closeInterruptedTurn writes the closing record and event finishEarly writes
// for an interrupted turn, so a reload and a live reader see the same end.
func closeInterruptedTurn(db *gorm.DB, sessionID string) {
	idleID := newMessageID()
	now := time.Now().UnixMilli()
	_ = session.Append(db, sessionID, session.Entry{
		ID:      idleID,
		Type:    "idle",
		Data:    idleMarkerData("interrupted", ""),
		Created: now,
	})
	_ = db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(map[string]any{
		"time_idle": now,
		"outcome":   "interrupted",
	}).Error
	contract.PublishEvent(map[string]any{
		"type":    "session.execution.interrupted",
		"id":      "evt_" + strings.TrimPrefix(idleID, "msg_"),
		"created": now,
		"data":    map[string]any{"sessionID": sessionID, "reason": "user"},
	})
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
