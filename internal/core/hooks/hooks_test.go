package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// script writes an executable shell script and returns its path.
func script(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write hook: %v", err)
	}

	return path
}

func TestParseMatcherAcceptsTheFourForms(t *testing.T) {
	cases := []struct {
		expression string
		tool       string
		want       bool
	}{
		{"", "shell", true},
		{"*", "anything", true},
		{"shell", "shell", true},
		{"shell", "write", false},
		{"write|edit|apply_patch", "edit", true},
		{"write|edit|apply_patch", "read", false},
		{"/^mcp_/", "mcp_github", true},
		{"/^mcp_/", "shell", false},
	}

	for _, c := range cases {
		matcher, err := ParseMatcher(c.expression)
		if err != nil {
			t.Fatalf("ParseMatcher(%q): %v", c.expression, err)
		}
		if got := matcher.Matches(c.tool); got != c.want {
			t.Errorf("matcher %q on %q = %v, want %v", c.expression, c.tool, got, c.want)
		}
	}
}

// A tool-named hook must not fire on an event that has no tool, or a compaction
// would run every shell audit script in the deployment.
func TestAToolMatcherDoesNotMatchAnEventWithoutATool(t *testing.T) {
	matcher, err := ParseMatcher("shell")
	if err != nil {
		t.Fatal(err)
	}
	if matcher.Matches("") {
		t.Fatal("a tool matcher fired on an event with no tool")
	}
}

func TestParseMatcherRejectsMalformedExpressions(t *testing.T) {
	for _, expression := range []string{"shell|", "/unclosed", "/[bad/"} {
		if _, err := ParseMatcher(expression); err == nil {
			t.Errorf("matcher %q was accepted", expression)
		}
	}
}

// The audit case: a hook watches a command, prints nothing, and lets it run.
func TestExitZeroAllows(t *testing.T) {
	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command: script(t, "exit 0"),
	}, Input{Event: string(EventPreToolUse), ToolName: "shell"})

	if result.Err != nil || result.Blocked {
		t.Fatalf("a clean hook did not allow: %+v", result)
	}
	if result.Parsed {
		t.Error("prose-free stdout was reported as a decision")
	}
}

// The refusal case: exit 2 blocks, and stderr is the reason the model reads.
func TestExitTwoBlocksWithStderrAsTheReason(t *testing.T) {
	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command: script(t, `echo "no rm -rf in this repository" >&2; exit 2`),
	}, Input{Event: string(EventPreToolUse), ToolName: "shell"})

	if !result.Blocked {
		t.Fatal("exit 2 did not block")
	}
	if !strings.Contains(result.Reason, "no rm -rf") {
		t.Errorf("the reason did not carry stderr: %q", result.Reason)
	}
}

// A block with no explanation still blocks, and says so rather than showing the
// model an empty reason.
func TestABlockWithoutStderrStillBlocks(t *testing.T) {
	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command: script(t, "exit 2"),
	}, Input{Event: string(EventPreToolUse), ToolName: "shell"})

	if !result.Blocked || !strings.Contains(result.Reason, "refused") {
		t.Fatalf("a silent block was not reported: %+v", result)
	}
}

// stdout JSON is the other half of the protocol: it can block, or add context
// without blocking.
func TestStdoutJSONCanAddContext(t *testing.T) {
	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command: script(t, `echo '{"additionalContext":"the branch is release/1.2"}'`),
	}, Input{Event: string(EventPostToolUse), ToolName: "read"})

	if result.Err != nil || result.Blocked {
		t.Fatalf("a context-adding hook did not allow: %+v", result)
	}
	if !result.Parsed || !strings.Contains(result.Output.AdditionalContext, "release/1.2") {
		t.Fatalf("the context was not parsed: %+v", result)
	}
}

func TestStdoutJSONDecisionBlockIsABlock(t *testing.T) {
	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command: script(t, `echo '{"decision":"block","reason":"dirty tree"}'`),
	}, Input{Event: string(EventStop)})

	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if !result.Output.Blocked() {
		t.Fatal(`decision "block" was not read as a block`)
	}
}

// A hook that cannot run must not stop the work it was watching: the first time
// an audit script breaks cannot be the first time the agent stops working.
func TestAMissingCommandDoesNotBlock(t *testing.T) {
	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command: filepath.Join(t.TempDir(), "nope"),
	}, Input{Event: string(EventPreToolUse)})

	if result.Blocked {
		t.Fatal("a hook that could not run blocked the event")
	}
	if result.Err == nil {
		t.Fatal("a hook that could not run was reported as a success")
	}
}

// The timeout exists so a hung audit script is a refused hook, not a hung turn.
func TestATimeoutIsReportedAndDoesNotBlock(t *testing.T) {
	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command:        script(t, "sleep 5"),
		TimeoutSeconds: 1,
	}, Input{Event: string(EventPreToolUse)})

	if result.Blocked {
		t.Fatal("a timed-out hook blocked the event")
	}
	if result.Err == nil || !strings.Contains(result.Err.Error(), "timed out") {
		t.Fatalf("the timeout was not reported: %v", result.Err)
	}
}

// A hook runs as the agent, but it does not inherit the agent's credentials: a
// hook that logs its environment (an ordinary debugging move) must not write a
// key into a file.
func TestCredentialShapedVariablesAreStrippedFromTheHookEnvironment(t *testing.T) {
	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command: script(t, "env"),
		Env:     map[string]string{"PINECODE_HOOK_ID": "one"},
	}, Input{Event: string(EventSessionStart)})

	// env on stdout is not JSON, so it is a no-decision hook; the assertion reads
	// the stdout through a hook that writes it to a file instead.
	_ = result

	out := filepath.Join(t.TempDir(), "env.txt")
	runner = &Runner{Env: []string{
		"PATH=" + os.Getenv("PATH"),
		"OPENAI_API_KEY=sk-should-not-leak",
		"SOME_TOKEN=tok-should-not-leak",
		"PINECODE_CODE=visible",
	}}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("the temp file exists before the hook ran")
	}

	result = runner.Run(context.Background(), Config{
		Command: script(t, "env > "+out),
		Env:     map[string]string{"PINECODE_HOOK_ID": "one"},
	}, Input{Event: string(EventSessionStart)})
	if result.Err != nil {
		t.Fatalf("the hook did not run: %v", result.Err)
	}

	env, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read hook environment: %v", err)
	}
	text := string(env)
	for _, leaked := range []string{"sk-should-not-leak", "tok-should-not-leak"} {
		if strings.Contains(text, leaked) {
			t.Errorf("the hook inherited a credential: %q\n%s", leaked, text)
		}
	}
	if !strings.Contains(text, "PINECODE_CODE=visible") {
		t.Errorf("an ordinary variable was stripped: %s", text)
	}
	if !strings.Contains(text, "PINECODE_HOOK_ID=one") {
		t.Errorf("the hook's own env was not applied: %s", text)
	}
}

// The payload is the event as a hook sees it, and it is JSON on stdin.
func TestThePayloadArrivesOnStdin(t *testing.T) {
	out := filepath.Join(t.TempDir(), "input.json")

	runner := &Runner{}
	result := runner.Run(context.Background(), Config{
		Command: script(t, "cat > "+out),
	}, Input{
		Event:      string(EventPreToolUse),
		SessionID:  "ses_1",
		ProjectDir: "/work",
		ToolName:   "shell",
		ToolInput:  []byte(`{"command":"go test ./..."}`),
	})
	if result.Err != nil {
		t.Fatalf("the hook did not run: %v", result.Err)
	}

	payload, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read payload: %v", err)
	}
	for _, want := range []string{`"event":"PreToolUse"`, `"session_id":"ses_1"`, `"tool_name":"shell"`, `go test ./...`} {
		if !strings.Contains(string(payload), want) {
			t.Errorf("payload is missing %s: %s", want, payload)
		}
	}
}

// Dispatch merges: any block blocks, context accumulates, and every matching hook
// runs regardless of order.
func TestDispatchMergesEveryMatchingHook(t *testing.T) {
	allow := script(t, `echo '{"additionalContext":"from the first"}'`)
	block := script(t, `echo "stop here" >&2; exit 2`)
	another := script(t, `echo '{"additionalContext":"from the third"}'`)

	set, err := NewSet([]Config{
		{Event: string(EventPreToolUse), Matcher: "shell", Command: allow},
		{Event: string(EventPreToolUse), Matcher: "shell|write", Command: block},
		{Event: string(EventPreToolUse), Command: another},
		{Event: string(EventPostToolUse), Command: allow},
	}, &Runner{})
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}

	decision := set.Dispatch(context.Background(), EventPreToolUse, Input{ToolName: "shell"})
	if !decision.Block {
		t.Fatal("a blocking hook did not block the event")
	}
	if !strings.Contains(decision.Reason, "stop here") {
		t.Errorf("the blocking reason was dropped: %q", decision.Reason)
	}
	if !strings.Contains(decision.AdditionalContext, "from the first") ||
		!strings.Contains(decision.AdditionalContext, "from the third") {
		t.Errorf("context from the allowing hooks was dropped: %q", decision.AdditionalContext)
	}

	// A tool that only the wildcard and the alternation cover.
	write := set.Dispatch(context.Background(), EventPreToolUse, Input{ToolName: "write"})
	if !write.Block {
		t.Fatal("the alternation did not match write")
	}

	// An event with no hook is allowed without running anything.
	if d := set.Dispatch(context.Background(), EventPreCompact, Input{}); d.Block {
		t.Fatal("an event with no configured hook blocked")
	}
}

// A configuration mistake is refused while the operator is still looking at the
// config, so the hook is never silently absent.
func TestNewSetRefusesAMisspelledEvent(t *testing.T) {
	_, err := NewSet([]Config{
		{Event: "PreToolUse", Command: "/bin/true"},
		{Event: "PreToolUseTypo", Command: "/bin/true"},
	}, &Runner{})
	if err == nil {
		t.Fatal("a misspelled event was accepted")
	}
	if !strings.Contains(err.Error(), "unknown event") {
		t.Errorf("the error does not say what is wrong: %v", err)
	}
}

func TestNewSetRefusesAHookWithoutACommand(t *testing.T) {
	if _, err := NewSet([]Config{{Event: string(EventStop)}}, &Runner{}); err == nil {
		t.Fatal("a hook without a command was accepted")
	}
}

func TestEmptyAndCountReportTheConfiguredSurface(t *testing.T) {
	set, err := NewSet([]Config{
		{Event: string(EventPreToolUse), Command: "/bin/true"},
	}, &Runner{})
	if err != nil {
		t.Fatal(err)
	}
	if set.Empty() {
		t.Fatal("a configured set reported itself empty")
	}
	if set.Count(EventPreToolUse) != 1 || set.Count(EventStop) != 0 {
		t.Fatalf("counts = %d/%d", set.Count(EventPreToolUse), set.Count(EventStop))
	}

	var none *Set
	if !none.Empty() || none.Count(EventPreToolUse) != 0 {
		t.Fatal("a nil set must report itself empty")
	}
	if d := none.Dispatch(context.Background(), EventPreToolUse, Input{}); d.Block {
		t.Fatal("a nil set blocked")
	}
}

func TestDefaultTimeoutIsBounded(t *testing.T) {
	if got := (Config{}).Timeout(); got != DefaultTimeout {
		t.Fatalf("default timeout = %s, want %s", got, DefaultTimeout)
	}
	if got := (Config{TimeoutSeconds: 3}).Timeout(); got != 3*time.Second {
		t.Fatalf("configured timeout = %s", got)
	}
}
