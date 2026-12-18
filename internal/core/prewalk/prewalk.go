// Package prewalk is the one-shot model hand-off.
//
// A strong model investigates and plans; once implementation starts, a cheaper
// model takes the same session over. The context is not rebuilt and no new
// session opens, which is the whole point: the expensive model's investigation
// stays in front of the cheap one instead of being re-derived by it.
//
// The package is the state machine only. It knows which tools mean "a plan was
// written" and "implementation started", and nothing about where the models
// come from — the caller resolves those and hands over an Arm.
package prewalk

import (
	"errors"
	"strings"
	"sync"

	piagent "github.com/PaienNate/pineagent"
)

// gateTool is the tool whose successful call opens the hand-off gate.
//
// The gate exists so the hand-off cannot fire before the model has committed to
// a plan: without it, the first edit of an investigation that was still
// half-formed would move the session to a model that never saw the thinking.
const gateTool = "todowrite"

// actionTools are the tools whose result means implementation has started.
//
// `apply_patch` joins the reference implementation's `edit`/`write`: it is the
// same signal, and a session that edits only through patches would otherwise
// never hand off.
var actionTools = map[string]bool{
	"edit":        true,
	"write":       true,
	"apply_patch": true,
	"execute":     true,
}

// Arm is one pending hand-off: where the session goes, and how hard it thinks.
type Arm struct {
	Target piagent.ModelRef
	// Thinking is the target's reasoning level. Empty keeps the session's own,
	// which is what a deployment that never configured one expects.
	Thinking string
	// Auto marks a hand-off armed by auto-prewalk (scoped to one task).
	Auto bool
	// Source names who armed this hand-off ("configured", "manual", "auto", "escalate", "plan-yolo", "startup").
	Source string
}

// StartupOptions carries the CLI flags that override prewalk for the startup session.
type StartupOptions struct {
	Prewalk     bool
	NoPrewalk   bool
	PrewalkInto string
}

// Validate rejects conflicting startup flags.
func (o StartupOptions) Validate() error {
	if o.NoPrewalk && (o.Prewalk || strings.TrimSpace(o.PrewalkInto) != "") {
		return errors.New("--no-prewalk cannot be combined with --prewalk or --prewalk-into")
	}
	return nil
}

// Active reports whether any startup prewalk flag was passed.
func (o StartupOptions) Active() bool {
	return o.Prewalk || o.NoPrewalk || strings.TrimSpace(o.PrewalkInto) != ""
}

// Coordinator is the hand-off state machine for one turn.
//
// It is safe for the loop's hooks to call it from one goroutine at a time; the
// mutex is there because the tool-observer hook and the between-turns hook are
// different closures over the same value.
type Coordinator struct {
	mu sync.Mutex

	arm *Arm
	// hasGateTool says whether the session can call the gate at all. Without it
	// the gate is open from the start, so a plan is not required to hand off.
	hasGateTool       bool
	gateOpen          bool
	triggered         bool
	fired             bool
	triggerTools      map[string]bool
	requireSuccessful bool
}

// New returns a coordinator for one armed hand-off.
func New(arm *Arm, hasGateTool bool) *Coordinator {
	return NewWithTrigger(arm, hasGateTool, actionTools, false)
}

// NewWithTrigger configures the implementation boundary for a coordinator.
// Plan-yolo uses successful plan approval instead of the first file edit.
func NewWithTrigger(arm *Arm, hasGateTool bool, triggerTools map[string]bool, requireSuccessful bool) *Coordinator {
	triggers := make(map[string]bool, len(triggerTools))
	for tool, enabled := range triggerTools {
		if enabled {
			triggers[tool] = true
		}
	}
	return &Coordinator{
		arm: arm, hasGateTool: hasGateTool, gateOpen: !hasGateTool,
		triggerTools: triggers, requireSuccessful: requireSuccessful,
	}
}

// Armed reports whether a hand-off is still pending.
func (c *Coordinator) Armed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.arm != nil && !c.fired
}

// Arm returns a copy of the pending hand-off target, if still armed.
func (c *Coordinator) Arm() (Arm, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.arm == nil || c.fired {
		return Arm{}, false
	}
	return *c.arm, true
}

// PromoteManual converts a pending auto arm into a manual one so it stays armed
// across turns like an explicit /prewalk command.
func (c *Coordinator) PromoteManual() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.arm != nil && !c.fired {
		c.arm.Auto = false
		c.arm.Source = "manual"
	}
}

// Nudge is the plan steering the session reads while the hand-off is pending.
//
// It is injected on every request until the hand-off fires rather than once: a
// nudge that vanished after the first request would stop reminding a model that
// is still exploring.
func (c *Coordinator) Nudge() (string, bool) {
	if !c.Armed() {
		return "", false
	}
	return planNudge, true
}

// Observe reads one finished turn's tool results.
//
// A successful gate call opens the gate. Any action result arms the trigger —
// success is not required, because an edit that failed still means the model has
// moved from thinking to doing, and the failure is the cheap model's to fix.
func (c *Coordinator) Observe(results []piagent.AgentMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, result := range results {
		tool, ok := result.(piagent.ToolResultMessage)
		if !ok {
			continue
		}
		if tool.ToolName == gateTool && !tool.IsError {
			c.gateOpen = true
		}
		if c.triggerTools[tool.ToolName] && (!c.requireSuccessful || !tool.IsError) {
			c.triggered = true
		}
	}
}

// Ready reports whether the hand-off should fire at this turn boundary.
func (c *Coordinator) Ready() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.arm != nil && !c.fired && c.gateOpen && c.triggered
}

// Fire consumes the pending hand-off and returns it.
//
// It is one-shot: a session hands off once, and a second edit must not move it
// again. The caller records the result, so a session resumed later stays on the
// target instead of arming a fresh hand-off.
func (c *Coordinator) Fire() (Arm, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.arm == nil || c.fired || !c.gateOpen || !c.triggered {
		return Arm{}, false
	}
	return *c.arm, true
}

// Complete marks a persisted hand-off as consumed. Fire itself is a read of
// the ready arm so persistence failures can be retried at a later boundary.
func (c *Coordinator) Complete() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fired = true
}

// Disarm cancels a pending hand-off, which a manual model selection does: the
// reader has decided where the session runs, so prewalk must not overrule it.
func (c *Coordinator) Disarm() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.arm = nil
}

// Rearm restores a previously suspended arm if the coordinator has not already
// fired or been re-armed, so a failed manual selection leaves prewalk intact.
func (c *Coordinator) Rearm(arm Arm) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.arm == nil && !c.fired {
		copyArm := arm
		c.arm = &copyArm
	}
}

// Spent reports whether this session already used its hand-off. A resumed
// session reads it from the log so it does not hand off a second time.
func (c *Coordinator) Spent() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fired
}

// Checklist is the self-verification steering the target reads after the
// hand-off. The expensive model has left, so nothing reviews the cheap one but
// the checklist.
func (c *Coordinator) Checklist() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.fired {
		return "", false
	}
	return checklist, true
}

// HasActionTool reports whether a session limited to these tool names can make
// a call the trigger counts. Without one the hand-off never fires, so arming
// would only steer nudges the session cannot act on.
func HasActionTool(names []string) bool {
	for _, name := range names {
		if actionTools[name] {
			return true
		}
	}
	return false
}

// HasTool reports whether a loadout includes a tool by name.
func HasTool(names []string, wanted string) bool {
	for _, name := range names {
		if name == wanted {
			return true
		}
	}
	return false
}

// HasGateTool reports whether a session limited to these tool names has the
// gate, which decides whether a plan is required before handing off.
func HasGateTool(names []string) bool {
	for _, name := range names {
		if name == gateTool {
			return true
		}
	}
	return false
}

// NormalizeThinking keeps explicit levels (including "off") intact and
// collapses "inherit" to "" so the provider/model default stays in charge.
func NormalizeThinking(level string) string {
	trimmed := strings.TrimSpace(level)
	if trimmed == "inherit" {
		return ""
	}
	return trimmed
}

// WouldBeNoop reports whether handing off from current/currentThinking to
// target/targetThinking would change nothing observable: same model and
// provider, and either no thinking change requested or identical effective
// thinking level.
func WouldBeNoop(current piagent.ModelRef, currentThinking string, target piagent.ModelRef, targetThinking string) bool {
	if current.ID != target.ID || current.Provider != target.Provider {
		return false
	}
	targetTrimmed := strings.ToLower(strings.TrimSpace(targetThinking))
	if targetTrimmed == "" || targetTrimmed == "inherit" {
		return true
	}
	return canonicalThinking(currentThinking) == canonicalThinking(targetTrimmed)
}

func canonicalThinking(level string) string {
	trimmed := strings.ToLower(strings.TrimSpace(level))
	switch trimmed {
	case "", "off":
		return "off"
	case "inherit":
		return "inherit"
	default:
		return trimmed
	}
}
