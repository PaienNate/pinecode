package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"auth/internal/workspace/jobs"
	"auth/internal/workspace/tooling"
)

const (
	defaultJobReadBytes = 64 * 1024
	maxJobReadBytes     = 256 * 1024
	maxJobWaitMS        = 30_000
)

type jobArguments struct {
	Action         string `json:"action"`
	JobID          string `json:"job_id"`
	Offset         int64  `json:"offset"`
	MaxBytes       int    `json:"max_bytes"`
	WaitMS         int    `json:"wait_ms"`
	WaitForPattern string `json:"wait_for_pattern"`
	Input          string `json:"input"`
	Submit         bool   `json:"submit"`
	Cols           int    `json:"cols"`
	Rows           int    `json:"rows"`
}

// JobTool inspects and controls background shell jobs owned by the current session.
func JobTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "job",
			Description: "Inspect, read incremental output from, interact with (for PTY jobs), or stop background shell jobs belonging to the current session. " +
				"Use action=\"list\" to see active/recent jobs, action=\"output\" with job_id (and optional offset, wait_ms, wait_for_pattern) to read logs, " +
				"action=\"input\" (with input and optional submit=true to append carriage return) or action=\"resize\" (cols/rows) for interactive PTY jobs, " +
				"or action=\"stop\" with job_id to terminate a running job and its child process tree.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"enum":        []any{"list", "output", "input", "resize", "stop"},
						"description": "Operation to perform: list, output, input, resize, or stop.",
					},
					"job_id": map[string]any{
						"type":        "string",
						"description": "Target background job ID (required for output, input, resize, and stop).",
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Byte offset cursor to read from (for action=output). Defaults to 0.",
					},
					"max_bytes": map[string]any{
						"type":        "integer",
						"description": "Maximum bytes to return in one read (default 65536, max 262144).",
					},
					"wait_ms": map[string]any{
						"type":        "integer",
						"description": "Optional milliseconds to wait for new output or wait_for_pattern (max 30000).",
					},
					"wait_for_pattern": map[string]any{
						"type":        "string",
						"description": "Optional regular expression to wait for in output (e.g. 'listening on|ready').",
					},
					"input": map[string]any{
						"type":        "string",
						"description": "Text or control sequence to write to a running PTY job's stdin (for action=input).",
					},
					"submit": map[string]any{
						"type":        "boolean",
						"description": "When true with action=input, appends a carriage return (\\r) to submit the line.",
					},
					"cols": map[string]any{
						"type":        "integer",
						"description": "Target terminal width in columns (for action=resize).",
					},
					"rows": map[string]any{
						"type":        "integer",
						"description": "Target terminal height in rows (for action=resize).",
					},
				},
				"required": []any{"action"},
			},
		},
		RequiresPermission: false,
		Execute:            executeJob,
	}
}

func executeJob(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	if env == nil || env.Jobs == nil {
		return "", errors.New("background job manager is not available")
	}

	var args jobArguments
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("parse args: %w", err)
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	env.SetDetail("action", action)

	switch action {
	case "list":
		return executeJobList(env)
	case "output":
		return executeJobOutput(ctx, args, env)
	case "input":
		return executeJobInput(args, env)
	case "resize":
		return executeJobResize(args, env)
	case "stop":
		return executeJobStop(args, env)
	default:
		return "", fmt.Errorf("unsupported action %q (expected list, output, input, resize, or stop)", args.Action)
	}
}

func executeJobList(env *tooling.Env) (string, error) {
	items := env.Jobs.List(jobs.ListFilter{SessionID: env.SessionID})
	env.SetDetail("count", len(items))
	if len(items) == 0 {
		return "No background jobs in this session.", nil
	}

	var b strings.Builder
	now := time.Now()
	for i, item := range items {
		if i > 0 {
			b.WriteByte('\n')
		}
		elapsed := now.Sub(item.StartedAt)
		if !item.EndedAt.IsZero() {
			elapsed = item.EndedAt.Sub(item.StartedAt)
		}
		elapsed = elapsed.Round(100 * time.Millisecond)
		mode := ""
		if item.PTY {
			mode = " pty"
		}
		if item.Status == jobs.StatusRunning {
			fmt.Fprintf(&b, "- %s [running%s] elapsed=%s output=%dB cmd=%q",
				item.ID, mode, elapsed, item.OutputBytes, trimJobCommand(item.Command))
		} else {
			fmt.Fprintf(&b, "- %s [%s%s exit=%d] duration=%s output=%dB cmd=%q",
				item.ID, item.Status, mode, item.ExitCode, elapsed, item.OutputBytes, trimJobCommand(item.Command))
		}
	}
	return b.String(), nil
}

func executeJobOutput(ctx context.Context, args jobArguments, env *tooling.Env) (string, error) {
	jobID := strings.TrimSpace(args.JobID)
	if jobID == "" {
		return "", errors.New("job_id is required for action=output")
	}
	env.SetDetail("jobID", jobID)

	maxBytes := args.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultJobReadBytes
	}
	if maxBytes > maxJobReadBytes {
		maxBytes = maxJobReadBytes
	}
	waitMS := args.WaitMS
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS > maxJobWaitMS {
		waitMS = maxJobWaitMS
	}

	res, err := env.Jobs.ReadOutput(
		ctx,
		env.SessionID,
		jobID,
		args.Offset,
		maxBytes,
		time.Duration(waitMS)*time.Millisecond,
		args.WaitForPattern,
	)
	if err != nil {
		if errors.Is(err, jobs.ErrNotFound) {
			if ev, ok := env.Jobs.GetEvicted(jobID); ok && (env.SessionID == "" || ev.SessionID == env.SessionID) {
				return fmt.Sprintf("Job %s already finished (%s, exit=%d) and its output buffer was cleaned up. Command: %q",
					ev.ID, ev.Status, ev.ExitCode, trimJobCommand(ev.Command)), nil
			}
		}
		return "", err
	}

	env.SetDetail("status", res.Job.Status)
	env.SetDetail("nextOffset", res.NextOffset)

	var b strings.Builder
	if res.Job.Status == jobs.StatusRunning {
		fmt.Fprintf(&b, "job_id=%s status=running offset=%d..%d total=%dB",
			res.Job.ID, res.Offset, res.NextOffset, res.TotalBytes)
	} else {
		fmt.Fprintf(&b, "job_id=%s status=%s exit=%d offset=%d..%d total=%dB",
			res.Job.ID, res.Job.Status, res.Job.ExitCode, res.Offset, res.NextOffset, res.TotalBytes)
	}
	if res.Truncated {
		b.WriteString(" truncated=true")
	}
	if args.WaitForPattern != "" {
		fmt.Fprintf(&b, " pattern_matched=%v", res.Matched)
	}
	if res.WaitExpired {
		b.WriteString(" wait_expired=true")
	}
	if res.Output == "" {
		b.WriteString("\n\n(no new output)")
	} else {
		b.WriteString("\n\n")
		b.WriteString(strings.TrimRight(res.Output, "\n"))
	}
	return b.String(), nil
}

func executeJobInput(args jobArguments, env *tooling.Env) (string, error) {
	jobID := strings.TrimSpace(args.JobID)
	if jobID == "" {
		return "", errors.New("job_id is required for action=input")
	}
	env.SetDetail("jobID", jobID)

	payload := args.Input
	if args.Submit {
		payload += "\r"
	}
	if payload == "" {
		return "", errors.New("input is required for action=input (or set submit=true)")
	}

	snap, err := env.Jobs.WriteInput(env.SessionID, jobID, []byte(payload))
	if err != nil {
		return "", err
	}
	env.SetDetail("status", snap.Status)
	return fmt.Sprintf("Sent %d bytes to PTY job %s (status=%s).", len(payload), snap.ID, snap.Status), nil
}

func executeJobResize(args jobArguments, env *tooling.Env) (string, error) {
	jobID := strings.TrimSpace(args.JobID)
	if jobID == "" {
		return "", errors.New("job_id is required for action=resize")
	}
	if args.Cols <= 0 || args.Rows <= 0 {
		return "", errors.New("cols and rows must be positive integers for action=resize")
	}
	env.SetDetail("jobID", jobID)

	snap, err := env.Jobs.Resize(env.SessionID, jobID, args.Cols, args.Rows)
	if err != nil {
		return "", err
	}
	env.SetDetail("status", snap.Status)
	return fmt.Sprintf("Resized PTY job %s to %dx%d.", snap.ID, args.Cols, args.Rows), nil
}

func executeJobStop(args jobArguments, env *tooling.Env) (string, error) {
	jobID := strings.TrimSpace(args.JobID)
	if jobID == "" {
		return "", errors.New("job_id is required for action=stop")
	}
	env.SetDetail("jobID", jobID)

	snap, err := env.Jobs.CancelForSession(env.SessionID, jobID)
	if err != nil {
		if errors.Is(err, jobs.ErrNotFound) {
			if ev, ok := env.Jobs.GetEvicted(jobID); ok && (env.SessionID == "" || ev.SessionID == env.SessionID) {
				return fmt.Sprintf("Job %s had already finished (%s, exit=%d).", ev.ID, ev.Status, ev.ExitCode), nil
			}
		}
		return "", err
	}
	env.SetDetail("status", snap.Status)
	return fmt.Sprintf("Stopped job %s (status=%s, exit=%d).", snap.ID, snap.Status, snap.ExitCode), nil
}

func trimJobCommand(cmd string) string {
	cmd = strings.TrimSpace(strings.ReplaceAll(cmd, "\n", " "))
	if len(cmd) <= 120 {
		return cmd
	}
	return cmd[:117] + "..."
}
