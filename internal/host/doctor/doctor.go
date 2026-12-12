// Package doctor probes what a configured model can actually do through
// PineCode's provider layer: streaming (with TTFT), system prompt adherence,
// single tool call, and parallel tool calls. Results are cached on disk so
// opening the Models screen shows capability badges without re-spending tokens.
package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"auth/internal/llm"
)

// Check identifiers in execution order.
const (
	CheckStreaming    = "streaming"
	CheckSystemPrompt = "system_prompt"
	CheckToolCall     = "tool_call"
	CheckParallel     = "parallel_tool_calls"
)

// Check is the outcome of one capability probe.
type Check struct {
	Name         string `json:"name"`
	OK           bool   `json:"ok"`
	Skipped      bool   `json:"skipped,omitempty"`
	Detail       string `json:"detail,omitempty"`
	LatencyMS    int64  `json:"latencyMS"`
	FirstTokenMS int64  `json:"firstTokenMS,omitempty"`
}

// Usage summarizes the tokens spent running the probe.
type Usage struct {
	InputTokens  int `json:"inputTokens"`
	OutputTokens int `json:"outputTokens"`
}

// Report is the full diagnostic report for one logical model ("<providerID>/<modelID>").
type Report struct {
	Model    string    `json:"model"`
	ProbedAt time.Time `json:"probedAt"`
	AllOK    bool      `json:"allOK"`
	Checks   []Check   `json:"checks"`
	Usage    Usage     `json:"usage"`
}

// Prober runs capability checks against a single llm.Provider.
type Prober struct {
	Provider llm.Provider
	Model    string
	IsACP    bool
	Timeout  time.Duration
}

// Run executes all checks in order; failures are recorded inside each Check
// rather than aborting the whole report.
func (p Prober) Run(ctx context.Context) Report {
	rep := Report{
		Model:    p.Model,
		ProbedAt: time.Now().UTC(),
		Checks:   make([]Check, 0, 4),
	}
	if p.IsACP {
		ctx = llm.WithConversation(ctx, llm.Conversation{
			SessionID: fmt.Sprintf("doctor_%d", time.Now().UnixNano()),
			CWD:       os.TempDir(),
			Mode:      "agent",
		})
	}

	add := func(c Check, inTok, outTok int) {
		rep.Checks = append(rep.Checks, c)
		rep.Usage.InputTokens += inTok
		rep.Usage.OutputTokens += outTok
	}

	add(p.checkStreaming(ctx))
	add(p.checkSystemPrompt(ctx))

	if p.IsACP {
		add(Check{
			Name:    CheckToolCall,
			OK:      true,
			Skipped: true,
			Detail:  "ACP agent manages its own built-in tools",
		}, 0, 0)
		add(Check{
			Name:    CheckParallel,
			OK:      true,
			Skipped: true,
			Detail:  "ACP agent manages its own built-in tools",
		}, 0, 0)
	} else {
		toolCheck, tin, tout := p.checkToolCall(ctx)
		add(toolCheck, tin, tout)
		if !toolCheck.OK {
			add(Check{
				Name:    CheckParallel,
				OK:      false,
				Skipped: true,
				Detail:  "skipped: single tool call failed",
			}, 0, 0)
		} else {
			add(p.checkParallel(ctx))
		}
	}

	allOK := len(rep.Checks) > 0
	for _, c := range rep.Checks {
		if !c.OK {
			allOK = false
			break
		}
	}
	rep.AllOK = allOK
	return rep
}

func (p Prober) timeout() time.Duration {
	if p.Timeout > 0 {
		return p.Timeout
	}
	return 45 * time.Second
}

func (p Prober) checkStreaming(parent context.Context) (Check, int, int) {
	ctx, cancel := context.WithTimeout(parent, p.timeout())
	defer cancel()

	c := Check{Name: CheckStreaming}
	start := time.Now()
	var firstToken time.Duration
	deltas := 0

	resp, err := p.Provider.Stream(ctx, []llm.Message{
		{Role: llm.RoleUser, Content: "Reply with the single word OK and nothing else."},
	}, nil, func(ch llm.StreamChunk) {
		if ch.TextDelta != "" || ch.ReasoningDelta != "" {
			if firstToken == 0 {
				firstToken = time.Since(start)
			}
			deltas++
		}
	})
	c.LatencyMS = time.Since(start).Milliseconds()
	if firstToken > 0 {
		c.FirstTokenMS = firstToken.Milliseconds()
	}
	if err != nil {
		c.Detail = err.Error()
		return c, 0, 0
	}
	if resp == nil || strings.TrimSpace(resp.Content) == "" {
		c.Detail = "empty response"
		return c, 0, 0
	}
	c.OK = true
	if deltas > 0 {
		c.Detail = fmt.Sprintf("OK (%d chunks, TTFT %dms)", deltas, c.FirstTokenMS)
	} else {
		c.Detail = fmt.Sprintf("OK (non-streamed reply, %dms)", c.LatencyMS)
	}
	return c, resp.InputTokens, resp.OutputTokens
}

func (p Prober) checkSystemPrompt(parent context.Context) (Check, int, int) {
	ctx, cancel := context.WithTimeout(parent, p.timeout())
	defer cancel()

	c := Check{Name: CheckSystemPrompt}
	start := time.Now()
	if p.IsACP {
		// ACP agents bring their own system instructions; verify plain instruction following.
		resp, err := p.Provider.Complete(ctx, []llm.Message{
			{Role: llm.RoleUser, Content: "Reply with the exact token PINECODE_OK and nothing else."},
		}, nil)
		c.LatencyMS = time.Since(start).Milliseconds()
		if err != nil {
			c.Detail = err.Error()
			return c, 0, 0
		}
		if resp != nil && strings.Contains(strings.ToUpper(resp.Content), "PINECODE_OK") {
			c.OK = true
			c.Detail = "followed instruction"
			return c, resp.InputTokens, resp.OutputTokens
		}
		c.Detail = "did not follow exact reply token"
		if resp != nil {
			return c, resp.InputTokens, resp.OutputTokens
		}
		return c, 0, 0
	}

	resp, err := p.Provider.Complete(ctx, []llm.Message{
		{Role: llm.RoleSystem, Content: "Always reply with the exact word PINECODE_OK and nothing else."},
		{Role: llm.RoleUser, Content: "Hello"},
	}, nil)
	c.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		c.Detail = err.Error()
		return c, 0, 0
	}
	if resp != nil && strings.Contains(strings.ToUpper(resp.Content), "PINECODE_OK") {
		c.OK = true
		c.Detail = "followed system prompt"
		return c, resp.InputTokens, resp.OutputTokens
	}
	c.Detail = "ignored system prompt instruction"
	if resp != nil {
		return c, resp.InputTokens, resp.OutputTokens
	}
	return c, 0, 0
}

func (p Prober) checkToolCall(parent context.Context) (Check, int, int) {
	ctx, cancel := context.WithTimeout(parent, p.timeout())
	defer cancel()

	c := Check{Name: CheckToolCall}
	start := time.Now()
	tools := []llm.ToolDefinition{{
		Name:        "echo_ping",
		Description: "Echoes a short ping message.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"message":{"type":"string"}},"required":["message"]}`),
	}}
	resp, err := p.Provider.Complete(ctx, []llm.Message{
		{Role: llm.RoleSystem, Content: "You must call the echo_ping tool when asked. Do not answer in plain text."},
		{Role: llm.RoleUser, Content: `Call the echo_ping tool with message="hello".`},
	}, tools)
	c.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		c.Detail = err.Error()
		return c, 0, 0
	}
	if resp == nil {
		c.Detail = "empty response"
		return c, 0, 0
	}
	for _, tc := range resp.ToolCalls {
		if tc.Name == "echo_ping" && json.Valid([]byte(tc.InputJSON)) {
			c.OK = true
			c.Detail = "called echo_ping with valid JSON args"
			return c, resp.InputTokens, resp.OutputTokens
		}
	}
	c.Detail = fmt.Sprintf("no valid echo_ping call (got %d tool calls)", len(resp.ToolCalls))
	return c, resp.InputTokens, resp.OutputTokens
}

func (p Prober) checkParallel(parent context.Context) (Check, int, int) {
	ctx, cancel := context.WithTimeout(parent, p.timeout())
	defer cancel()

	c := Check{Name: CheckParallel}
	start := time.Now()
	tools := []llm.ToolDefinition{
		{
			Name:        "alpha_ping",
			Description: "Pings service alpha.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"label":{"type":"string"}},"required":["label"]}`),
		},
		{
			Name:        "beta_ping",
			Description: "Pings service beta.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"label":{"type":"string"}},"required":["label"]}`),
		},
	}
	resp, err := p.Provider.Complete(ctx, []llm.Message{
		{Role: llm.RoleSystem, Content: "Call all requested tools in a single parallel turn."},
		{Role: llm.RoleUser, Content: `Call BOTH alpha_ping(label="a") AND beta_ping(label="b") in this single turn.`},
	}, tools)
	c.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		c.Detail = err.Error()
		return c, 0, 0
	}
	if resp == nil {
		c.Detail = "empty response"
		return c, 0, 0
	}
	sawAlpha, sawBeta := false, false
	for _, tc := range resp.ToolCalls {
		switch tc.Name {
		case "alpha_ping":
			sawAlpha = true
		case "beta_ping":
			sawBeta = true
		}
	}
	if sawAlpha && sawBeta {
		c.OK = true
		c.Detail = fmt.Sprintf("called %d tools in parallel", len(resp.ToolCalls))
		return c, resp.InputTokens, resp.OutputTokens
	}
	c.Detail = fmt.Sprintf("called %d tool(s); expected both alpha_ping and beta_ping", len(resp.ToolCalls))
	return c, resp.InputTokens, resp.OutputTokens
}

// Store persists cached doctor reports in a JSON file so Settings → Models can
// display capability badges immediately on load.
type Store struct {
	mu      sync.RWMutex
	path    string
	loaded  bool
	reports map[string]Report
}

// NewStore creates a doctor report store backed by path.
func NewStore(path string) *Store {
	return &Store{
		path:    path,
		reports: map[string]Report{},
	}
}

func (s *Store) ensureLoadedLocked() {
	if s.loaded {
		return
	}
	s.loaded = true
	if strings.TrimSpace(s.path) == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var cached map[string]Report
	if json.Unmarshal(raw, &cached) == nil && cached != nil {
		s.reports = cached
	}
}

// List returns all cached reports.
func (s *Store) List() []Report {
	s.mu.Lock()
	s.ensureLoadedLocked()
	out := make([]Report, 0, len(s.reports))
	for _, rep := range s.reports {
		out = append(out, rep)
	}
	s.mu.Unlock()
	return out
}

// Save stores a report in memory and flushes to disk.
func (s *Store) Save(rep Report) error {
	s.mu.Lock()
	s.ensureLoadedLocked()
	s.reports[rep.Model] = rep
	snapshot := make(map[string]Report, len(s.reports))
	for k, v := range s.reports {
		snapshot[k] = v
	}
	path := s.path
	s.mu.Unlock()

	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, encoded, 0o600)
}
