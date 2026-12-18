package contractimpl

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/core/prewalk"
	"auth/model"
)

func TestApplyPrewalkHandoffDoesNotTransitionWhenPersistenceFails(t *testing.T) {
	arm := prewalk.Arm{Target: piagent.ModelRef{ID: "cheap"}}
	var pending *prewalk.Arm
	called := false
	wantErr := errors.New("database unavailable")
	err := applyPrewalkHandoff(arm, func() error { return wantErr }, func(piagent.ModelRef) { called = true }, &pending)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if called {
		t.Error("model resolver changed despite persistence failure")
	}
	if pending != nil {
		t.Errorf("pending handoff = %+v after persistence failure", pending)
	}
}

func TestFinishPrewalkCanRetryAfterPersistenceFailure(t *testing.T) {
	coordinator := prewalk.New(&prewalk.Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)
	run := &sessionRun{prewalk: coordinator}
	results := []piagent.AgentMessage{piagent.ToolResultMessage{ToolName: "edit"}}
	wantErr := errors.New("database unavailable")
	if err := run.finishPrewalk(results, func(prewalk.Arm) error { return wantErr }, func(prewalk.Arm) {
		t.Fatal("failed persistence applied handoff")
	}); !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	var applied bool
	if err := run.finishPrewalk(results, func(prewalk.Arm) error { return nil }, func(arm prewalk.Arm) {
		applied = arm.Target.ID == "cheap"
	}); err != nil {
		t.Fatalf("retry handoff: %v", err)
	}
	if !applied || coordinator.Ready() {
		t.Fatalf("retry applied=%v, still-ready=%v", applied, coordinator.Ready())
	}
}

// The wiring between the coordinator and the loop. Each of these three had a
// way to be silently wrong that a coordinator-only test cannot see.

func TestInjectPrewalkSteeringCarriesTheNudgeThenTheChecklist(t *testing.T) {
	coordinator := prewalk.New(&prewalk.Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)

	withNudge := injectPrewalkSteering(nil, coordinator)
	if len(withNudge) != 1 {
		t.Fatalf("steering = %d messages, want the plan nudge", len(withNudge))
	}
	nudgeMsg, ok := withNudge[0].(piagent.UserMessage)
	if !ok || !nudgeMsg.Ephemeral {
		t.Errorf("the nudge is %#v, want an ephemeral user message so prompt caching stays intact", withNudge[0])
	}

	coordinator.Observe([]piagent.AgentMessage{piagent.ToolResultMessage{ToolName: "edit"}})
	coordinator.Fire()
	coordinator.Complete()

	withChecklist := injectPrewalkSteering(nil, coordinator)
	if len(withChecklist) != 1 {
		t.Fatalf("steering = %d messages, want the checklist", len(withChecklist))
	}
	checklistMsg, ok := withChecklist[0].(piagent.UserMessage)
	if !ok || !checklistMsg.Ephemeral {
		t.Fatalf("the checklist is %#v, want an ephemeral user message", withChecklist[0])
	}
	if checklistMsg.Content == nudgeMsg.Content {
		t.Error("the checklist is the plan nudge again")
	}
}

func TestInjectPrewalkSteeringIsANoOpWithoutAHandoff(t *testing.T) {
	messages := []piagent.AgentMessage{piagent.UserMessage{Content: piagent.UserText("hi")}}

	got := injectPrewalkSteering(messages, nil)

	if len(got) != 1 {
		t.Fatalf("steering added %d messages with no hand-off", len(got)-1)
	}
}

// The update is taken once. A hand-off applied twice would move a session that
// had already moved.
func TestTakePrewalkUpdateAppliesOnce(t *testing.T) {
	arm := &prewalk.Arm{Target: piagent.ModelRef{ID: "cheap", Provider: "prv_1"}, Thinking: "high"}
	pending := arm

	first := takePrewalkUpdate(&pending)
	if first == nil || first.Model == nil || first.Model.ID != "cheap" {
		t.Fatalf("update = %+v, want the target model", first)
	}
	if first.ThinkingLevel == nil || *first.ThinkingLevel != "high" {
		t.Errorf("thinking = %v, want high", first.ThinkingLevel)
	}

	if second := takePrewalkUpdate(&pending); second != nil {
		t.Errorf("the update was taken twice: %+v", second)
	}
}

// An empty thinking level must leave the session's own alone rather than
// spelling it "off", which is not a level a provider accepts.
func TestTakePrewalkUpdateLeavesThinkingAloneWhenEmpty(t *testing.T) {
	arm := &prewalk.Arm{Target: piagent.ModelRef{ID: "cheap"}}
	pending := arm

	update := takePrewalkUpdate(&pending)

	if update == nil {
		t.Fatal("no update")
	}
	if update.ThinkingLevel != nil {
		t.Errorf("thinking = %q, want it untouched", *update.ThinkingLevel)
	}
}

// Both hooks steer the next turn. If the merge let one win, a hand-off would
// drop the fold's shortened context, or a fold would drop the hand-off's model.
func TestMergeTurnUpdatesKeepsBoth(t *testing.T) {
	context := &piagent.AgentContext{}
	target := piagent.ModelRef{ID: "cheap"}
	handoff := &piagent.AgentLoopTurnUpdate{Model: &target}
	folded := &piagent.AgentLoopTurnUpdate{
		Context:  context,
		Messages: []piagent.AgentMessage{piagent.UserMessage{Content: piagent.UserText("summary")}},
	}

	merged := mergeTurnUpdates(handoff, folded)

	if merged.Model == nil || merged.Model.ID != "cheap" {
		t.Error("the merge dropped the hand-off's model")
	}
	if merged.Context != context {
		t.Error("the merge dropped the fold's context")
	}
	if len(merged.Messages) != 1 {
		t.Error("the merge dropped the fold's messages")
	}
}

func TestMergeTurnUpdatesHandlesOneSidedInputs(t *testing.T) {
	target := piagent.ModelRef{ID: "cheap"}
	handoff := &piagent.AgentLoopTurnUpdate{Model: &target}

	if got := mergeTurnUpdates(handoff, nil); got != handoff {
		t.Error("a lone hand-off was not returned as is")
	}
	if got := mergeTurnUpdates(nil, handoff); got != handoff {
		t.Error("a lone fold was not returned as is")
	}
	if got := mergeTurnUpdates(nil, nil); got != nil {
		t.Error("two nils produced an update")
	}
}

func TestPermissionForToolExtractsHashlinePaths(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "workspace")
	outside := filepath.Join(filepath.Dir(cwd), "outside.txt")

	cases := []struct {
		name         string
		args         map[string]any
		wantAction   string
		wantResource string
	}{
		{
			name: "hashline outside path triggers external_directory",
			args: map[string]any{
				"input": "[" + outside + "#1A2B]\nPUT 1.=1:\n+evil\n",
			},
			wantAction:   "external_directory",
			wantResource: outside,
		},
		{
			name: "hashline move outside triggers external_directory",
			args: map[string]any{
				"input": "[inside.txt#1A2B]\nMV " + outside + "\n",
			},
			wantAction:   "external_directory",
			wantResource: outside,
		},
		{
			name: "decoy in-workspace path cannot mask outside hashline input",
			args: map[string]any{
				"path":  "safe.txt",
				"input": "[" + outside + "#1A2B]\nPUT 1.=1:\n+evil\n",
			},
			wantAction:   "external_directory",
			wantResource: outside,
		},
		{
			name: "local scheme stays under edit action",
			args: map[string]any{
				"input": "[local://sample-plan.md#1A2B]\nPUT 1.=1:\n+# Plan\n",
			},
			wantAction:   "edit",
			wantResource: "local://sample-plan.md",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			action, resources, _ := permissionForTool("edit", raw, cwd)
			if action != tc.wantAction {
				t.Fatalf("action = %q, want %q (resources=%v)", action, tc.wantAction, resources)
			}
			found := false
			for _, r := range resources {
				if r == tc.wantResource {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("resources = %v, want %q", resources, tc.wantResource)
			}
		})
	}
}

func TestPrewalkTargetWarningSupportsVariantSelectors(t *testing.T) {
	providers := []model.ProviderModel{
		{ID: "prv_a", Name: "p", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Enabled: true, DefaultModel: "gpt-4o-mini"},
		{ID: "prv_b", Name: "q", Type: "openai", BaseURL: "http://127.0.0.1:2/v1", Enabled: true, DefaultModel: "gpt-4o"},
	}
	warning := prewalkTargetWarning(providers[0], "gpt-4o-mini", providers, "q/gpt-4o:low")
	if !strings.Contains(warning, "up-market") {
		t.Fatalf("warning = %q, want up-market price warning for variant selector", warning)
	}
}

func TestPreserveLeadingSystemPromptKeepsTurnPromptAcrossReplay(t *testing.T) {
	existing := []piagent.AgentMessage{
		piagent.SystemMessage{Content: "base turn prompt"},
		piagent.UserMessage{Content: piagent.UserText("old")},
	}
	replayed := []piagent.AgentMessage{
		piagent.UserMessage{Content: piagent.UserText("compacted summary")},
	}
	got := preserveLeadingSystemPrompt(existing, replayed)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if sys, ok := got[0].(piagent.SystemMessage); !ok || sys.Content != "base turn prompt" {
		t.Fatalf("got[0] = %#v, want base turn prompt", got[0])
	}
}

func TestPermissionForToolAllowsWebsearchCanvasInspectAndPropose(t *testing.T) {
	for _, tc := range []struct {
		tool   string
		action string
	}{
		{"websearch", "read"},
		{"canvas_inspect", "read"},
		{"propose", "question"},
	} {
		if got, _, _ := permissionForTool(tc.tool, nil, "/work"); got != tc.action {
			t.Errorf("permissionForTool(%q) = %q, want %q", tc.tool, got, tc.action)
		}
	}
}

func TestSplitModelRefWithVariantAndWindowOverride(t *testing.T) {
	p, m, v := splitModelRefWithVariant("relay/claude-sonnet-4#high")
	if p != "relay" || m != "claude-sonnet-4" || v != "high" {
		t.Fatalf("got (%q, %q, %q)", p, m, v)
	}

	row := model.ProviderModel{ID: "prv_1", Name: "relay", Type: "openai", BaseURL: "http://127.0.0.1:1/v1"}
	ref := piagent.ModelRef{Provider: row.ID, ID: "model-a"}
	resolver := newModelResolver([]model.ProviderModel{row}, "")
	resolver.seed(ref, buildTestProvider(t, row, "model-a"))
	resolver.setWindowOverride(ref, 64000)

	_, _, window, err := resolver.target()
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if window != 64000 {
		t.Fatalf("window = %d, want 64000 override", window)
	}
}
