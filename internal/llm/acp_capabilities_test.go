package llm

import (
	"encoding/json"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"
)

func TestACPExtensionAntigravityAutoMatchAndDecorate(t *testing.T) {
	ext := antigravityACPExtension{}

	// Standard non-antigravity agent must NOT match.
	otherInit := acpsdk.InitializeResponse{
		AgentInfo: &acpsdk.Implementation{Name: "claude-agent-acp"},
	}
	if ext.Match(otherInit, nil) {
		t.Fatal("antigravity extension must not match unrelated ACP agents")
	}

	// Agent advertising _meta.antigravity must match.
	initRaw := json.RawMessage(`{
		"protocolVersion": 1,
		"agentInfo": {"name": "Antigravity ACP Server", "version": "1.5.27"},
		"agentCapabilities": {
			"loadSession": true,
			"promptCapabilities": {"image": true, "audio": true, "embeddedContext": true},
			"sessionCapabilities": {"resume": {}, "close": {}, "load": {}, "fork": {}, "additionalDirectories": {}},
			"mcpCapabilities": {"http": true},
			"_meta": {
				"antigravity": {
					"tier": true,
					"systemPrompt": {"append": true},
					"autoReview": true
				}
			}
		}
	}`)
	initResp, err := decodeACPInitialize(initRaw)
	if err != nil {
		t.Fatalf("decodeACPInitialize: %v", err)
	}
	capMeta := decodeInitializeCapMeta(initRaw)
	matched := matchACPExtensions(initResp, capMeta)
	if len(matched) == 0 || matched[0].Name() != "antigravity" {
		t.Fatalf("expected antigravity extension to match, got %+v", matched)
	}

	req := map[string]any{"cwd": "/tmp", "mcpServers": []any{}}
	matched[0].DecorateNewSession(req, &Conversation{SystemPromptAppend: "Use zh-CN."}, capMeta)
	meta, _ := req["_meta"].(map[string]any)
	ag, _ := meta["antigravity"].(map[string]any)
	sp, _ := ag["systemPrompt"].(map[string]any)
	if sp["append"] != "Use zh-CN." {
		t.Fatalf("unexpected decorated request: %#v", req)
	}

	// Tier extraction from session/new response.
	sessRaw := json.RawMessage(`{"sessionId":"s1","_meta":{"antigravity":{"tier":{"name":"Google AI Ultra","id":"g1-ultra-tier"}}}}`)
	extracted := matched[0].ExtractSessionMeta(sessRaw)
	if extracted["tier"] != "Google AI Ultra" {
		t.Fatalf("unexpected extracted meta: %#v", extracted)
	}

	// Standard capability parsing.
	caps := parseACPCaps(initRaw, initResp)
	if !caps.resume || !caps.load || !caps.fork || !caps.close || !caps.httpMCP || !caps.additionalDirs || !caps.embeddedContext || !caps.image || !caps.audio {
		t.Fatalf("expected all capabilities true, got %+v", caps)
	}
}

func TestACPResumeDelta(t *testing.T) {
	u1 := Message{Role: RoleUser, Content: "hello"}
	a1 := Message{Role: RoleAssistant, Content: "hi there"}
	u2 := Message{Role: RoleUser, Content: "follow up"}

	history := []Message{u1, a1, u2}
	delta, prefix, ok := acpResumeDelta(history, acpMessageDigest(u1))
	if !ok {
		t.Fatal("expected resume delta alignment to succeed")
	}
	if len(delta) != 1 || delta[0].Content != "follow up" {
		t.Fatalf("unexpected delta: %+v", delta)
	}
	if len(prefix) != 2 || !prefix[1].ownReply {
		t.Fatalf("unexpected prefix: %+v", prefix)
	}
	// Verify matchRecord agrees with the reconstructed prefix.
	held, matched := matchRecord(prefix, history)
	if !matched || held != 2 {
		t.Fatalf("matchRecord = (%d, %v), want (2, true)", held, matched)
	}

	// Unknown digest must not align.
	if _, _, ok := acpResumeDelta(history, "nonexistent"); ok {
		t.Fatal("expected unknown digest to return ok=false")
	}
}

func TestACPFinishUsageDisjointInputTokens(t *testing.T) {
	st := newACPStreamState(nil)
	st.addText("done")
	cached := 22991
	thought := 266
	resp := st.finish(acpsdk.PromptResponse{
		StopReason: acpsdk.StopReasonEndTurn,
		Usage: &acpsdk.Usage{
			InputTokens:      4794,
			OutputTokens:     336,
			CachedReadTokens: &cached,
			ThoughtTokens:    &thought,
			TotalTokens:      28121,
		},
	})
	if resp.InputTokens != 4794+22991 {
		t.Fatalf("InputTokens = %d, want %d", resp.InputTokens, 4794+22991)
	}
	if resp.CachedInputTokens != 22991 || resp.OutputTokens != 336 || resp.ReasoningTokens != 266 {
		t.Fatalf("unexpected usage fields: %+v", resp)
	}
}

func TestACPCommandCatalog(t *testing.T) {
	recordACPCommands("test-agent", []ACPCommand{
		{Name: "grill-me", Description: "Interview me"},
		{Name: "boost", Description: "Boost mode"},
	})
	if !HasACPCommand("grill-me") || !HasACPCommand("boost") {
		t.Fatal("expected recorded ACP commands to be queryable")
	}
	cmds := ACPAvailableCommands()
	found := false
	for _, c := range cmds {
		if c.Name == "grill-me" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected grill-me in ACPAvailableCommands(), got %+v", cmds)
	}
}

func TestMinimalZeroCapabilityACPStaysStrictlyStandard(t *testing.T) {
	// A bare-minimum third-party ACP agent that advertises NO optional
	// capabilities, NO extensions, NO modes, and NO slash commands.
	rawInit := json.RawMessage(`{
		"protocolVersion": 1,
		"agentInfo": {"name": "minimal-acp", "version": "0.1.0"},
		"agentCapabilities": {}
	}`)
	var initResp acpsdk.InitializeResponse
	if err := json.Unmarshal(rawInit, &initResp); err != nil {
		t.Fatalf("unmarshal minimal init: %v", err)
	}
	capMeta := decodeInitializeCapMeta(rawInit)
	if capMeta != nil {
		t.Fatalf("minimal ACP should have nil capMeta, got %+v", capMeta)
	}
	if matched := matchACPExtensions(initResp, capMeta); len(matched) != 0 {
		t.Fatalf("minimal ACP must not activate any extension, got %d", len(matched))
	}
	caps := parseACPCaps(rawInit, initResp)
	if caps.resume || caps.load || caps.fork || caps.close || caps.httpMCP || caps.additionalDirs || caps.embeddedContext || caps.image || caps.audio {
		t.Fatalf("minimal ACP should have all optional caps false, got %+v", caps)
	}

	// Commands recorded for another ACP provider (e.g. agy) must NOT leak to minimal-acp.
	recordACPCommands("agy-provider", []ACPCommand{{Name: "compact", Description: "Compact context"}})
	t.Cleanup(func() { clearACPCommands("agy-provider") })
	if !HasACPCommandFor("agy-provider", "compact") {
		t.Fatal("expected agy-provider to report compact command")
	}
	if HasACPCommandFor("minimal-acp", "compact") {
		t.Fatal("commands from agy-provider must not leak into minimal-acp")
	}

	// Mode lookup on minimal ACP (no modes offered) degrades safely without panicking or erroring.
	proc := &acpProcess{
		states: map[string]*acpSessionState{
			"s1": {SessionID: "s1"},
		},
		caps: caps,
	}
	if proc.hasOfferedMode("s1", "plan") {
		t.Fatal("minimal ACP offers no modes")
	}
	if got := proc.offeredModeMatching("s1", "plan"); got != "" {
		t.Fatalf("minimal ACP offeredModeMatching = %q, want empty", got)
	}
	if _, err := proc.forkSession(t.Context(), "s1", "/tmp", nil); err == nil {
		t.Fatal("expected forkSession to refuse when caps.fork is false")
	}
}

func TestACPModeMatchingForFullAgent(t *testing.T) {
	proc := &acpProcess{
		states: map[string]*acpSessionState{
			"s1": {
				SessionID: "s1",
				Modes: &acpModeState{
					CurrentModeID: "code",
					AvailableModes: []acpMode{
						{ID: "code", Name: "Code"},
						{ID: "planning", Name: "Plan Mode"},
					},
				},
			},
		},
	}
	if !proc.hasOfferedMode("s1", "planning") {
		t.Fatal("expected planning mode to be recognized")
	}
	if got := proc.offeredModeMatching("s1", "plan"); got != "planning" {
		t.Fatalf("offeredModeMatching(plan) = %q, want planning", got)
	}
	if proc.hasOfferedMode("s1", "nonexistent") {
		t.Fatal("unexpected nonexistent mode match")
	}
}
