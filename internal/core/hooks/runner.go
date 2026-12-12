package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"auth/internal/host/platform"
)

// Defaults for one hook run.
const (
	// DefaultTimeout bounds a hook. A hook sits on the path of a tool call, so a
	// hung one hangs the turn; this is the ceiling that turns "the agent stopped
	// responding" into "the audit hook timed out".
	DefaultTimeout = 10 * time.Second
	// maxStdoutBytes and maxStderrBytes bound what a hook may hand back. A hook
	// that prints a whole log file into a reason would otherwise spend the turn's
	// context on it.
	maxStdoutBytes = 64 * 1024
	maxStderrBytes = 4 * 1024
)

// Exit codes, following the convention Claude Code and pigo share.
const (
	// exitBlock refuses the event; stderr carries the reason.
	exitBlock = 2
)

// Config is one configured hook.
type Config struct {
	// Event is which event this hook attaches to.
	Event string `yaml:"event" json:"event"`
	// Matcher narrows the hook to some tool names; empty means every one.
	Matcher string `yaml:"matcher,omitempty" json:"matcher,omitempty"`
	// Command is the program to run. It is not passed through a shell, so an
	// argument list needs no quoting and a path with a space works.
	Command string `yaml:"command" json:"command"`
	// Args are appended to Command.
	Args []string `yaml:"args,omitempty" json:"args,omitempty"`
	// TimeoutSeconds bounds the run. Zero uses DefaultTimeout.
	TimeoutSeconds int `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty" mapstructure:"timeout_seconds"`
	// Env adds environment variables for this hook only. It can add, never remove:
	// the cleaned base environment is always inherited.
	Env map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
}

// Timeout is the effective timeout.
func (c Config) Timeout() time.Duration {
	if c.TimeoutSeconds <= 0 {
		return DefaultTimeout
	}

	return time.Duration(c.TimeoutSeconds) * time.Second
}

// Matched compiles the matcher so one config can be checked many times.
type Matched struct {
	Config  Config
	Matcher Matcher
}

// Compile validates a hook and compiles its matcher.
func (c Config) Compile() (Matched, error) {
	if strings.TrimSpace(c.Command) == "" {
		return Matched{}, fmt.Errorf("hook for %s: command is required", c.Event)
	}
	if !Known(c.Event) {
		return Matched{}, fmt.Errorf("hook %s: unknown event (known: %s)", c.Command, eventList())
	}

	matcher, err := ParseMatcher(c.Matcher)
	if err != nil {
		return Matched{}, fmt.Errorf("hook %s: %w", c.Command, err)
	}

	return Matched{Config: c, Matcher: matcher}, nil
}

// eventList renders the known events for an error message.
func eventList() string {
	names := make([]string, 0, len(Events()))
	for _, event := range Events() {
		names = append(names, string(event))
	}

	return strings.Join(names, ", ")
}

// Runner executes hooks.
//
// It is a struct rather than a function so the environment policy and the clock
// are decided once and a test can reach them.
type Runner struct {
	// Env is the base environment a hook inherits. Nil means os.Environ exactly
	// as it is, which a test never wants and a deployment always does.
	Env []string
	// Warn receives one line per hook that failed to run at all. Nil discards it.
	Warn func(format string, args ...any)
}

// Result is what one hook run produced.
type Result struct {
	// Output is the parsed stdout, meaningful only when it parsed.
	Output Output
	// Parsed reports whether stdout was a JSON object.
	Parsed bool
	// Blocked is set by exit 2, with Reason from stderr.
	Blocked bool
	// Reason is stderr on a block, or the error text on a failed run.
	Reason string
	// Err is a run that could not produce a decision: a missing binary, a
	// timeout, a non-0/2 exit code.
	Err error
}

// Run executes one hook against one event payload.
//
// Failure policy: a hook that cannot run, or that exits with a code other than 0
// or 2, does NOT block the event. It is reported through Warn and the turn
// continues. That is deliberate and it is the same call pigo made: making an
// audit script's crash stop the work would mean the first time a hook breaks is
// the first time the agent stops working, and the operator's instinct would then
// be to turn hooks off entirely. What must be impossible is the opposite — a hook
// that silently allows what it meant to block — which is why exit 2 is honoured
// before anything else is considered.
func (r *Runner) Run(ctx context.Context, cfg Config, input Input) Result {
	payload, err := json.Marshal(input)
	if err != nil {
		return Result{Err: fmt.Errorf("encode hook input: %w", err)}
	}

	runCtx, cancel := context.WithTimeout(ctx, cfg.Timeout())
	defer cancel()

	command := exec.CommandContext(runCtx, cfg.Command, cfg.Args...) //nolint:gosec // a hook is configured by the operator on purpose
	if dir := strings.TrimSpace(input.ProjectDir); dir != "" {
		if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
			command.Dir = dir
		}
	}
	command.Stdin = bytes.NewReader(payload)
	command.Env = r.environment(cfg)
	platform.DetachProcessGroup(command)
	command.Cancel = func() error {
		return platform.TerminateProcessGroup(command, 2*time.Second)
	}
	command.WaitDelay = 2 * time.Second

	var stdout, stderr cappedBuffer
	stdout.limit = maxStdoutBytes
	stderr.limit = maxStderrBytes
	command.Stdout = &stdout
	command.Stderr = &stderr

	// A hook is a child of the turn, not of the terminal: it gets no controlling
	// input and must not inherit a signal the reader sends to the agent.
	runErr := command.Run()

	if runCtx.Err() != nil {
		return Result{Err: fmt.Errorf("hook %s timed out after %s", cfg.Command, cfg.Timeout())}
	}

	if runErr == nil {
		if stdout.Overflowed() {
			return Result{Err: fmt.Errorf("hook %s stdout exceeded %d bytes", cfg.Command, maxStdoutBytes)}
		}
		output, parsed := parseOutput(stdout.Bytes())
		return Result{Output: output, Parsed: parsed}
	}

	var exit *exec.ExitError
	if !errors.As(runErr, &exit) {
		return Result{Err: fmt.Errorf("hook %s could not run: %w", cfg.Command, runErr)}
	}

	code := exit.ExitCode()
	if code == exitBlock {
		reason := strings.TrimSpace(stderr.String())
		if reason == "" {
			reason = "a " + input.Event + " hook refused this call and gave no reason"
		}
		return Result{Blocked: true, Reason: reason}
	}

	return Result{Err: fmt.Errorf("hook %s exited %d: %s", cfg.Command, code, strings.TrimSpace(stderr.String()))}
}

// environment is what a hook process inherits.
//
// The base is the agent's own environment, minus anything that looks like a
// credential. A hook is written by the operator and runs as the agent, so it can
// read a key from the file the agent reads one from — but it must not find one
// simply because it happened to be exported into the turn. Removing them costs a
// hook nothing it cannot do deliberately, and it means a hook that logs its
// environment (a very ordinary debugging move) cannot leak a key into a log file.
func (r *Runner) environment(cfg Config) []string {
	base := r.Env
	if base == nil {
		base = os.Environ()
	}

	env := make([]string, 0, len(base)+len(cfg.Env))
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if looksSecret(name) {
			continue
		}
		env = append(env, entry)
	}

	for name, value := range cfg.Env {
		env = append(env, name+"="+value)
	}

	return env
}

// secretMarkers are the name fragments that mark a variable as a credential.
//
// The list is deliberately broad. A false positive costs a hook one variable it
// can add back through its own config; a false negative puts a key in a log.
var secretMarkers = []string{
	"API_KEY", "APIKEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD",
	"CREDENTIAL", "PRIVATE_KEY", "SESSION_KEY", "ACCESS_KEY",
}

// looksSecret reports whether a variable name is a credential by name alone.
func looksSecret(name string) bool {
	upper := strings.ToUpper(name)
	for _, marker := range secretMarkers {
		if strings.Contains(upper, marker) {
			return true
		}
	}

	return false
}

// cappedBuffer keeps at most limit bytes and drops the rest, so a hook that
// prints without end cannot exhaust memory on the way to the context window.
type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	remaining := c.limit - c.buf.Len()
	if remaining <= 0 {
		c.overflow = true
		return len(p), nil
	}
	if len(p) > remaining {
		c.buf.Write(p[:remaining])
		c.overflow = true
		return len(p), nil
	}

	return c.buf.Write(p)
}

// Bytes is what the buffer kept.
func (c *cappedBuffer) Bytes() []byte { return c.buf.Bytes() }

// Overflowed reports whether anything was dropped.
func (c *cappedBuffer) Overflowed() bool { return c.overflow }

// String is the buffer as text.
func (c *cappedBuffer) String() string { return c.buf.String() }
