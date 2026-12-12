package contractimpl

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"auth/api/contract"
	"auth/internal/host/platform"
	"auth/internal/workspace/jobs"
)

const (
	shellTestTimeout     = 8 * time.Second
	shellTestReadyWait   = 4 * time.Second
	shellTestBasicMarker = "PINECODE_SHELL_OK"
	shellTestUTF8Marker  = "中文编码测试"
	shellTestPTYReady    = "PINECODE_PTY_READY"
	shellTestPTYToken    = "pinecode-pty-ok"
	shellTestOutputLimit = 8 * 1024
)

var ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func (d Deps) configShellTest(ctx context.Context, req *contract.ConfigShellTestRequest) (any, error) {
	if req == nil {
		return nil, humaBadRequest("invalid shell test request")
	}
	mode := strings.TrimSpace(req.Body.Mode)
	if mode == "" {
		mode = "all"
	}
	if mode != "basic" && mode != "pty" && mode != "all" {
		return nil, humaBadRequest("mode must be one of basic, pty, all")
	}

	requested := strings.TrimSpace(req.Body.Shell)
	if requested == "" {
		requested = strings.TrimSpace(agentConfig().Shell.Command)
	}
	resolved := platform.ResolveShell(requested)

	// Match metadata (friendly name, portable, acceptable) from AvailableShells.
	shellName := filepath.Base(resolved.Path)
	if shellName == "" || shellName == "." {
		shellName = string(resolved.Kind)
	}
	portable := false
	acceptable := true
	for _, opt := range platform.AvailableShells(requested) {
		if strings.EqualFold(opt.Path, resolved.Path) || (opt.Name != "" && strings.EqualFold(opt.Name, requested)) {
			shellName = opt.Name
			portable = opt.Portable
			acceptable = opt.Acceptable
			break
		}
	}

	cwd := strings.TrimSpace(d.Directory)
	res := contract.ConfigShellTestResult{
		HostOS:     runtime.GOOS,
		ShellKind:  string(resolved.Kind),
		ShellName:  shellName,
		ShellPath:  resolved.Path,
		Portable:   portable,
		Acceptable: acceptable,
	}

	if mode == "basic" || mode == "all" {
		check := runBasicShellCheck(ctx, resolved, cwd)
		res.Basic = &check
	}
	if mode == "pty" || mode == "all" {
		check := runPTYShellCheck(ctx, resolved, cwd)
		res.PTY = &check
	}

	return &contract.ConfigShellTestResponse{Body: res}, nil
}

func basicShellTestCommand(kind platform.ShellKind) string {
	switch kind {
	case platform.ShellPwsh, platform.ShellPowerShell:
		return fmt.Sprintf("Write-Output '%s'; Write-Output 'UTF8:%s'", shellTestBasicMarker, shellTestUTF8Marker)
	case platform.ShellCmd:
		return fmt.Sprintf("chcp 65001 >nul 2>&1 & echo %s & echo UTF8:%s", shellTestBasicMarker, shellTestUTF8Marker)
	default:
		return fmt.Sprintf("printf '%s\\nUTF8:%s\\n'", shellTestBasicMarker, shellTestUTF8Marker)
	}
}

func ptyShellTestCommand(kind platform.ShellKind) string {
	switch kind {
	case platform.ShellPwsh, platform.ShellPowerShell:
		return fmt.Sprintf(
			"if (-not [Console]::IsInputRedirected) { Write-Output '%s'; $ans = [Console]::ReadLine(); Write-Output ('GOT:' + $ans); Write-Output 'UTF8:%s' } else { Write-Output 'NOT_TTY'; exit 1 }",
			shellTestPTYReady, shellTestUTF8Marker,
		)
	case platform.ShellCmd:
		return fmt.Sprintf(
			"chcp 65001 >nul 2>&1 & echo %s & set /p ans= & call echo GOT:%%ans%% & echo UTF8:%s",
			shellTestPTYReady, shellTestUTF8Marker,
		)
	default:
		// POSIX-portable across bash, zsh, dash, ash, busybox sh (avoid `read -p`,
		// which is the coprocess flag in zsh).
		return fmt.Sprintf(
			"if [ -t 0 ]; then printf '%s\\n'; IFS= read -r ans; printf 'GOT:%%s\\nUTF8:%s\\n' \"$ans\"; else printf 'NOT_TTY\\n'; exit 1; fi",
			shellTestPTYReady, shellTestUTF8Marker,
		)
	}
}

func runBasicShellCheck(parentCtx context.Context, shell platform.Shell, cwd string) contract.ConfigShellTestCheck {
	started := time.Now()
	ctx, cancel := context.WithTimeout(parentCtx, shellTestTimeout)
	defer cancel()

	buf := jobs.NewOutputBuffer(shellTestOutputLimit)
	runner := jobs.PipeRunner{}
	handle, err := runner.Start(ctx, jobs.RunSpec{
		Shell:   shell,
		Command: basicShellTestCommand(shell.Kind),
		CWD:     cwd,
	}, buf)
	if err != nil {
		return contract.ConfigShellTestCheck{
			OK:         false,
			DurationMS: time.Since(started).Milliseconds(),
			ExitCode:   -1,
			Error:      err.Error(),
		}
	}

	exitCode, waitErr := waitHandleWithContext(ctx, handle)
	_ = handle.Close()
	buf.Close()

	output := cleanShellTestOutput(buf.Tail(shellTestOutputLimit))
	utf8OK := strings.Contains(output, "UTF8:"+shellTestUTF8Marker)
	markerOK := strings.Contains(output, shellTestBasicMarker)

	check := contract.ConfigShellTestCheck{
		DurationMS: time.Since(started).Milliseconds(),
		ExitCode:   exitCode,
		UTF8OK:     utf8OK,
		Output:     output,
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		check.Error = "basic shell probe timed out"
	case waitErr != nil:
		check.Error = waitErr.Error()
	case exitCode != 0:
		check.Error = fmt.Sprintf("shell exited with code %d", exitCode)
	case !markerOK:
		check.Error = "expected output marker missing"
	default:
		check.OK = utf8OK
		if !utf8OK {
			check.Error = "UTF-8 output verification failed"
		}
	}
	return check
}

func runPTYShellCheck(parentCtx context.Context, shell platform.Shell, cwd string) contract.ConfigShellTestCheck {
	started := time.Now()
	ctx, cancel := context.WithTimeout(parentCtx, shellTestTimeout)
	defer cancel()

	buf := jobs.NewOutputBuffer(shellTestOutputLimit)
	runner := jobs.PTYRunner{}
	handle, err := runner.Start(ctx, jobs.RunSpec{
		Shell:   shell,
		Command: ptyShellTestCommand(shell.Kind),
		CWD:     cwd,
		PTY:     true,
		Cols:    80,
		Rows:    24,
	}, buf)
	if err != nil {
		isTTY := false
		interactiveOK := false
		return contract.ConfigShellTestCheck{
			OK:            false,
			DurationMS:    time.Since(started).Milliseconds(),
			ExitCode:      -1,
			IsTTY:         &isTTY,
			InteractiveOK: &interactiveOK,
			Error:         err.Error(),
		}
	}

	interactive, _ := handle.(jobs.InteractiveHandle)

	type waitResult struct {
		exitCode int
		err      error
	}
	waitCh := make(chan waitResult, 1)
	go func() {
		code, wErr := handle.Wait()
		// Close buf as soon as the process exits (and its read loop has drained)
		// so buf.WaitChange wakes immediately instead of stalling for readyCtx.
		buf.Close()
		waitCh <- waitResult{exitCode: code, err: wErr}
	}()

	// Wait until READY marker appears (or process exits / timeout expires), then
	// submit the interactive token through PTY stdin.
	readyCtx, readyCancel := context.WithTimeout(ctx, shellTestReadyWait)
	sentInput := false
	var inputErr error
	var cursor int64
	for {
		chunk, next, _, _ := buf.ReadFrom(cursor, shellTestOutputLimit)
		cursor = next
		_ = chunk
		current := cleanShellTestOutput(buf.Tail(shellTestOutputLimit))
		if strings.Contains(current, shellTestPTYReady) {
			if interactive != nil {
				inputErr = interactive.WriteInput([]byte(shellTestPTYToken + "\r"))
				sentInput = inputErr == nil
			}
			break
		}
		if strings.Contains(current, "NOT_TTY") {
			break
		}
		select {
		case res := <-waitCh:
			// Put result back so final collection handles it uniformly.
			waitCh <- res
			goto collect
		default:
		}
		if !buf.WaitChange(readyCtx, cursor) {
			break
		}
	}
collect:
	readyCancel()

	var (
		exitCode int
		waitErr  error
	)
	select {
	case res := <-waitCh:
		exitCode = res.exitCode
		waitErr = res.err
	case <-ctx.Done():
		_ = handle.Terminate(500 * time.Millisecond)
		res := <-waitCh
		exitCode = res.exitCode
		waitErr = ctx.Err()
	}
	_ = handle.Close()
	buf.Close()

	output := cleanShellTestOutput(buf.Tail(shellTestOutputLimit))
	isTTY := strings.Contains(output, shellTestPTYReady) && !strings.Contains(output, "NOT_TTY")
	interactiveOK := sentInput && strings.Contains(output, "GOT:"+shellTestPTYToken)
	utf8OK := strings.Contains(output, "UTF8:"+shellTestUTF8Marker)

	check := contract.ConfigShellTestCheck{
		DurationMS:    time.Since(started).Milliseconds(),
		ExitCode:      exitCode,
		IsTTY:         &isTTY,
		InteractiveOK: &interactiveOK,
		UTF8OK:        utf8OK,
		Output:        output,
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		check.Error = "PTY interactive probe timed out"
	case inputErr != nil:
		check.Error = fmt.Sprintf("write PTY input: %v", inputErr)
	case waitErr != nil:
		check.Error = waitErr.Error()
	case !isTTY:
		check.Error = "stdin was not attached to a TTY"
	case !interactiveOK:
		check.Error = "interactive input round-trip marker missing"
	case exitCode != 0:
		check.Error = fmt.Sprintf("PTY shell exited with code %d", exitCode)
	case !utf8OK:
		check.Error = "UTF-8 output verification failed"
	default:
		check.OK = true
	}
	return check
}

func waitHandleWithContext(ctx context.Context, handle jobs.ProcessHandle) (int, error) {
	type res struct {
		code int
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		code, err := handle.Wait()
		ch <- res{code: code, err: err}
	}()
	select {
	case r := <-ch:
		return r.code, r.err
	case <-ctx.Done():
		_ = handle.Terminate(500 * time.Millisecond)
		r := <-ch
		return r.code, ctx.Err()
	}
}

func cleanShellTestOutput(raw string) string {
	stripped := ansiEscapePattern.ReplaceAllString(raw, "")
	stripped = strings.ReplaceAll(stripped, "\r\n", "\n")
	stripped = strings.ReplaceAll(stripped, "\r", "")
	return strings.TrimSpace(stripped)
}
