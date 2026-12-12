package contractimpl

// TODO(pty): The HTTP shell endpoints below currently run non-interactive
// pipe-backed sessions and mirror background shell jobs from d.Jobs. When a
// custom PTY / WebSocket interactive terminal is added, reuse d.Jobs to own
// process lifecycle, session scoping, and process-group teardown.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	hookspkg "auth/internal/hooks"
	"auth/internal/jobs"
	"auth/internal/permission"
	"auth/internal/platform"
	"auth/service/session"
)

const shellOutputLimit = 1 << 20

type shellCapture struct {
	mu   sync.Mutex
	data []byte
	size int64
}

func (s *shellCapture) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.size += int64(len(p))
	s.data = append(s.data, p[:min(len(p), shellOutputLimit-len(s.data))]...)
	return len(p), nil
}
func (s *shellCapture) output(cursor, limit int64) contract.ShellOutputResponseBodyData {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := min(cursor, int64(len(s.data)))
	end := start + min(limit, int64(len(s.data))-start)
	cursor = end
	if end == int64(len(s.data)) {
		cursor = s.size
	}
	return contract.ShellOutputResponseBodyData{Cursor: cursor, Output: string(s.data[start:end]), Size: s.size, Truncated: s.size > int64(len(s.data))}
}

type shellExecution struct {
	sessionID string
	info      contract.ShellInfo
	output    shellCapture
	cancel    context.CancelFunc
}

func (d Deps) sessionShell(req *contract.SessionShellRequest) (any, error) {
	id := string(req.SessionID)
	command := strings.TrimSpace(req.Body.Command)
	if command == "" || len(command) > 64*1024 {
		return nil, humaBadRequest("invalid shell command")
	}
	select {
	case d.Runs.gateFor(id) <- struct{}{}:
	default:
		return nil, huma.Error409Conflict("session is running")
	}
	started := false
	defer func() {
		if !started {
			d.Runs.release(id)
		}
	}()
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	row, err := d.sessionAt(db, id)
	if err != nil {
		return nil, err
	}
	root, err := d.fileRoot(row.Directory)
	if err != nil {
		return nil, err
	}
	root.Close()
	// Enforce operator PreToolUse hooks and session/global shell permission policy.
	shellArgs, _ := json.Marshal(map[string]string{"command": command})
	if refused, reason := refusedByHook(context.Background(), turnHooks(), hookspkg.EventPreToolUse,
		hookInput(context.Background(), id, row.Directory, "shell", shellArgs)); refused {
		return nil, huma.Error403Forbidden("shell command blocked by hook: " + reason)
	}
	policy := permissionSet(db, row.ProjectID, row.Permissions)
	if policy.Evaluate("shell", command) == permission.Deny {
		return nil, huma.Error403Forbidden("shell command denied by permission policy")
	}
	resolvedShell := platform.ResolveShell(agentConfig().Shell.Command)
	shell := resolvedShell.Path
	key := derefString(req.Body.ID)
	if key == "" {
		key = newMessageID()
	}
	if len(key) > 200 {
		return nil, humaBadRequest("invalid shell ID")
	}
	lifetime := d.Lifetime
	if lifetime == nil {
		lifetime = context.Background()
	}
	ctx, cancel := context.WithTimeout(lifetime, 30*time.Minute)
	shellExe, shellArgv := resolvedShell.Command(command)
	cmd := exec.CommandContext(ctx, shellExe, shellArgv...) // #nosec G204 -- operator-initiated shell command through configured/detected shell
	cmd.Dir = row.Directory
	cmd.Env = platform.ApplyShellEnv(os.Environ(), resolvedShell)
	cmd.WaitDelay = time.Second
	platform.DetachProcessGroup(cmd)
	cmd.Cancel = func() error { return platform.TerminateProcessGroup(cmd, 200*time.Millisecond) }
	stamp := time.Now().UnixMilli()
	run := &shellExecution{sessionID: id, cancel: cancel, info: contract.ShellInfo{ID: contract.ShellID(key), Command: command, Cwd: row.Directory, Shell: shell, Status: "running", Time: contract.ShellInfoTime{Started: float64(stamp)}, Metadata: map[string]contract.JSONValue{"sessionID": {Value: id}}}}
	cmd.Stdout, cmd.Stderr = &run.output, &run.output
	d.Runs.mu.Lock()
	runningCount := 0
	for _, existing := range d.Runs.shells {
		if existing != nil && existing.info.Status == "running" {
			runningCount++
		}
	}
	if _, exists := d.Runs.shells[key]; exists || runningCount >= 64 {
		d.Runs.mu.Unlock()
		cancel()
		return nil, huma.Error409Conflict("duplicate shell ID or shell capacity reached")
	}
	// Evict oldest completed shell records if history cache exceeds 256 entries.
	for len(d.Runs.shells) >= 256 {
		var oldestKey string
		var oldestCompleted float64
		for k, existing := range d.Runs.shells {
			if existing == nil || existing.info.Status == "running" {
				continue
			}
			completedAt := existing.info.Time.Started
			if existing.info.Time.Completed != nil {
				completedAt = *existing.info.Time.Completed
			}
			if oldestKey == "" || completedAt < oldestCompleted {
				oldestKey = k
				oldestCompleted = completedAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(d.Runs.shells, oldestKey)
	}
	if err := cmd.Start(); err != nil {
		d.Runs.mu.Unlock()
		cancel()
		return nil, humaBadRequest("could not start configured shell")
	}
	closeTree, err := platform.KillTreeOnClose(cmd)
	if err != nil {
		log.Printf("shell process cleanup setup: %v", err)
	}
	pid := int64(cmd.Process.Pid)
	run.info.Pid = &pid
	d.Runs.shells[key] = run
	initial := run.info
	d.Runs.mu.Unlock()
	started = true
	msgID := newMessageID()
	contract.PublishLocatedEvent("shell.created", row.Directory, map[string]any{"info": initial})
	contract.PublishEvent(map[string]any{
		"id":      "evt_" + strings.TrimPrefix(msgID, "msg_"),
		"type":    "session.shell.started",
		"created": stamp,
		"data":    map[string]any{"sessionID": id, "shell": initial},
	})
	go func() {
		defer cancel()
		defer d.Runs.release(id)
		waitErr := cmd.Wait()
		closeTree()
		status := "exited"
		if ctx.Err() == context.DeadlineExceeded {
			status = "timeout"
		} else if ctx.Err() != nil {
			status = "killed"
		}
		exit := float64(cmd.ProcessState.ExitCode())
		now := float64(time.Now().UnixMilli())
		output := run.output.output(0, shellOutputLimit)
		if err := session.Append(db, id, session.Entry{
			ID:      msgID,
			Type:    "bash_execution",
			Created: stamp,
			Data: map[string]any{
				"shellID":   key,
				"command":   command,
				"output":    output.Output,
				"exitCode":  exit,
				"status":    status,
				"completed": now,
				"cancelled": status != "exited",
				"truncated": output.Truncated,
			},
		}); err != nil {
			log.Printf("store shell result: %v", err)
		}
		if waitErr != nil && exit == 0 {
			log.Printf("shell output copy: %v", waitErr)
		}
		d.Runs.mu.Lock()
		run.info.Status = status
		run.info.Exit = &exit
		run.info.Time.Completed = &now
		final := run.info
		d.Runs.mu.Unlock()
		contract.PublishTypedEvent("session.shell.ended", map[string]any{"sessionID": id, "shell": final, "output": output})
		contract.PublishLocatedEvent("shell.exited", row.Directory, map[string]any{"id": key, "status": status, "exit": exit})
		time.AfterFunc(15*time.Minute, func() {
			d.Runs.mu.Lock()
			defer d.Runs.mu.Unlock()
			if d.Runs.shells[key] == run {
				delete(d.Runs.shells, key)
			}
		})
	}()
	return &contract.SessionShellResponse{}, nil
}

func (d Deps) findShell(id contract.ShellID, directory string, remove bool) (contract.ShellInfo, *shellExecution, error) {
	d.Runs.mu.Lock()
	defer d.Runs.mu.Unlock()
	run := d.Runs.shells[string(id)]
	if run == nil || (directory != "" && run.info.Cwd != directory) {
		return contract.ShellInfo{}, nil, &taggedError{message: "shell not found", body: contract.ShellNotFoundErrorEncoded{Tag: "ShellNotFoundError", ID: string(id), Message: "shell not found"}}
	}
	if remove {
		delete(d.Runs.shells, string(id))
		run.cancel()
	}
	return run.info, run, nil
}
func (d Deps) shellGet(req *contract.ShellGetRequest) (any, error) {
	info, _, err := d.findShell(req.ID, req.LocationDirectory, false)
	if err != nil {
		if d.Jobs != nil {
			if snap, ok := d.Jobs.Get(string(req.ID)); ok && (req.LocationDirectory == "" || snap.CWD == req.LocationDirectory) {
				info = shellInfoOfJob(snap)
				return &contract.ShellGetResponse{Body: contract.ShellGetResponseBody{Data: info, Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(info.Cwd)}}}, nil
			}
		}
		return nil, err
	}
	return &contract.ShellGetResponse{Body: contract.ShellGetResponseBody{Data: info, Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(info.Cwd)}}}, nil
}
func (d Deps) shellList(req *contract.ShellListRequest) (any, error) {
	dir, err := d.resolve(req.LocationDirectory)
	if err != nil {
		return nil, err
	}
	data := []contract.ShellInfo{}
	seen := map[contract.ShellID]struct{}{}
	d.Runs.mu.Lock()
	for _, run := range d.Runs.shells {
		if run.info.Cwd == dir && run.info.Status == "running" {
			data = append(data, run.info)
			seen[run.info.ID] = struct{}{}
		}
	}
	d.Runs.mu.Unlock()
	if d.Jobs != nil {
		for _, snap := range d.Jobs.List(jobs.ListFilter{Kind: jobs.KindShell, Status: jobs.StatusRunning}) {
			if snap.CWD != dir {
				continue
			}
			id := contract.ShellID(snap.ID)
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			data = append(data, shellInfoOfJob(snap))
		}
	}
	return &contract.ShellListResponse{Body: contract.ShellListResponseBody{Data: data, Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)}}}, nil
}
func (d Deps) shellOutput(req *contract.ShellOutputRequest) (any, error) {
	cursor, limit := int64(0), int64(65536)
	var err error
	if req.Cursor != "" {
		cursor, err = strconv.ParseInt(req.Cursor, 10, 64)
		if err != nil || cursor < 0 {
			return nil, humaBadRequest("invalid output cursor")
		}
	}
	if req.Limit != "" {
		limit, err = strconv.ParseInt(req.Limit, 10, 64)
		if err != nil || limit < 0 {
			return nil, humaBadRequest("invalid output limit")
		}
		limit = min(limit, shellOutputLimit)
	}
	info, run, err := d.findShell(req.ID, req.LocationDirectory, false)
	if err != nil {
		if d.Jobs != nil {
			chunk, next, total, truncated, snap, readErr := d.Jobs.ReadRawOutput(string(req.ID), cursor, int(limit))
			if readErr == nil && (req.LocationDirectory == "" || snap.CWD == req.LocationDirectory) {
				return &contract.ShellOutputResponse{Body: contract.ShellOutputResponseBody{
					Data:     contract.ShellOutputResponseBodyData{Cursor: next, Output: chunk, Size: total, Truncated: truncated},
					Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(snap.CWD)},
				}}, nil
			}
		}
		return nil, err
	}
	return &contract.ShellOutputResponse{Body: contract.ShellOutputResponseBody{Data: run.output.output(cursor, limit), Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(info.Cwd)}}}, nil
}
func (d Deps) shellRemove(req *contract.ShellRemoveRequest) (any, error) {
	info, _, err := d.findShell(req.ID, req.LocationDirectory, true)
	if err != nil {
		if d.Jobs != nil {
			snap, cancelErr := d.Jobs.Cancel(string(req.ID))
			if cancelErr == nil {
				contract.PublishLocatedEvent("shell.deleted", snap.CWD, map[string]any{"id": req.ID})
				return &contract.ShellRemoveResponse{}, nil
			}
			if errors.Is(cancelErr, jobs.ErrNotFound) {
				if _, ok := d.Jobs.GetEvicted(string(req.ID)); ok {
					return &contract.ShellRemoveResponse{}, nil
				}
			}
		}
		return nil, err
	}
	contract.PublishLocatedEvent("shell.deleted", info.Cwd, map[string]any{"id": req.ID})
	return &contract.ShellRemoveResponse{}, nil
}
