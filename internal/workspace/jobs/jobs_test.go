package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"auth/internal/host/platform"
)

func TestOutputBufferRollingAndCursor(t *testing.T) {
	t.Parallel()

	buf := NewOutputBuffer(10)
	_, _ = buf.Write([]byte("12345"))
	_, _ = buf.Write([]byte("67890"))
	_, _ = buf.Write([]byte("abcde"))

	if got := buf.Size(); got != 15 {
		t.Fatalf("Size() = %d, want 15", got)
	}
	chunk, next, total, truncated := buf.ReadFrom(0, 64)
	if !truncated {
		t.Fatal("expected truncated=true when reading from evicted offset 0")
	}
	if chunk != "67890abcde" {
		t.Fatalf("chunk = %q, want %q", chunk, "67890abcde")
	}
	if next != 15 || total != 15 {
		t.Fatalf("next=%d total=%d, want 15/15", next, total)
	}

	// Incremental read from latest cursor returns empty without losing position.
	chunk2, next2, _, _ := buf.ReadFrom(next, 64)
	if chunk2 != "" || next2 != 15 {
		t.Fatalf("expected empty incremental read, got %q next=%d", chunk2, next2)
	}

	// Multi-byte UTF-8 boundary should never split a rune.
	utf8Buf := NewOutputBuffer(7)
	_, _ = utf8Buf.Write([]byte("你好世界")) // 12 bytes (4 x 3-byte runes)
	snap, tr := utf8Buf.Snapshot()
	if !tr {
		t.Fatal("expected truncated=true for UTF-8 overflow")
	}
	if snap != "世界" {
		t.Fatalf("UTF-8 snapshot = %q, want %q", snap, "世界")
	}
}

func TestManagerForegroundCompletesWithoutBackgrounding(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	changes := 0
	completions := 0
	mgr := NewManager(ManagerConfig{
		OnChange: func(JobSnapshot) {
			mu.Lock()
			changes++
			mu.Unlock()
		},
		OnComplete: func(JobSnapshot, string) {
			mu.Lock()
			completions++
			mu.Unlock()
		},
	})
	defer mgr.Shutdown()

	res, err := mgr.RunOrBackground(context.Background(), RunOptions{
		SessionID:      "ses_fg",
		Command:        "echo hello-foreground",
		CWD:            t.TempDir(),
		ForegroundWait: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("RunOrBackground failed: %v", err)
	}
	if res.Backgrounded {
		t.Fatal("expected foreground completion, got backgrounded")
	}
	if !strings.Contains(res.Output, "hello-foreground") {
		t.Fatalf("unexpected output: %q", res.Output)
	}
	if res.Job.Status != StatusCompleted || res.Job.ExitCode != 0 {
		t.Fatalf("unexpected job status: %+v", res.Job)
	}
	if list := mgr.List(ListFilter{}); len(list) != 0 {
		t.Fatalf("expected empty background job list, got %d", len(list))
	}
	mu.Lock()
	defer mu.Unlock()
	if changes != 0 || completions != 0 {
		t.Fatalf("expected no background callbacks, got changes=%d completions=%d", changes, completions)
	}
}

func TestManagerAutoBackgroundOnTimeoutAndWakeup(t *testing.T) {
	t.Parallel()

	completedCh := make(chan JobSnapshot, 1)
	var completedTail string
	var mu sync.Mutex
	var changeStatuses []string

	mgr := NewManager(ManagerConfig{
		OnChange: func(snap JobSnapshot) {
			mu.Lock()
			changeStatuses = append(changeStatuses, snap.Status)
			mu.Unlock()
		},
		OnComplete: func(snap JobSnapshot, tail string) {
			mu.Lock()
			completedTail = tail
			mu.Unlock()
			completedCh <- snap
		},
	})
	defer mgr.Shutdown()

	cmd := "echo phase1; sleep 0.4; echo phase2"
	if runtime.GOOS == "windows" {
		cmd = "echo phase1 && ping -n 2 127.0.0.1 >nul && echo phase2"
	}

	res, err := mgr.RunOrBackground(context.Background(), RunOptions{
		SessionID:      "ses_auto",
		Command:        cmd,
		CWD:            t.TempDir(),
		ForegroundWait: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("RunOrBackground failed: %v", err)
	}
	if !res.Backgrounded || res.BackgroundReason != "timeout" {
		t.Fatalf("expected backgrounded=true reason=timeout, got %+v", res)
	}

	// Job should be visible in session list while running.
	if list := mgr.List(ListFilter{SessionID: "ses_auto"}); len(list) != 1 || list[0].ID != res.Job.ID {
		t.Fatalf("expected job in list, got %+v", list)
	}

	// Wait for completion callback.
	select {
	case snap := <-completedCh:
		if snap.Status != StatusCompleted || snap.ExitCode != 0 {
			t.Fatalf("unexpected completed snapshot: %+v", snap)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for OnComplete")
	}

	mu.Lock()
	tail := completedTail
	statuses := append([]string(nil), changeStatuses...)
	mu.Unlock()
	if !strings.Contains(tail, "phase2") {
		t.Fatalf("expected phase2 in completion tail, got %q", tail)
	}
	if len(statuses) < 2 || statuses[0] != StatusRunning || statuses[len(statuses)-1] != StatusCompleted {
		t.Fatalf("unexpected change statuses: %v", statuses)
	}
}

func TestManagerAutoBackgroundOnSteer(t *testing.T) {
	t.Parallel()

	mgr := NewManager(ManagerConfig{})
	defer mgr.Shutdown()

	steerCh := make(chan struct{})
	go func() {
		time.Sleep(60 * time.Millisecond)
		close(steerCh)
	}()

	cmd := "echo started; sleep 0.5; echo finished"
	if runtime.GOOS == "windows" {
		cmd = "echo started && ping -n 2 127.0.0.1 >nul && echo finished"
	}

	res, err := mgr.RunOrBackground(context.Background(), RunOptions{
		SessionID:      "ses_steer",
		Command:        cmd,
		CWD:            t.TempDir(),
		ForegroundWait: 10 * time.Second,
		SteerCh:        steerCh,
	})
	if err != nil {
		t.Fatalf("RunOrBackground failed: %v", err)
	}
	if !res.Backgrounded || res.BackgroundReason != "steer" {
		t.Fatalf("expected steer background promotion, got %+v", res)
	}

	// Use ReadOutput with wait_for_pattern to confirm the steered job kept running.
	out, err := mgr.ReadOutput(context.Background(), "ses_steer", res.Job.ID, 0, 64*1024, 5*time.Second, "finished")
	if err != nil {
		t.Fatalf("ReadOutput failed: %v", err)
	}
	if !out.Matched || !strings.Contains(out.Output, "finished") {
		t.Fatalf("expected pattern match for 'finished', got %+v", out)
	}
}

func TestManagerSessionIsolationAndProcessGroupCancel(t *testing.T) {
	t.Parallel()

	mgr := NewManager(ManagerConfig{})
	defer mgr.Shutdown()

	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	cmd := fmt.Sprintf("sleep 30 & echo $! > %q; echo ready; wait", pidFile)
	if runtime.GOOS == "windows" {
		cmd = "echo ready && ping -n 30 127.0.0.1 >nul"
	}

	res, err := mgr.RunOrBackground(context.Background(), RunOptions{
		SessionID:  "ses_owner",
		Command:    cmd,
		CWD:        dir,
		Background: true,
	})
	if err != nil {
		t.Fatalf("start background job: %v", err)
	}

	// Wait until ready is emitted so the grandchild has started.
	out, err := mgr.ReadOutput(context.Background(), "ses_owner", res.Job.ID, 0, 4096, 5*time.Second, "ready")
	if err != nil || !out.Matched {
		t.Fatalf("waiting for ready failed: out=%+v err=%v", out, err)
	}

	// Another session cannot read or cancel this job.
	if _, err := mgr.ReadOutput(context.Background(), "ses_other", res.Job.ID, 0, 4096, 0, ""); !errors.Is(err, ErrSessionMismatch) {
		t.Fatalf("expected ErrSessionMismatch on ReadOutput, got %v", err)
	}
	if _, err := mgr.CancelForSession("ses_other", res.Job.ID); !errors.Is(err, ErrSessionMismatch) {
		t.Fatalf("expected ErrSessionMismatch on CancelForSession, got %v", err)
	}

	snap, err := mgr.CancelForSession("ses_owner", res.Job.ID)
	if err != nil {
		t.Fatalf("CancelForSession failed: %v", err)
	}
	if snap.Status != StatusCancelled {
		t.Fatalf("expected status=cancelled, got %s", snap.Status)
	}

	// On Unix verify the spawned grandchild process group is gone too.
	if runtime.GOOS != "windows" {
		raw, readErr := os.ReadFile(pidFile)
		if readErr == nil {
			childPID, parseErr := strconv.Atoi(strings.TrimSpace(string(raw)))
			if parseErr == nil && childPID > 0 {
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					if !platform.ProcessGroupAlive(res.Job.PID, time.Time{}) {
						break
					}
					time.Sleep(25 * time.Millisecond)
				}
				if platform.ProcessGroupAlive(res.Job.PID, time.Time{}) {
					t.Fatalf("process group %d (grandchild %d) still alive after cancel", res.Job.PID, childPID)
				}
			}
		}
	}
}

func TestManagerForegroundContextCancelKillsProcess(t *testing.T) {
	t.Parallel()

	mgr := NewManager(ManagerConfig{})
	defer mgr.Shutdown()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()

	cmd := "sleep 15"
	if runtime.GOOS == "windows" {
		cmd = "ping -n 15 127.0.0.1 >nul"
	}

	res, err := mgr.RunOrBackground(ctx, RunOptions{
		SessionID:      "ses_cancel",
		Command:        cmd,
		CWD:            t.TempDir(),
		ForegroundWait: 10 * time.Second,
	})
	if err == nil {
		t.Fatal("expected context error on foreground cancellation")
	}
	if !res.Interrupted || res.Backgrounded {
		t.Fatalf("expected Interrupted=true Backgrounded=false, got %+v", res)
	}
}

func TestManagerSweepAndEvictedHistory(t *testing.T) {
	t.Parallel()

	mgr := NewManager(ManagerConfig{
		ConsumedRetention:   20 * time.Millisecond,
		UnconsumedRetention: 5 * time.Minute,
	})
	defer mgr.Shutdown()

	res, err := mgr.RunOrBackground(context.Background(), RunOptions{
		SessionID:  "ses_sweep",
		Command:    "echo done",
		CWD:        t.TempDir(),
		Background: true,
	})
	if err != nil {
		t.Fatalf("start background job: %v", err)
	}

	// Read output until job finishes to mark it consumed.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out, err := mgr.ReadOutput(context.Background(), "ses_sweep", res.Job.ID, 0, 4096, 100*time.Millisecond, "")
		if err != nil {
			t.Fatalf("ReadOutput: %v", err)
		}
		if out.Job.Status != StatusRunning && out.Job.Consumed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	evicted := mgr.Sweep(time.Now().Add(time.Second))
	if evicted != 1 {
		t.Fatalf("Sweep() = %d, want 1", evicted)
	}
	if _, ok := mgr.Get(res.Job.ID); ok {
		t.Fatal("expected job to be removed from active map")
	}
	ev, ok := mgr.GetEvicted(res.Job.ID)
	if !ok || ev.ID != res.Job.ID || ev.Status != StatusCompleted {
		t.Fatalf("expected evicted history record, got ok=%v ev=%+v", ok, ev)
	}
}

func TestBackgroundJobReadBeforeExitSuppressesOnComplete(t *testing.T) {
	t.Parallel()

	var completeCalls atomic.Int32
	mgr := NewManager(ManagerConfig{
		OnComplete: func(JobSnapshot, string) {
			completeCalls.Add(1)
		},
	})
	t.Cleanup(mgr.Shutdown)

	cmd := "printf 'READY_DONE\\n'; sleep 0.25"
	if runtime.GOOS == "windows" {
		cmd = "echo READY_DONE && ping -n 2 127.0.0.1 >nul"
	}
	res, err := mgr.RunOrBackground(context.Background(), RunOptions{
		SessionID:  "ses_read_before_exit",
		Command:    cmd,
		CWD:        t.TempDir(),
		Background: true,
	})
	if err != nil {
		t.Fatalf("start background job: %v", err)
	}

	out, err := mgr.ReadOutput(context.Background(), "ses_read_before_exit", res.Job.ID, 0, 4096, 3*time.Second, "READY_DONE")
	if err != nil {
		t.Fatalf("ReadOutput: %v", err)
	}
	if !out.Matched {
		t.Fatalf("expected READY_DONE match, got %+v", out)
	}

	// Wait for the job to finish cleanly without calling ReadOutput again.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap, ok := mgr.Get(res.Job.ID)
		if ok && snap.Status != StatusRunning {
			if snap.Status != StatusCompleted {
				t.Fatalf("expected StatusCompleted, got %+v", snap)
			}
			if !snap.Consumed {
				t.Fatalf("expected job already read to EOF before clean exit to be marked consumed")
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := completeCalls.Load(); got != 0 {
		t.Fatalf("OnComplete called %d times, want 0 when caller already read all output", got)
	}
}

func TestBackgroundJobReadAfterExitFiresOnConsumedOnce(t *testing.T) {
	t.Parallel()

	completeCh := make(chan string, 2)
	var consumedCalls atomic.Int32
	mgr := NewManager(ManagerConfig{
		OnComplete: func(snap JobSnapshot, _ string) {
			completeCh <- snap.ID
		},
		OnConsumed: func(JobSnapshot) {
			consumedCalls.Add(1)
		},
	})
	t.Cleanup(mgr.Shutdown)

	res, err := mgr.RunOrBackground(context.Background(), RunOptions{
		SessionID:  "ses_read_after_exit",
		Command:    "echo FINISHED_EARLY",
		CWD:        t.TempDir(),
		Background: true,
	})
	if err != nil {
		t.Fatalf("start background job: %v", err)
	}

	select {
	case id := <-completeCh:
		if id != res.Job.ID {
			t.Fatalf("OnComplete job id = %q, want %q", id, res.Job.ID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnComplete")
	}

	out, err := mgr.ReadOutput(context.Background(), "ses_read_after_exit", res.Job.ID, 0, 4096, time.Second, "")
	if err != nil {
		t.Fatalf("ReadOutput: %v", err)
	}
	if !strings.Contains(out.Output, "FINISHED_EARLY") || !out.Job.Consumed {
		t.Fatalf("expected consumed output containing FINISHED_EARLY, got %+v", out)
	}
	if got := consumedCalls.Load(); got != 1 {
		t.Fatalf("OnConsumed calls = %d, want 1", got)
	}

	// Second read must not re-fire OnConsumed.
	if _, err := mgr.ReadOutput(context.Background(), "ses_read_after_exit", res.Job.ID, out.NextOffset, 4096, 0, ""); err != nil {
		t.Fatalf("second ReadOutput: %v", err)
	}
	if got := consumedCalls.Load(); got != 1 {
		t.Fatalf("OnConsumed calls after second read = %d, want 1", got)
	}
}
