package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	quickjs "github.com/go-quickjs/go-quickjs"

	piagent "github.com/PaienNate/pineagent"
	"github.com/PaienNate/pineagent/redact"
)

const (
	// DefaultTimeout is the wall-clock limit for a single `execute` script run.
	DefaultTimeout = 60 * time.Second
	// MaxTimeout caps per-call timeout overrides so a script cannot hang forever.
	MaxTimeout = 300 * time.Second
	// DefaultMemoryLimitBytes bounds the QuickJS heap per script run (64 MiB).
	DefaultMemoryLimitBytes int64 = 64 << 20
	// DefaultMaxCallDepth guards against JS recursion blowing the Go stack.
	DefaultMaxCallDepth = 512
	// DefaultStackSize bounds interpreter value stack slots.
	DefaultStackSize = 1 << 16
	// DefaultMaxConcurrentCalls caps in-flight Promise.all tool goroutines.
	DefaultMaxConcurrentCalls = 8
	// DefaultMaxToolCalls caps total inner tool calls in one script execution.
	DefaultMaxToolCalls = 64

	maxConsoleBytes    = 256 * 1024
	maxRecordedImages  = 4
	maxInputFieldBytes = 512
)

// Options controls resource bounds, permission hooks, and live progress
// reporting for one Codemode sandbox execution.
type Options struct {
	Timeout            time.Duration
	MemoryLimitBytes   int64
	MaxCallDepth       int
	StackSize          int
	MaxConcurrentCalls int
	MaxToolCalls       int
	ParentCallID       string
	BeforeCall         func(ctx context.Context, call piagent.ToolCall, args json.RawMessage) error
	OnProgress         func(details map[string]any)
}

func (o Options) withDefaults() Options {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.Timeout > MaxTimeout {
		o.Timeout = MaxTimeout
	}
	if o.MemoryLimitBytes <= 0 {
		o.MemoryLimitBytes = DefaultMemoryLimitBytes
	}
	if o.MaxCallDepth <= 0 {
		o.MaxCallDepth = DefaultMaxCallDepth
	}
	if o.StackSize <= 0 {
		o.StackSize = DefaultStackSize
	}
	if o.MaxConcurrentCalls <= 0 {
		o.MaxConcurrentCalls = DefaultMaxConcurrentCalls
	}
	if o.MaxToolCalls <= 0 {
		o.MaxToolCalls = DefaultMaxToolCalls
	}
	return o
}

// CallRecord matches the `metadata.toolCalls[]` shape expected by
// `ui/packages/session-ui/src/timeline-next/codemode.ts`.
type CallRecord struct {
	Tool   string         `json:"tool"`
	Status string         `json:"status"`
	Input  map[string]any `json:"input,omitempty"`
}

// RunResult is the aggregated output and telemetry of one sandbox script run.
type RunResult struct {
	Output    string
	Error     string
	ToolCalls []CallRecord
	Files     []map[string]any
	Images    []piagent.ImageContent
}

// Run executes an async ES2023 JavaScript script inside a fresh, zero-I/O
// QuickJS runtime with only the catalog's tools and `console` exposed.
func Run(ctx context.Context, catalog *Catalog, code string, opts Options) RunResult {
	opts = opts.withDefaults()
	trimmedCode := strings.TrimSpace(code)
	if trimmedCode == "" {
		return RunResult{Error: "code is required"}
	}

	runCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	// Pure interpreter mode (never WithJIT): deterministic across all OS/arch
	// targets and avoids allocating executable memory for short glue scripts.
	rt := quickjs.New(
		quickjs.WithMemoryLimit(opts.MemoryLimitBytes),
		quickjs.WithMaxCallDepth(opts.MaxCallDepth),
		quickjs.WithStackSize(opts.StackSize),
		quickjs.WithoutCodeGeneration(),
	)
	defer func() {
		_ = rt.Close()
	}()

	state := &sandboxState{
		runCtx:  runCtx,
		opts:    opts,
		sem:     make(chan struct{}, opts.MaxConcurrentCalls),
		redacts: redact.Default(),
	}

	if err := bindConsole(rt, state); err != nil {
		return RunResult{Error: fmt.Sprintf("bind console: %v", err)}
	}
	if err := bindCatalog(rt, catalog, state); err != nil {
		return RunResult{Error: fmt.Sprintf("bind tools: %v", err)}
	}

	wrapped := wrapAsyncScript(rt, trimmedCode)
	val, err := rt.EvalContext(runCtx, wrapped)
	if err == nil {
		val, err = val.Await(runCtx)
	}
	// Capture context state BEFORE calling cancel() so script-thrown JS errors
	// are not misclassified as context cancellation.
	runCtxErr := runCtx.Err()

	// Cancel runCtx before reading final state so any background goroutines
	// still finishing are signalled promptly, then wait for them to settle.
	cancel()
	state.wg.Wait()

	result := state.snapshotResult()
	if err != nil {
		result.Error = formatSandboxError(runCtxErr, err, opts.Timeout)
		// Preserve any console logs printed before the error so the model can debug.
		if logs := state.logsText(); logs != "" {
			result.Output = state.redacts.RedactString(logs)
		}
		return result
	}

	result.Output = state.redacts.RedactString(combineOutput(state.logsText(), formatReturnValue(val)))
	return result
}

type sandboxState struct {
	runCtx  context.Context
	opts    Options
	sem     chan struct{}
	seqMu   sync.Mutex
	wg      sync.WaitGroup
	redacts *redact.Redactor

	mu          sync.Mutex
	calls       []CallRecord
	files       []map[string]any
	images      []piagent.ImageContent
	logs        strings.Builder
	logTruncate bool
	callSeq     int
}

func (s *sandboxState) appendLog(level string, args []quickjs.Value) {
	parts := make([]string, 0, len(args))
	for _, arg := range args {
		parts = append(parts, formatConsoleArg(arg))
	}
	line := strings.Join(parts, " ")
	if level != "log" && level != "info" {
		line = "[" + level + "] " + line
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logs.Len() >= maxConsoleBytes {
		s.logTruncate = true
		return
	}
	if s.logs.Len() > 0 {
		s.logs.WriteByte('\n')
	}
	remaining := maxConsoleBytes - s.logs.Len()
	if len(line) > remaining {
		s.logs.WriteString(line[:remaining])
		s.logTruncate = true
		return
	}
	s.logs.WriteString(line)
}

func (s *sandboxState) logsText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.logs.String()
	if s.logTruncate {
		out += "\n...[console output truncated]"
	}
	return out
}

func (s *sandboxState) beginCall(displayTool string, input map[string]any) (int, int, error) {
	s.mu.Lock()
	if s.callSeq >= s.opts.MaxToolCalls {
		s.mu.Unlock()
		return -1, 0, fmt.Errorf("codemode script exceeded max tool call limit (%d)", s.opts.MaxToolCalls)
	}
	s.callSeq++
	seq := s.callSeq
	idx := len(s.calls)
	s.calls = append(s.calls, CallRecord{
		Tool:   displayTool,
		Status: "running",
		Input:  compactInputMap(input, s.redacts),
	})
	progress := s.buildDetailsLocked(false)
	s.mu.Unlock()

	if s.opts.OnProgress != nil {
		s.opts.OnProgress(progress)
	}
	return idx, seq, nil
}

func (s *sandboxState) finishCall(idx int, status string, files []map[string]any, images []piagent.ImageContent) {
	s.mu.Lock()
	if idx >= 0 && idx < len(s.calls) {
		s.calls[idx].Status = status
	}
	if len(files) > 0 {
		s.files = append(s.files, files...)
	}
	for _, img := range images {
		if len(s.images) >= maxRecordedImages {
			break
		}
		s.images = append(s.images, img)
	}
	progress := s.buildDetailsLocked(false)
	s.mu.Unlock()

	if s.opts.OnProgress != nil {
		s.opts.OnProgress(progress)
	}
}

func (s *sandboxState) buildDetailsLocked(errored bool) map[string]any {
	callsCopy := make([]CallRecord, len(s.calls))
	copy(callsCopy, s.calls)
	details := map[string]any{
		"toolCalls": callsCopy,
	}
	if len(s.files) > 0 {
		filesCopy := make([]map[string]any, len(s.files))
		for i, f := range s.files {
			filesCopy[i] = maps.Clone(f)
		}
		details["files"] = filesCopy
	}
	if errored {
		details["error"] = true
	}
	return details
}

func (s *sandboxState) snapshotResult() RunResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	callsCopy := make([]CallRecord, len(s.calls))
	copy(callsCopy, s.calls)

	var filesCopy []map[string]any
	if len(s.files) > 0 {
		filesCopy = make([]map[string]any, len(s.files))
		for i, f := range s.files {
			filesCopy[i] = maps.Clone(f)
		}
	}

	var imagesCopy []piagent.ImageContent
	if len(s.images) > 0 {
		imagesCopy = make([]piagent.ImageContent, len(s.images))
		copy(imagesCopy, s.images)
	}

	return RunResult{
		ToolCalls: callsCopy,
		Files:     filesCopy,
		Images:    imagesCopy,
	}
}

func bindConsole(rt *quickjs.Runtime, state *sandboxState) error {
	consoleObj := rt.NewObject()
	for _, level := range []string{"log", "info", "warn", "error"} {
		lvl := level
		if err := consoleObj.Set(lvl, func(args ...quickjs.Value) {
			state.appendLog(lvl, args)
		}); err != nil {
			return err
		}
	}
	return rt.Set("console", consoleObj)
}

func bindCatalog(rt *quickjs.Runtime, catalog *Catalog, state *sandboxState) error {
	toolsObj := rt.NewObject()
	mcpObj := rt.NewObject()
	mcpNamespaces := make(map[string]quickjs.Value)

	// Track occupied top-level names so built-ins never collide with MCP namespaces.
	topOccupied := make(map[string]bool)
	for k := range jsReservedGlobals {
		topOccupied[k] = true
	}

	if catalog != nil {
		for _, entry := range catalog.Entries() {
			fn := makeToolBridgeFunc(rt, entry, state)

			if err := toolsObj.Set(SanitizeJSIdent(entry.RawName, "tool"), fn); err != nil {
				return err
			}

			if entry.Namespace != "" {
				nsObj, ok := mcpNamespaces[entry.JSNamespace]
				if !ok {
					nsObj = rt.NewObject()
					mcpNamespaces[entry.JSNamespace] = nsObj
					if err := mcpObj.Set(entry.JSNamespace, nsObj); err != nil {
						return err
					}
				}
				if err := nsObj.Set(entry.JSMethod, fn); err != nil {
					return err
				}
			} else if !topOccupied[entry.JSMethod] {
				topOccupied[entry.JSMethod] = true
				if err := rt.Set(entry.JSMethod, fn); err != nil {
					return err
				}
			}
		}

		// Expose convenient top-level aliases for MCP namespaces when unambiguous
		// (e.g. `await github.list_issues({})` in addition to `mcp.github.list_issues({})`).
		for nsName, nsObj := range mcpNamespaces {
			if !topOccupied[nsName] {
				topOccupied[nsName] = true
				if err := rt.Set(nsName, nsObj); err != nil {
					return err
				}
			}
		}
	}

	if err := rt.Set("tools", toolsObj); err != nil {
		return err
	}
	return rt.Set("mcp", mcpObj)
}

func makeToolBridgeFunc(rt *quickjs.Runtime, entry ToolEntry, state *sandboxState) func(args ...quickjs.Value) quickjs.Value {
	return func(args ...quickjs.Value) quickjs.Value {
		// Decode JS arguments synchronously on the runtime goroutine before
		// spawning any background worker.
		rawArgs, inputMap, decodeErr := decodeToolArguments(args)
		if decodeErr != nil {
			p := rt.NewPromise()
			p.RejectError(decodeErr)
			return p.Value()
		}

		state.wg.Add(1)
		return rt.Go(func(_ context.Context) (result any, retErr error) {
			defer state.wg.Done()
			defer func() {
				if r := recover(); r != nil {
					retErr = fmt.Errorf("tool %s panicked: %v", entry.DisplayTool, r)
				}
			}()

			return executeInnerTool(state, entry, rawArgs, inputMap)
		})
	}
}

func executeInnerTool(state *sandboxState, entry ToolEntry, rawArgs json.RawMessage, inputMap map[string]any) (any, error) {
	idx, seq, err := state.beginCall(entry.DisplayTool, inputMap)
	if err != nil {
		return nil, err
	}

	// Respect bounded concurrency.
	select {
	case state.sem <- struct{}{}:
		defer func() { <-state.sem }()
	case <-state.runCtx.Done():
		state.finishCall(idx, "error", nil, nil)
		return nil, state.runCtx.Err()
	}

	// Serialize sequential / mutating tools inside the same script run so
	// Promise.all([edit(...), edit(...)]) or concurrent shell calls never race.
	if entry.Tool.ExecutionMode() != piagent.ToolExecutionParallel {
		state.seqMu.Lock()
		defer state.seqMu.Unlock()
		if err := state.runCtx.Err(); err != nil {
			state.finishCall(idx, "error", nil, nil)
			return nil, err
		}
	}

	callID := fmt.Sprintf("cm_%d", seq)
	if state.opts.ParentCallID != "" {
		callID = fmt.Sprintf("%s:%d", state.opts.ParentCallID, seq)
	}
	subCall := piagent.ToolCall{
		ID:        callID,
		Name:      entry.Tool.Name(),
		Arguments: rawArgs,
	}

	if state.opts.BeforeCall != nil {
		if err := state.opts.BeforeCall(state.runCtx, subCall, rawArgs); err != nil {
			state.finishCall(idx, "error", nil, nil)
			return nil, err
		}
	}

	prepared := entry.Tool.PrepareArguments(rawArgs)
	res, err := entry.Tool.Execute(state.runCtx, subCall, prepared, nil)
	if err != nil {
		state.finishCall(idx, "error", nil, nil)
		return nil, err
	}

	text, images := extractContent(res.Content)
	text = state.redacts.RedactString(text)
	files := extractDetailFiles(res.Details)

	if res.IsError {
		state.finishCall(idx, "error", files, images)
		msg := strings.TrimSpace(text)
		if msg == "" {
			msg = entry.DisplayTool + " failed"
		}
		return nil, errors.New(msg)
	}

	state.finishCall(idx, "completed", files, images)
	return parseToolReturnValue(text), nil
}

func decodeToolArguments(args []quickjs.Value) (json.RawMessage, map[string]any, error) {
	if len(args) == 0 || args[0].IsUndefined() || args[0].IsNull() {
		return json.RawMessage(`{}`), map[string]any{}, nil
	}
	var decoded any
	if err := args[0].Decode(&decoded); err != nil {
		return nil, nil, fmt.Errorf("invalid tool arguments: %w", err)
	}
	if decoded == nil {
		return json.RawMessage(`{}`), map[string]any{}, nil
	}
	obj, ok := decoded.(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("tool arguments must be an object, got %T", decoded)
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal tool arguments: %w", err)
	}
	return encoded, obj, nil
}

func extractContent(items []piagent.Content) (string, []piagent.ImageContent) {
	var textParts []string
	var images []piagent.ImageContent
	for _, item := range items {
		switch c := item.(type) {
		case piagent.TextContent:
			if c.Text != "" {
				textParts = append(textParts, c.Text)
			}
		case *piagent.TextContent:
			if c != nil && c.Text != "" {
				textParts = append(textParts, c.Text)
			}
		case piagent.ImageContent:
			images = append(images, c)
		case *piagent.ImageContent:
			if c != nil {
				images = append(images, *c)
			}
		}
	}
	return strings.Join(textParts, "\n"), images
}

func extractDetailFiles(raw json.RawMessage) []map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	rawFiles, ok := obj["files"].([]any)
	if !ok || len(rawFiles) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(rawFiles))
	for _, item := range rawFiles {
		if m, ok := item.(map[string]any); ok {
			if filePath, _ := m["file"].(string); filePath != "" {
				out = append(out, m)
			}
		}
	}
	return out
}

// parseToolReturnValue automatically parses JSON objects/arrays returned by
// tools (common for MCP servers) into native Go values so QuickJS hands the
// script structured JS objects/arrays instead of forcing manual JSON.parse.
// Plain text results (such as file contents or shell stdout) stay strings.
func parseToolReturnValue(text string) any {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) >= 2 && ((trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}') || (trimmed[0] == '[' && trimmed[len(trimmed)-1] == ']')) {
		var parsed any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			return parsed
		}
	}
	return text
}

func wrapAsyncScript(rt *quickjs.Runtime, code string) string {
	exprCandidate := "(async () => {\n\"use strict\";\nreturn (\n" + code + "\n);\n})()"
	if rt.CheckSyntax(exprCandidate) == nil {
		return exprCandidate
	}
	return "(async () => {\n\"use strict\";\n" + code + "\n})()"
}

func formatConsoleArg(v quickjs.Value) string {
	switch {
	case v.IsUndefined():
		return "undefined"
	case v.IsNull():
		return "null"
	case v.IsString():
		return v.String()
	case v.IsObject() || v.IsArray():
		var decoded any
		if err := v.Decode(&decoded); err == nil {
			if b, err := json.Marshal(decoded); err == nil {
				return string(b)
			}
		}
	}
	return v.String()
}

func formatReturnValue(v quickjs.Value) string {
	if v.IsUndefined() {
		return ""
	}
	if v.IsNull() {
		return "null"
	}
	if v.IsString() {
		return v.String()
	}
	var decoded any
	if err := v.Decode(&decoded); err == nil {
		if encoded, err := json.Marshal(decoded); err == nil {
			return string(encoded)
		}
	}
	return v.String()
}

func combineOutput(logs, ret string) string {
	switch {
	case logs != "" && ret != "":
		return logs + "\n" + ret
	case ret != "":
		return ret
	case logs != "":
		return logs
	default:
		return ""
	}
}

func formatSandboxError(runCtxErr, err error, timeout time.Duration) string {
	switch {
	case errors.Is(err, quickjs.ErrMemoryLimit):
		return "codemode script exceeded memory limit"
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(runCtxErr, context.DeadlineExceeded):
		return fmt.Sprintf("codemode script timed out after %s", timeout.Round(time.Second))
	case errors.Is(err, context.Canceled) || errors.Is(runCtxErr, context.Canceled):
		return "codemode script was cancelled"
	default:
		return err.Error()
	}
}

func compactInputMap(input map[string]any, r *redact.Redactor) map[string]any {
	if len(input) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(input))
	for k, v := range input {
		switch val := v.(type) {
		case string:
			redacted := r.RedactString(val)
			if len(redacted) > maxInputFieldBytes {
				redacted = redacted[:maxInputFieldBytes] + "…"
			}
			out[k] = redacted
		case bool, float64, int, int64:
			out[k] = val
		default:
			encoded, err := json.Marshal(val)
			if err != nil {
				continue
			}
			redacted := r.RedactString(string(encoded))
			if len(redacted) > maxInputFieldBytes {
				out[k] = redacted[:maxInputFieldBytes] + "…"
			} else {
				var clean any
				if err := json.Unmarshal([]byte(redacted), &clean); err == nil {
					out[k] = clean
				} else {
					out[k] = redacted
				}
			}
		}
	}
	return out
}
