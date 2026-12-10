package contractimpl

import (
	"context"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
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
	info   contract.ShellInfo
	output shellCapture
	cancel context.CancelFunc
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
	shell := strings.TrimSpace(agentConfig().Shell.Command)
	if shell == "" {
		shell = "sh"
	}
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
	cmd := exec.CommandContext(ctx, shell, "-c", command)
	cmd.Dir = row.Directory
	cmd.WaitDelay = time.Second
	platform.DetachProcessGroup(cmd)
	cmd.Cancel = func() error { return platform.TerminateProcessGroup(cmd, 200*time.Millisecond) }
	stamp := time.Now().UnixMilli()
	run := &shellExecution{cancel: cancel, info: contract.ShellInfo{ID: contract.ShellID(key), Command: command, Cwd: row.Directory, Shell: shell, Status: "running", Time: contract.ShellInfoTime{Started: float64(stamp)}, Metadata: map[string]contract.JSONValue{"sessionID": {Value: id}}}}
	cmd.Stdout, cmd.Stderr = &run.output, &run.output
	d.Runs.mu.Lock()
	if _, exists := d.Runs.shells[key]; exists || len(d.Runs.shells) >= 64 {
		d.Runs.mu.Unlock()
		cancel()
		return nil, huma.Error409Conflict("duplicate shell ID or shell capacity reached")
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
	d.Runs.mu.Lock()
	for _, run := range d.Runs.shells {
		if run.info.Cwd == dir && run.info.Status == "running" {
			data = append(data, run.info)
		}
	}
	d.Runs.mu.Unlock()
	return &contract.ShellListResponse{Body: contract.ShellListResponseBody{Data: data, Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)}}}, nil
}
func (d Deps) shellOutput(req *contract.ShellOutputRequest) (any, error) {
	info, run, err := d.findShell(req.ID, req.LocationDirectory, false)
	if err != nil {
		return nil, err
	}
	cursor, limit := int64(0), int64(65536)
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
	return &contract.ShellOutputResponse{Body: contract.ShellOutputResponseBody{Data: run.output.output(cursor, limit), Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(info.Cwd)}}}, nil
}
func (d Deps) shellRemove(req *contract.ShellRemoveRequest) (any, error) {
	info, _, err := d.findShell(req.ID, req.LocationDirectory, true)
	if err != nil {
		return nil, err
	}
	contract.PublishLocatedEvent("shell.deleted", info.Cwd, map[string]any{"id": req.ID})
	return &contract.ShellRemoveResponse{}, nil
}
