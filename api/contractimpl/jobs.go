package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/workspace/jobs"
	"auth/model"
)

type jobNoticeState struct {
	inboxID  string
	consumed bool
}

type jobNoticeTracker struct {
	mu      sync.Mutex
	entries map[string]jobNoticeState
}

func newJobNoticeTracker() *jobNoticeTracker {
	return &jobNoticeTracker{entries: make(map[string]jobNoticeState)}
}

func (t *jobNoticeTracker) takeAlreadyConsumed(jobID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if st, ok := t.entries[jobID]; ok && st.consumed {
		delete(t.entries, jobID)
		return true
	}
	return false
}

func (t *jobNoticeTracker) recordPending(jobID, inboxID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if st, ok := t.entries[jobID]; ok && st.consumed {
		delete(t.entries, jobID)
		return false
	}
	t.entries[jobID] = jobNoticeState{inboxID: inboxID}
	return true
}

func (t *jobNoticeTracker) markConsumed(jobID string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if st, ok := t.entries[jobID]; ok && st.inboxID != "" {
		delete(t.entries, jobID)
		return st.inboxID
	}
	t.entries[jobID] = jobNoticeState{consumed: true}
	return ""
}

func (t *jobNoticeTracker) forget(jobID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, jobID)
}

func newJobManager(d Deps) *jobs.Manager {
	tracker := newJobNoticeTracker()
	// Capture a snapshot of Deps after PrepareDeps populated shared registries
	// (Runs, DB, Lifetime) so callbacks can publish SSE events and wake sessions.
	return jobs.NewManager(jobs.ManagerConfig{
		OnChange: func(snap jobs.JobSnapshot) {
			if !snap.Backgrounded {
				return
			}
			contract.PublishLocatedEvent("experimental.job.updated", snap.CWD, map[string]any{
				"info": jobShellOf(snap),
			})
			if snap.Status == jobs.StatusRunning {
				contract.PublishLocatedEvent("shell.created", snap.CWD, map[string]any{
					"info": shellInfoOfJob(snap),
				})
				return
			}
			shellStatus := "exited"
			if snap.Status == jobs.StatusCancelled {
				shellStatus = "killed"
			}
			contract.PublishLocatedEvent("shell.exited", snap.CWD, map[string]any{
				"id":     snap.ID,
				"status": shellStatus,
				"exit":   float64(snap.ExitCode),
			})
		},
		OnComplete: func(snap jobs.JobSnapshot, tail string) {
			d.notifyBackgroundJobCompleted(tracker, snap, tail)
		},
		OnConsumed: func(snap jobs.JobSnapshot) {
			if inboxID := tracker.markConsumed(snap.ID); inboxID != "" {
				d.cancelPendingJobNotice(snap.SessionID, inboxID)
			}
		},
		OnEvict: func(ev jobs.EvictedJob) {
			tracker.forget(ev.ID)
		},
	})
}

func (d Deps) notifyBackgroundJobCompleted(tracker *jobNoticeTracker, snap jobs.JobSnapshot, tail string) {
	if snap.SessionID == "" {
		return
	}
	if d.Lifetime != nil && d.Lifetime.Err() != nil {
		return
	}
	if tracker.takeAlreadyConsumed(snap.ID) {
		return
	}
	db, err := d.db()
	if err != nil {
		return
	}
	if err := requireSession(db, snap.SessionID); err != nil {
		return
	}

	duration := snap.EndedAt.Sub(snap.StartedAt).Round(100 * time.Millisecond)
	desc := fmt.Sprintf("Background job %s · %s (exit %d)", snap.ID, snap.Status, snap.ExitCode)
	text := formatJobCompletionNotice(snap, duration, tail)
	payload := contract.SessionInboxSyntheticPayload{
		Text:        text,
		Description: &desc,
		Metadata: map[string]contract.JSONValue{
			"source":   {Value: "job"},
			"jobID":    {Value: snap.ID},
			"status":   {Value: snap.Status},
			"exitCode": {Value: snap.ExitCode},
			"command":  {Value: snap.Command},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	var payloadMap map[string]any
	if err := json.Unmarshal(raw, &payloadMap); err != nil {
		return
	}

	inboxID := newMessageID()
	d.Runs.admissions.Lock()
	if reqErr := requireSession(db, snap.SessionID); reqErr != nil {
		d.Runs.admissions.Unlock()
		return
	}
	if tracker.takeAlreadyConsumed(snap.ID) {
		d.Runs.admissions.Unlock()
		return
	}
	err = inboxAdmit(db, snap.SessionID, inboxID, "synthetic", contract.SessionInboxDeliveryQueue, time.Now().UnixMilli(), payloadMap)
	if err == nil && !tracker.recordPending(snap.ID, inboxID) {
		// OnConsumed raced in while admitting; cancel the synthetic notice right away.
		_ = inboxSettle(db, snap.SessionID, inboxID, model.SessionInboxCancelled)
		d.Runs.admissions.Unlock()
		return
	}
	d.Runs.admissions.Unlock()
	if err != nil {
		log.Printf("admit background job completion notice for session %s job %s: %v", snap.SessionID, snap.ID, err)
		return
	}

	wakeCtx := d.Lifetime
	if wakeCtx == nil {
		wakeCtx = context.Background()
	}
	d.wakePrompts(wakeCtx, db, snap.SessionID)
}

func (d Deps) cancelPendingJobNotice(sessionID, inboxID string) {
	if sessionID == "" || inboxID == "" {
		return
	}
	if d.Lifetime != nil && d.Lifetime.Err() != nil {
		return
	}
	db, err := d.db()
	if err != nil {
		return
	}
	d.Runs.admissions.Lock()
	err = inboxSettle(db, sessionID, inboxID, model.SessionInboxCancelled)
	d.Runs.admissions.Unlock()
	if err != nil && !strings.Contains(err.Error(), errInboxItemGone.Error()) {
		log.Printf("cancel background job completion notice %s for session %s: %v", inboxID, sessionID, err)
	}
}

func formatJobCompletionNotice(snap jobs.JobSnapshot, duration time.Duration, tail string) string {
	var b strings.Builder
	b.WriteString("<system-notice>\n")
	fmt.Fprintf(&b, "Background shell job finished.\njob_id: %s\ncommand: %s\nstatus: %s\nexit_code: %d\nduration: %s\n",
		snap.ID, snap.Command, snap.Status, snap.ExitCode, duration)
	if strings.TrimSpace(tail) == "" {
		b.WriteString("output: (no output)\n")
	} else {
		b.WriteString("output:\n")
		b.WriteString(strings.TrimRight(tail, "\n"))
		b.WriteByte('\n')
	}
	b.WriteString("</system-notice>")
	return b.String()
}

func jobShellOf(snap jobs.JobSnapshot) contract.JobShell {
	title := strings.TrimSpace(strings.ReplaceAll(snap.Command, "\n", " "))
	if len(title) > 120 {
		title = title[:117] + "..."
	}
	var titlePtr *string
	if title != "" {
		titlePtr = &title
	}
	jt := contract.JobTime{
		Started: float64(snap.StartedAt.UnixMilli()),
	}
	if !snap.EndedAt.IsZero() {
		completed := float64(snap.EndedAt.UnixMilli())
		jt.Completed = &completed
	}
	return contract.JobShell{
		ID:        snap.ID,
		Kind:      string(contract.JobKindShell),
		SessionID: contract.SessionID(snap.SessionID),
		ShellID:   snap.ID,
		Command:   snap.Command,
		Status:    contract.JobStatus(snap.Status),
		Time:      jt,
		Title:     titlePtr,
	}
}

func shellInfoOfJob(snap jobs.JobSnapshot) contract.ShellInfo {
	status := "running"
	switch snap.Status {
	case jobs.StatusCancelled:
		status = "killed"
	case jobs.StatusCompleted, jobs.StatusError:
		status = "exited"
	}
	info := contract.ShellInfo{
		ID:      contract.ShellID(snap.ID),
		Command: snap.Command,
		Cwd:     snap.CWD,
		Shell:   snap.Shell,
		Status:  status,
		Time:    contract.ShellInfoTime{Started: float64(snap.StartedAt.UnixMilli())},
		Metadata: map[string]contract.JSONValue{
			"sessionID":  {Value: snap.SessionID},
			"jobID":      {Value: snap.ID},
			"background": {Value: true},
		},
	}
	if snap.PID > 0 {
		pid := int64(snap.PID)
		info.Pid = &pid
	}
	if !snap.EndedAt.IsZero() {
		completed := float64(snap.EndedAt.UnixMilli())
		info.Time.Completed = &completed
		exit := float64(snap.ExitCode)
		info.Exit = &exit
	}
	return info
}

func (d Deps) experimentalJobList(req *contract.ExperimentalJobListRequest) (any, error) {
	if d.Jobs == nil {
		return &contract.ExperimentalJobListResponse{
			Body: contract.ExperimentalJobListResponseBody{Data: []contract.JobInfo{}},
		}, nil
	}

	filter := jobs.ListFilter{
		Kind:   string(req.Kind),
		Status: string(req.Status),
	}
	if sid := string(req.SessionID); sid != "" {
		if strings.EqualFold(req.Descendants, "true") || req.Descendants == "1" {
			filter.SessionIDs = d.sessionTreeIDs(sid)
		} else {
			filter.SessionID = sid
		}
	}

	list := d.Jobs.List(filter)
	out := make([]contract.JobInfo, 0, len(list))
	for _, snap := range list {
		out = append(out, contract.JobInfo{Value: jobShellOf(snap)})
	}
	return &contract.ExperimentalJobListResponse{
		Body: contract.ExperimentalJobListResponseBody{Data: out},
	}, nil
}

func (d Deps) experimentalJobCancel(req *contract.ExperimentalJobCancelRequest) (any, error) {
	if d.Jobs == nil {
		return nil, humaNotFound("job not found")
	}
	snap, err := d.Jobs.Cancel(req.ID)
	if err != nil {
		if errors.Is(err, jobs.ErrNotFound) {
			if _, ok := d.Jobs.GetEvicted(req.ID); ok {
				return &contract.ExperimentalJobCancelResponse{}, nil
			}
			return nil, humaNotFound("job not found")
		}
		return nil, err
	}
	contract.PublishLocatedEvent("shell.deleted", snap.CWD, map[string]any{"id": snap.ID})
	return &contract.ExperimentalJobCancelResponse{}, nil
}

func (d Deps) sessionTreeIDs(rootID string) map[string]struct{} {
	seen := map[string]struct{}{rootID: {}}
	rdb, err := d.rdb()
	if err != nil || rdb == nil {
		return seen
	}
	collectDescendantSessionIDs(rdb, rootID, seen)
	return seen
}

func collectDescendantSessionIDs(db *gorm.DB, rootID string, seen map[string]struct{}) {
	queue := []string{rootID}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		var children []string
		if err := db.Model(&model.SessionModel{}).Where("parent_id = ?", curr).Pluck("id", &children).Error; err != nil {
			return
		}
		for _, childID := range children {
			if _, ok := seen[childID]; ok {
				continue
			}
			seen[childID] = struct{}{}
			queue = append(queue, childID)
		}
	}
}
