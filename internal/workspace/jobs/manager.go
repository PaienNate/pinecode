package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"auth/internal/host/platform"
)

// Job lifecycle statuses matching api/contract.JobStatus values.
const (
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusError     = "error"
	StatusCancelled = "cancelled"

	KindShell = "shell"

	DefaultForegroundWait      = 60 * time.Second
	DefaultMaxJobsPerSession   = 8
	DefaultMaxTotalJobs        = 32
	DefaultTerminateGrace      = 2 * time.Second
	DefaultConsumedRetention   = 30 * time.Second
	DefaultUnconsumedRetention = 5 * time.Minute
	DefaultEvictedHistoryLimit = 64
	DefaultSweepInterval       = 15 * time.Second
	maxOutputWait              = 30 * time.Second
	completionTailBytes        = 8 * 1024
)

// Sentinel errors returned by Manager operations.
var (
	ErrNotFound         = errors.New("job not found")
	ErrSessionMismatch  = errors.New("job belongs to another session")
	ErrCapacityExceeded = errors.New("background job capacity exceeded")
	ErrInvalidPattern   = errors.New("invalid wait_for_pattern regexp")
	ErrManagerClosed    = errors.New("job manager is shutting down")
	ErrNotInteractive   = errors.New("job is not running in interactive PTY mode")
	ErrJobNotRunning    = errors.New("job is not running")
)

// ManagerConfig configures a Manager instance. Zero values use safe defaults.
type ManagerConfig struct {
	Runner              ProcessRunner
	MaxJobsPerSession   int
	MaxTotalJobs        int
	MaxOutputBytes      int
	TerminateGrace      time.Duration
	ConsumedRetention   time.Duration
	UnconsumedRetention time.Duration
	EvictedHistoryLimit int
	SweepInterval       time.Duration

	// OnChange is invoked whenever a backgrounded job is created/promoted or
	// transitions to a terminal state.
	OnChange func(JobSnapshot)
	// OnComplete is invoked at most once when a backgrounded job exits naturally
	// (completed or error, not cancelled) and has not yet been consumed by the
	// agent.
	OnComplete func(JobSnapshot, string)
	// OnConsumed is invoked when a job whose completion notice was previously
	// emitted is subsequently consumed (for example via ReadOutput to EOF or
	// explicit cancellation), allowing callers to withdraw any pending wakeup.
	OnConsumed func(JobSnapshot)
	// OnEvict is invoked when a finished job is removed by Sweep.
	OnEvict func(EvictedJob)
}

// JobSnapshot is an immutable view of a job safe for concurrent reading.
type JobSnapshot struct {
	ID           string
	SessionID    string
	Kind         string
	Command      string
	CWD          string
	Shell        string
	PID          int
	Status       string
	ExitCode     int
	Error        string
	StartedAt    time.Time
	EndedAt      time.Time
	Consumed     bool
	Backgrounded bool
	PTY          bool
	OutputBytes  int64
}

// EvictedJob keeps compact metadata for recently cleaned-up jobs so tool reads
// can report a useful summary instead of a bare "not found".
type EvictedJob struct {
	ID        string
	SessionID string
	Command   string
	Status    string
	ExitCode  int
	StartedAt time.Time
	EndedAt   time.Time
}

// ListFilter narrows Manager.List results.
type ListFilter struct {
	SessionID  string
	SessionIDs map[string]struct{}
	Kind       string
	Status     string
	// IncludeForeground includes jobs that have not been promoted to background.
	IncludeForeground bool
}

// RunOptions configures Manager.RunOrBackground.
type RunOptions struct {
	SessionID      string
	Shell          platform.Shell
	Command        string
	CWD            string
	Env            []string
	ForegroundWait time.Duration
	HardTimeout    time.Duration
	Background     bool
	PTY            bool
	Cols           int
	Rows           int
	SteerCh        <-chan struct{}
	OnProgress     func(output string)
}

// RunResult is returned by Manager.RunOrBackground.
type RunResult struct {
	Job              JobSnapshot
	Backgrounded     bool
	BackgroundReason string // "explicit", "timeout", "steer"
	Output           string
	Truncated        bool
	TimedOut         bool
	Interrupted      bool
}

// OutputResult is returned by Manager.ReadOutput.
type OutputResult struct {
	Job         JobSnapshot
	Output      string
	Offset      int64
	NextOffset  int64
	TotalBytes  int64
	Truncated   bool
	Matched     bool
	WaitExpired bool
}

type managedJob struct {
	mu             sync.Mutex
	id             string
	sessionID      string
	kind           string
	command        string
	cwd            string
	shellPath      string
	pid            int
	status         string
	exitCode       int
	errMsg         string
	startedAt      time.Time
	endedAt        time.Time
	hasRead        bool
	lastReadOffset int64
	consumed       bool
	notified       bool
	backgrounded   bool
	pty            bool
	timedOut       bool
	cancelReason   string

	output *OutputBuffer
	handle ProcessHandle
	done   chan struct{}
	stop   context.CancelFunc
}

func (j *managedJob) snapshotLocked() JobSnapshot {
	return JobSnapshot{
		ID:           j.id,
		SessionID:    j.sessionID,
		Kind:         j.kind,
		Command:      j.command,
		CWD:          j.cwd,
		Shell:        j.shellPath,
		PID:          j.pid,
		Status:       j.status,
		ExitCode:     j.exitCode,
		Error:        j.errMsg,
		StartedAt:    j.startedAt,
		EndedAt:      j.endedAt,
		Consumed:     j.consumed,
		Backgrounded: j.backgrounded,
		PTY:          j.pty,
		OutputBytes:  j.output.Size(),
	}
}

// Manager tracks running and recently completed shell jobs across sessions.
type Manager struct {
	cfg ManagerConfig

	mu           sync.Mutex
	closed       bool
	jobs         map[string]*managedJob
	evicted      map[string]EvictedJob
	evictedOrder []string
	wg           sync.WaitGroup
}

// NewManager creates a Manager with defaults applied for unset config fields.
func NewManager(cfg ManagerConfig) *Manager {
	if cfg.Runner == nil {
		cfg.Runner = DefaultRunner{}
	}
	if cfg.MaxJobsPerSession <= 0 {
		cfg.MaxJobsPerSession = DefaultMaxJobsPerSession
	}
	if cfg.MaxTotalJobs <= 0 {
		cfg.MaxTotalJobs = DefaultMaxTotalJobs
	}
	if cfg.MaxOutputBytes <= 0 {
		cfg.MaxOutputBytes = DefaultMaxOutputBytes
	}
	if cfg.TerminateGrace <= 0 {
		cfg.TerminateGrace = DefaultTerminateGrace
	}
	if cfg.ConsumedRetention <= 0 {
		cfg.ConsumedRetention = DefaultConsumedRetention
	}
	if cfg.UnconsumedRetention <= 0 {
		cfg.UnconsumedRetention = DefaultUnconsumedRetention
	}
	if cfg.EvictedHistoryLimit <= 0 {
		cfg.EvictedHistoryLimit = DefaultEvictedHistoryLimit
	}
	if cfg.SweepInterval <= 0 {
		cfg.SweepInterval = DefaultSweepInterval
	}
	return &Manager{
		cfg:     cfg,
		jobs:    make(map[string]*managedJob),
		evicted: make(map[string]EvictedJob),
	}
}

// Serve runs the periodic eviction loop until ctx is cancelled, then terminates
// all remaining running jobs before returning. It satisfies suture.Service.
func (m *Manager) Serve(ctx context.Context) error {
	ticker := time.NewTicker(m.cfg.SweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			m.Shutdown()
			return ctx.Err()
		case now := <-ticker.C:
			m.Sweep(now)
		}
	}
}

// Shutdown cancels every running job and waits for their process groups to
// finish exiting.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closed = true
	running := make([]*managedJob, 0, len(m.jobs))
	for _, job := range m.jobs {
		running = append(running, job)
	}
	m.mu.Unlock()

	for _, job := range running {
		m.terminateJob(job, "shutdown")
	}
	m.wg.Wait()
}

// RunOrBackground starts a command and waits up to opt.ForegroundWait in the
// foreground. If the command finishes in time, its full output is returned
// directly without exposing it as a background job. If opt.Background is true,
// ForegroundWait expires, or opt.SteerCh fires, the running process is promoted
// to a background job without interrupting it. Cancelling ctx terminates the
// process group immediately.
func (m *Manager) RunOrBackground(ctx context.Context, opt RunOptions) (RunResult, error) {
	if err := ctx.Err(); err != nil {
		return RunResult{Interrupted: true}, err
	}

	resolved := opt.Shell
	if strings.TrimSpace(resolved.Path) == "" {
		resolved = platform.ResolveShell("")
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return RunResult{}, ErrManagerClosed
	}
	if err := m.checkCapacityLocked(opt.SessionID); err != nil {
		m.mu.Unlock()
		return RunResult{}, err
	}

	outBuf := NewOutputBuffer(m.cfg.MaxOutputBytes)
	if !opt.Background && opt.OnProgress != nil {
		outBuf.SetProgress(opt.OnProgress)
	}

	jobCtx, jobCancel := context.WithCancel(context.Background())
	if opt.HardTimeout > 0 {
		jobCtx, jobCancel = context.WithTimeout(context.Background(), opt.HardTimeout)
	}

	handle, err := m.cfg.Runner.Start(ctx, RunSpec{
		Shell:   resolved,
		Command: opt.Command,
		CWD:     opt.CWD,
		Env:     opt.Env,
		PTY:     opt.PTY,
		Cols:    opt.Cols,
		Rows:    opt.Rows,
	}, outBuf)
	if err != nil {
		m.mu.Unlock()
		jobCancel()
		outBuf.Close()
		return RunResult{}, err
	}

	job := &managedJob{
		id:           newJobID(),
		sessionID:    opt.SessionID,
		kind:         KindShell,
		command:      opt.Command,
		cwd:          opt.CWD,
		shellPath:    resolved.Path,
		pid:          handle.PID(),
		status:       StatusRunning,
		startedAt:    time.Now(),
		backgrounded: opt.Background,
		pty:          opt.PTY,
		output:       outBuf,
		handle:       handle,
		done:         make(chan struct{}),
		stop:         jobCancel,
	}
	m.jobs[job.id] = job
	m.wg.Add(1)
	m.mu.Unlock()

	// Watch jobCtx for hard timeout or explicit cancellation.
	go func() {
		select {
		case <-jobCtx.Done():
			job.mu.Lock()
			alreadyEnded := job.status != StatusRunning
			if !alreadyEnded && errors.Is(jobCtx.Err(), context.DeadlineExceeded) && job.cancelReason == "" {
				job.timedOut = true
				job.cancelReason = "timeout"
			}
			job.mu.Unlock()
			if !alreadyEnded {
				_ = handle.Terminate(m.cfg.TerminateGrace)
			}
		case <-job.done:
		}
	}()

	// Reap the process in the background and transition state on exit.
	go m.waitJob(job, jobCtx)

	if opt.Background {
		snap := m.snapshotOf(job)
		m.emitChange(snap)
		return RunResult{
			Job:              snap,
			Backgrounded:     true,
			BackgroundReason: "explicit",
			Output:           outBuf.Tail(completionTailBytes),
		}, nil
	}

	waitWindow := opt.ForegroundWait
	if waitWindow < 0 {
		waitWindow = 0
	}
	if waitWindow == 0 {
		snap := m.promoteToBackground(job)
		return RunResult{
			Job:              snap,
			Backgrounded:     true,
			BackgroundReason: "explicit",
			Output:           outBuf.Tail(completionTailBytes),
		}, nil
	}

	timer := time.NewTimer(waitWindow)
	defer timer.Stop()

	select {
	case <-job.done:
		outBuf.SetProgress(nil)
		text, truncated := outBuf.Snapshot()
		job.mu.Lock()
		job.consumed = true
		timedOut := job.timedOut
		snap := job.snapshotLocked()
		job.mu.Unlock()
		// Completed purely in the foreground: remove immediately so short commands
		// do not clutter background job tables.
		m.mu.Lock()
		if !snap.Backgrounded {
			delete(m.jobs, job.id)
		}
		m.mu.Unlock()
		return RunResult{
			Job:       snap,
			Output:    text,
			Truncated: truncated,
			TimedOut:  timedOut,
		}, nil

	case <-ctx.Done():
		outBuf.SetProgress(nil)
		m.terminateJob(job, "interrupted")
		<-job.done
		text, truncated := outBuf.Snapshot()
		job.mu.Lock()
		job.consumed = true
		snap := job.snapshotLocked()
		job.mu.Unlock()
		m.mu.Lock()
		if !snap.Backgrounded {
			delete(m.jobs, job.id)
		}
		m.mu.Unlock()
		return RunResult{
			Job:         snap,
			Output:      text,
			Truncated:   truncated,
			Interrupted: true,
		}, ctx.Err()

	case <-opt.SteerCh:
		outBuf.SetProgress(nil)
		return m.promoteOrReturnFinished(job, "steer")

	case <-timer.C:
		outBuf.SetProgress(nil)
		return m.promoteOrReturnFinished(job, "timeout")
	}
}

func (m *Manager) promoteOrReturnFinished(job *managedJob, reason string) (RunResult, error) {
	job.mu.Lock()
	if job.status != StatusRunning {
		// Finished in the exact race window with timer/steer: return foreground result.
		job.consumed = true
		timedOut := job.timedOut
		snap := job.snapshotLocked()
		job.mu.Unlock()
		m.mu.Lock()
		if !snap.Backgrounded {
			delete(m.jobs, job.id)
		}
		m.mu.Unlock()
		text, truncated := job.output.Snapshot()
		return RunResult{
			Job:       snap,
			Output:    text,
			Truncated: truncated,
			TimedOut:  timedOut,
		}, nil
	}
	job.backgrounded = true
	snap := job.snapshotLocked()
	job.mu.Unlock()

	m.emitChange(snap)
	return RunResult{
		Job:              snap,
		Backgrounded:     true,
		BackgroundReason: reason,
		Output:           job.output.Tail(completionTailBytes),
	}, nil
}

func (m *Manager) promoteToBackground(job *managedJob) JobSnapshot {
	job.mu.Lock()
	if !job.backgrounded {
		job.backgrounded = true
	}
	snap := job.snapshotLocked()
	job.mu.Unlock()
	m.emitChange(snap)
	return snap
}

func (m *Manager) waitJob(job *managedJob, jobCtx context.Context) {
	defer m.wg.Done()
	defer close(job.done)
	defer job.stop()
	defer job.output.Close()

	exitCode, waitErr := job.handle.Wait()
	_ = job.handle.Close()

	ended := time.Now()
	job.mu.Lock()
	job.endedAt = ended
	job.exitCode = exitCode
	switch {
	case job.cancelReason != "" && !job.timedOut:
		job.status = StatusCancelled
		if job.errMsg == "" {
			job.errMsg = job.cancelReason
		}
	case job.timedOut || errors.Is(jobCtx.Err(), context.DeadlineExceeded):
		job.timedOut = true
		job.status = StatusError
		job.errMsg = "command timed out"
	case waitErr != nil || exitCode != 0:
		job.status = StatusError
		if waitErr != nil {
			job.errMsg = waitErr.Error()
		} else {
			job.errMsg = fmt.Sprintf("exited with code %d", exitCode)
		}
	default:
		job.status = StatusCompleted
	}
	// If the owning session already read all produced output (e.g. via
	// wait_for_pattern moments before process exit) and the command exited
	// cleanly, treat it as consumed so we don't emit a redundant notice.
	if job.status == StatusCompleted && job.hasRead && job.lastReadOffset >= job.output.Size() {
		job.consumed = true
	}
	shouldNotifyComplete := job.backgrounded && !job.consumed && !job.notified && job.status != StatusCancelled
	if shouldNotifyComplete {
		job.notified = true
	}
	snap := job.snapshotLocked()
	shouldNotifyChange := snap.Backgrounded
	job.mu.Unlock()

	if shouldNotifyChange {
		m.emitChange(snap)
	}
	if shouldNotifyComplete && m.cfg.OnComplete != nil {
		tail := job.output.Tail(completionTailBytes)
		m.cfg.OnComplete(snap, tail)
	}
}

func (m *Manager) terminateJob(job *managedJob, reason string) {
	job.mu.Lock()
	alreadyEnded := job.status != StatusRunning
	if !alreadyEnded {
		if job.cancelReason == "" {
			job.cancelReason = reason
		}
	}
	job.mu.Unlock()
	if alreadyEnded {
		return
	}
	job.stop()
	_ = job.handle.Terminate(m.cfg.TerminateGrace)
}

func (m *Manager) checkCapacityLocked(sessionID string) error {
	totalRunning := 0
	sessionRunning := 0
	for _, j := range m.jobs {
		j.mu.Lock()
		running := j.status == StatusRunning
		sid := j.sessionID
		j.mu.Unlock()
		if !running {
			continue
		}
		totalRunning++
		if sessionID != "" && sid == sessionID {
			sessionRunning++
		}
	}
	if totalRunning >= m.cfg.MaxTotalJobs {
		return fmt.Errorf("%w: total running jobs limit (%d) reached", ErrCapacityExceeded, m.cfg.MaxTotalJobs)
	}
	if sessionID != "" && sessionRunning >= m.cfg.MaxJobsPerSession {
		return fmt.Errorf("%w: session running jobs limit (%d) reached", ErrCapacityExceeded, m.cfg.MaxJobsPerSession)
	}
	return nil
}

// List returns snapshots of jobs matching filter, ordered oldest-started first.
func (m *Manager) List(filter ListFilter) []JobSnapshot {
	m.mu.Lock()
	candidates := make([]*managedJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		candidates = append(candidates, j)
	}
	m.mu.Unlock()

	out := make([]JobSnapshot, 0, len(candidates))
	for _, j := range candidates {
		snap := m.snapshotOf(j)
		if !filter.IncludeForeground && !snap.Backgrounded {
			continue
		}
		if filter.Kind != "" && snap.Kind != filter.Kind {
			continue
		}
		if filter.Status != "" && snap.Status != filter.Status {
			continue
		}
		if len(filter.SessionIDs) > 0 {
			if _, ok := filter.SessionIDs[snap.SessionID]; !ok {
				continue
			}
		} else if filter.SessionID != "" && snap.SessionID != filter.SessionID {
			continue
		}
		out = append(out, snap)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].StartedAt.Before(out[j].StartedAt)
	})
	return out
}

// Get returns the current snapshot of a job by ID.
func (m *Manager) Get(id string) (JobSnapshot, bool) {
	m.mu.Lock()
	job := m.jobs[id]
	m.mu.Unlock()
	if job == nil {
		return JobSnapshot{}, false
	}
	return m.snapshotOf(job), true
}

// GetEvicted returns compact metadata for a job that has already been swept.
func (m *Manager) GetEvicted(id string) (EvictedJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ev, ok := m.evicted[id]
	return ev, ok
}

// ReadRawOutput reads incremental output by ID without session ownership checks
// (intended for authenticated HTTP endpoints such as shell.output).
func (m *Manager) ReadRawOutput(id string, offset int64, maxBytes int) (chunk string, nextOffset int64, total int64, truncated bool, snap JobSnapshot, err error) {
	m.mu.Lock()
	job := m.jobs[id]
	m.mu.Unlock()
	if job == nil {
		return "", 0, 0, false, JobSnapshot{}, ErrNotFound
	}
	chunk, nextOffset, total, truncated = job.output.ReadFrom(offset, maxBytes)
	snap = m.snapshotOf(job)
	return chunk, nextOffset, total, truncated, snap, nil
}

// ReadOutput reads incremental output for a job owned by sessionID. It
// optionally blocks up to wait for new output or until waitPattern matches.
func (m *Manager) ReadOutput(ctx context.Context, sessionID, id string, offset int64, maxBytes int, wait time.Duration, waitPattern string) (OutputResult, error) {
	var re *regexp.Regexp
	if waitPattern != "" {
		var err error
		re, err = regexp.Compile(waitPattern)
		if err != nil {
			return OutputResult{}, fmt.Errorf("%w: %w", ErrInvalidPattern, err)
		}
	}

	job, err := m.lookupOwned(sessionID, id)
	if err != nil {
		return OutputResult{}, err
	}

	if wait > maxOutputWait {
		wait = maxOutputWait
	}
	if wait < 0 {
		wait = 0
	}

	waitExpired := false
	matched := false
	chunk, nextOffset, total, truncated := job.output.ReadFrom(offset, maxBytes)

	if re != nil && re.MatchString(chunk) {
		matched = true
	}

	needWait := wait > 0 && ((re != nil && !matched) || (re == nil && chunk == ""))
	if needWait {
		waitCtx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()

		accumulated := chunk
		cursor := nextOffset
		for {
			if re != nil && re.MatchString(accumulated) {
				matched = true
				break
			}
			if re == nil && accumulated != "" {
				break
			}
			if !job.output.WaitChange(waitCtx, cursor) {
				if errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
					waitExpired = true
				}
				break
			}
			more, newCursor, newTotal, moreTrunc := job.output.ReadFrom(cursor, maxBytes)
			total = newTotal
			truncated = truncated || moreTrunc
			cursor = newCursor
			accumulated += more
			if len(accumulated) > maxBytes && maxBytes > 0 {
				// Keep the latest window so pattern matching stays bounded.
				trim := len(accumulated) - maxBytes
				accumulated = accumulated[trim+alignRuneStart([]byte(accumulated[trim:])):]
			}
		}
		chunk = accumulated
		nextOffset = cursor
	}

	// Track furthest offset read by the owning session and mark consumed once
	// the job has already ended and the caller read to EOF.
	job.mu.Lock()
	job.hasRead = true
	if nextOffset > job.lastReadOffset {
		job.lastReadOffset = nextOffset
	}
	notifyConsumed := false
	if job.status != StatusRunning && nextOffset >= job.output.Size() {
		if !job.consumed && job.notified {
			notifyConsumed = true
		}
		job.consumed = true
	}
	snap := job.snapshotLocked()
	job.mu.Unlock()

	if notifyConsumed && m.cfg.OnConsumed != nil {
		m.cfg.OnConsumed(snap)
	}

	return OutputResult{
		Job:         snap,
		Output:      chunk,
		Offset:      offset,
		NextOffset:  nextOffset,
		TotalBytes:  total,
		Truncated:   truncated,
		Matched:     matched,
		WaitExpired: waitExpired,
	}, nil
}

// Cancel terminates a job by ID regardless of session (used by HTTP endpoints).
func (m *Manager) Cancel(id string) (JobSnapshot, error) {
	m.mu.Lock()
	job := m.jobs[id]
	m.mu.Unlock()
	if job == nil {
		return JobSnapshot{}, ErrNotFound
	}
	m.terminateJob(job, "cancelled by user")
	<-job.done
	job.mu.Lock()
	notifyConsumed := !job.consumed && job.notified
	job.consumed = true
	snap := job.snapshotLocked()
	job.mu.Unlock()
	if notifyConsumed && m.cfg.OnConsumed != nil {
		m.cfg.OnConsumed(snap)
	}
	return snap, nil
}

// CancelForSession terminates a job owned by sessionID.
func (m *Manager) CancelForSession(sessionID, id string) (JobSnapshot, error) {
	job, err := m.lookupOwned(sessionID, id)
	if err != nil {
		return JobSnapshot{}, err
	}
	m.terminateJob(job, "cancelled by tool")
	<-job.done
	job.mu.Lock()
	notifyConsumed := !job.consumed && job.notified
	job.consumed = true
	snap := job.snapshotLocked()
	job.mu.Unlock()
	if notifyConsumed && m.cfg.OnConsumed != nil {
		m.cfg.OnConsumed(snap)
	}
	return snap, nil
}

// WriteInput writes interactive input bytes to a running PTY job owned by sessionID.
func (m *Manager) WriteInput(sessionID, id string, data []byte) (JobSnapshot, error) {
	job, err := m.lookupOwned(sessionID, id)
	if err != nil {
		return JobSnapshot{}, err
	}
	job.mu.Lock()
	running := job.status == StatusRunning
	handle := job.handle
	snap := job.snapshotLocked()
	job.mu.Unlock()
	if !running {
		return snap, ErrJobNotRunning
	}
	interactive, ok := handle.(InteractiveHandle)
	if !ok {
		return snap, ErrNotInteractive
	}
	if err := interactive.WriteInput(data); err != nil {
		return snap, err
	}
	return m.snapshotOf(job), nil
}

// Resize updates the terminal dimensions of a running PTY job owned by sessionID.
func (m *Manager) Resize(sessionID, id string, cols, rows int) (JobSnapshot, error) {
	job, err := m.lookupOwned(sessionID, id)
	if err != nil {
		return JobSnapshot{}, err
	}
	job.mu.Lock()
	running := job.status == StatusRunning
	handle := job.handle
	snap := job.snapshotLocked()
	job.mu.Unlock()
	if !running {
		return snap, ErrJobNotRunning
	}
	interactive, ok := handle.(InteractiveHandle)
	if !ok {
		return snap, ErrNotInteractive
	}
	if err := interactive.Resize(cols, rows); err != nil {
		return snap, err
	}
	return m.snapshotOf(job), nil
}

// CancelSession terminates every running job owned by sessionID (used when a
// session is deleted or reset).
func (m *Manager) CancelSession(sessionID string) {
	if sessionID == "" {
		return
	}
	m.mu.Lock()
	targets := make([]*managedJob, 0)
	for _, j := range m.jobs {
		j.mu.Lock()
		if j.sessionID == sessionID {
			targets = append(targets, j)
		}
		j.mu.Unlock()
	}
	m.mu.Unlock()

	for _, job := range targets {
		m.terminateJob(job, "session removed")
	}
}

// Sweep evicts ended jobs whose retention window has elapsed and stores a
// compact record in the bounded evicted history.
func (m *Manager) Sweep(now time.Time) int {
	m.mu.Lock()
	var evicted []EvictedJob
	for id, job := range m.jobs {
		job.mu.Lock()
		status := job.status
		endedAt := job.endedAt
		consumed := job.consumed
		snap := job.snapshotLocked()
		job.mu.Unlock()

		if status == StatusRunning || endedAt.IsZero() {
			continue
		}
		retention := m.cfg.UnconsumedRetention
		if consumed {
			retention = m.cfg.ConsumedRetention
		}
		if now.Sub(endedAt) < retention {
			continue
		}
		delete(m.jobs, id)
		ev := EvictedJob{
			ID:        snap.ID,
			SessionID: snap.SessionID,
			Command:   snap.Command,
			Status:    snap.Status,
			ExitCode:  snap.ExitCode,
			StartedAt: snap.StartedAt,
			EndedAt:   snap.EndedAt,
		}
		m.recordEvictedLocked(ev)
		evicted = append(evicted, ev)
	}
	m.mu.Unlock()

	if m.cfg.OnEvict != nil {
		for _, ev := range evicted {
			m.cfg.OnEvict(ev)
		}
	}
	return len(evicted)
}

func (m *Manager) recordEvictedLocked(ev EvictedJob) {
	if _, exists := m.evicted[ev.ID]; exists {
		m.evicted[ev.ID] = ev
		return
	}
	m.evicted[ev.ID] = ev
	m.evictedOrder = append(m.evictedOrder, ev.ID)
	for len(m.evictedOrder) > m.cfg.EvictedHistoryLimit {
		oldest := m.evictedOrder[0]
		m.evictedOrder = m.evictedOrder[1:]
		delete(m.evicted, oldest)
	}
}

func (m *Manager) lookupOwned(sessionID, id string) (*managedJob, error) {
	m.mu.Lock()
	job := m.jobs[id]
	m.mu.Unlock()
	if job == nil {
		return nil, ErrNotFound
	}
	job.mu.Lock()
	owner := job.sessionID
	job.mu.Unlock()
	if sessionID != "" && owner != "" && owner != sessionID {
		return nil, ErrSessionMismatch
	}
	return job, nil
}

func (m *Manager) snapshotOf(job *managedJob) JobSnapshot {
	job.mu.Lock()
	defer job.mu.Unlock()
	return job.snapshotLocked()
}

func (m *Manager) emitChange(snap JobSnapshot) {
	if m.cfg.OnChange != nil {
		m.cfg.OnChange(snap)
	}
}

func newJobID() string {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("job_%d", time.Now().UnixNano())
	}
	return "job_" + hex.EncodeToString(raw[:])
}
