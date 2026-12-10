package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
)

const (
	// LoopWarnAfter is how many consecutive identical tool calls/batches trigger
	// an inline warning asking the model to change approach.
	LoopWarnAfter = 3
	// LoopStopAfter is how many consecutive identical tool calls/batches trip the
	// circuit breaker and block further identical tool execution.
	LoopStopAfter = 5
)

// LoopGuard detects when a model gets stuck repeating the exact same tool call
// (or multi-tool batch) with byte-identical results. Legitimate retries after an
// edit or polls whose output changes produce different fingerprints and never
// trip the guard.
type LoopGuard struct {
	mu sync.Mutex

	lastSingle    string
	singleRepeats int

	currentBatch   []string
	lastBatch      string
	lastBatchParts []string
	batchRepeats   int

	stopped   bool
	stopCause string
}

// NewLoopGuard creates a fresh per-turn loop guard.
func NewLoopGuard() *LoopGuard {
	return &LoopGuard{}
}

// StartTurn begins tracking a new tool-execution iteration.
func (g *LoopGuard) StartTurn() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.currentBatch = g.currentBatch[:0]
}

// ObserveCall records one completed tool call and reports whether a warning
// should be appended or the circuit breaker has tripped.
func (g *LoopGuard) ObserveCall(toolName string, args json.RawMessage, output string) (repeats int, warn, stop bool) {
	fp := toolFingerprint(toolName, args, output)

	g.mu.Lock()
	defer g.mu.Unlock()

	g.currentBatch = append(g.currentBatch, fp)

	if fp == g.lastSingle {
		g.singleRepeats++
	} else {
		g.lastSingle = fp
		g.singleRepeats = 1
	}

	repeats = g.singleRepeats
	if len(g.lastBatchParts) > 1 && len(g.currentBatch) == len(g.lastBatchParts) {
		sorted := append([]string(nil), g.currentBatch...)
		slices.Sort(sorted)
		if slicesEqual(sorted, g.lastBatchParts) {
			if batchNext := g.batchRepeats + 1; batchNext > repeats {
				repeats = batchNext
			}
		}
	}

	warn = repeats >= LoopWarnAfter
	if g.singleRepeats >= LoopStopAfter {
		g.stopped = true
		g.stopCause = fmt.Sprintf(
			"Loop guard stopped tool execution: %q returned the exact same result %d times in a row without progress. Explain what is blocking you or ask the user for guidance.",
			toolName, g.singleRepeats,
		)
		stop = true
	}
	return repeats, warn, stop
}

// EndTurn finalizes the multi-tool batch fingerprint of the iteration that just
// finished so repeating multi-tool cycles (e.g. read A + shell B repeated 5x)
// also trip the breaker.
func (g *LoopGuard) EndTurn() (repeats int, warn, stop bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.currentBatch) == 0 {
		return 0, false, false
	}
	parts := append([]string(nil), g.currentBatch...)
	slices.Sort(parts)
	batchFP := strings.Join(parts, "|")
	g.currentBatch = g.currentBatch[:0]

	if batchFP == g.lastBatch {
		g.batchRepeats++
	} else {
		g.lastBatch = batchFP
		g.lastBatchParts = parts
		g.batchRepeats = 1
	}

	if g.batchRepeats >= LoopStopAfter {
		g.stopped = true
		g.stopCause = fmt.Sprintf(
			"Loop guard stopped tool execution: the same sequence of tool calls returned identical results %d turns in a row. Stop repeating and summarize what is blocking progress.",
			g.batchRepeats,
		)
	}
	return g.batchRepeats, g.batchRepeats >= LoopWarnAfter, g.batchRepeats >= LoopStopAfter
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Stopped reports whether the loop circuit breaker has tripped and why.
func (g *LoopGuard) Stopped() (bool, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stopped, g.stopCause
}

// WarningNote returns the inline guidance appended to a repeating tool result.
func (g *LoopGuard) WarningNote(repeats int) string {
	return fmt.Sprintf(
		"\n\n[PineCode Loop Guard] This exact tool call has returned the exact same result %d times in a row. Repeating it will not change the outcome. Change approach, try a different command/file, or stop and explain what is blocking you.",
		repeats,
	)
}

func toolFingerprint(name string, args json.RawMessage, output string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(strings.TrimSpace(name)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.TrimSpace(string(args))))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(output))
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// CostBudget enforces a per-session USD spending ceiling before tools run.
// A limit <= 0 disables enforcement.
type CostBudget struct {
	mu       sync.Mutex
	limitUSD float64
	spentUSD float64
}

// NewCostBudget creates a session budget initialized with already-accrued spend.
func NewCostBudget(limitUSD, initialSpentUSD float64) *CostBudget {
	if limitUSD < 0 {
		limitUSD = 0
	}
	if initialSpentUSD < 0 {
		initialSpentUSD = 0
	}
	return &CostBudget{
		limitUSD: limitUSD,
		spentUSD: initialSpentUSD,
	}
}

// Add records additional estimated USD spend from a completed model step.
func (b *CostBudget) Add(usd float64) {
	if usd <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.spentUSD += usd
}

// Exceeded reports whether the session's estimated spend has reached its cap.
func (b *CostBudget) Exceeded() (exceeded bool, spent, limit float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limitUSD <= 0 {
		return false, b.spentUSD, 0
	}
	return b.spentUSD >= b.limitUSD, b.spentUSD, b.limitUSD
}

// BlockReason returns a clear message for the model when the budget is exceeded.
func (b *CostBudget) BlockReason() string {
	exceeded, spent, limit := b.Exceeded()
	if !exceeded {
		return ""
	}
	return fmt.Sprintf(
		"Session cost limit reached ($%.4f >= $%.2f). No further tools will run. Summarize what has been completed and what remains; the user can raise the session cost limit in Settings to continue.",
		spent, limit,
	)
}
