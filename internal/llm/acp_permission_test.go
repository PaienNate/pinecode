package llm

import (
	"context"
	"encoding/json"
	"testing"

	"auth/internal/host/config"
)

func TestACPRoutePermissionFallsBackToSingleActiveSinkAndDetached(t *testing.T) {
	t.Parallel()

	proc := &acpProcess{
		sinks:       map[string]*acpSink{},
		detached:    map[string]*acpDetachedQueue{},
		permReplies: map[string][]acpPermissionRoute{},
	}

	sink := newACPSink()
	proc.sinks["parent_sess"] = sink

	params, err := json.Marshal(acpPermissionRequest{
		SessionID: "child_subagent_sess",
		ToolCall: acpPermissionToolCall{
			ToolCallID: "call_sub_1",
			Title:      "Run mcp__browser__click",
			Kind:       "other",
		},
		Options: []acpPermissionOption{
			{OptionID: "allow", Name: "Allow", Kind: "allow_once"},
			{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	proc.routePermission(params)

	routes := proc.permReplies[string(params)]
	if len(routes) != 1 || !routes[0].routed {
		t.Fatalf("expected child session permission to route to single active sink, got %+v", routes)
	}
	sink.mu.Lock()
	gotEvents := append([]acpEvent(nil), sink.events...)
	sink.mu.Unlock()
	if len(gotEvents) != 1 || gotEvents[0].permission == nil || gotEvents[0].permission.ToolCall.ToolCallID != "call_sub_1" {
		t.Fatalf("unexpected routed events: %+v", gotEvents)
	}
}

func TestACPNonStandardPermissionOptionsMapCleanly(t *testing.T) {
	t.Parallel()

	p := &acpProvider{in: ProviderInput{ACP: &config.ACPProviderConfig{Permissions: config.ACPPermissionsAsk}}}
	req := acpPermissionRequest{
		SessionID: "sess_1",
		ToolCall: acpPermissionToolCall{
			ToolCallID: "call_mcp_1",
			Title:      "mcp_browser_open",
			Kind:       "other",
		},
		Options: []acpPermissionOption{
			{OptionID: "approve_once", Name: "Approve once", Kind: "custom_allow"},
			{OptionID: "approve_forever", Name: "Always approve", Kind: ""},
			{OptionID: "decline_call", Name: "Decline", Kind: ""},
		},
	}

	conv := &Conversation{
		Mode: "agent",
		AskPermission: func(_ context.Context, pr PermissionRequest) (PermissionAnswer, error) {
			if len(pr.Options) != 3 {
				t.Fatalf("expected 3 normalized options, got %+v", pr.Options)
			}
			return PermissionAnswer{OptionID: coddyOptionAllow}, nil
		},
	}

	outcome := p.decidePermission(context.Background(), nil, conv, req)
	if outcome.Outcome != "selected" || outcome.OptionID != "approve_once" {
		t.Fatalf("expected selected approve_once, got %+v", outcome)
	}

	convAlways := &Conversation{
		Mode: "agent",
		AskPermission: func(_ context.Context, _ PermissionRequest) (PermissionAnswer, error) {
			return PermissionAnswer{OptionID: coddyOptionAllowAlways}, nil
		},
	}
	outcomeAlways := p.decidePermission(context.Background(), nil, convAlways, req)
	if outcomeAlways.Outcome != "selected" || outcomeAlways.OptionID != "approve_forever" {
		t.Fatalf("expected selected approve_forever, got %+v", outcomeAlways)
	}
}

func TestACPDecidePermissionPlanModeAllowsReadOnlyAndNotifiesOnWrite(t *testing.T) {
	t.Parallel()

	p := &acpProvider{in: ProviderInput{ACP: &config.ACPProviderConfig{Permissions: config.ACPPermissionsAsk}}}
	opts := []acpPermissionOption{
		{OptionID: "allow", Name: "Allow", Kind: "allow_once"},
		{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
	}

	// Read-only tool in plan mode must reach AskPermission instead of silently rejecting.
	asked := false
	readConv := &Conversation{
		Mode: "plan",
		AskPermission: func(_ context.Context, _ PermissionRequest) (PermissionAnswer, error) {
			asked = true
			return PermissionAnswer{OptionID: coddyOptionAllow}, nil
		},
	}
	readOutcome := p.decidePermission(context.Background(), nil, readConv, acpPermissionRequest{
		SessionID: "sess_1",
		ToolCall:  acpPermissionToolCall{ToolCallID: "call_read", Title: "Read docs", Kind: "read"},
		Options:   opts,
	})
	if !asked || readOutcome.Outcome != "selected" || readOutcome.OptionID != "allow" {
		t.Fatalf("expected plan mode read-only call to prompt and allow, asked=%v outcome=%+v", asked, readOutcome)
	}

	// Write tool in plan mode must reject AND emit a visible notice.
	var notices []ACPNotice
	writeConv := &Conversation{
		Mode: "plan",
		OnNotice: func(n ACPNotice) {
			notices = append(notices, n)
		},
		AskPermission: func(_ context.Context, _ PermissionRequest) (PermissionAnswer, error) {
			t.Fatal("write tool in plan mode should not prompt")
			return PermissionAnswer{}, nil
		},
	}
	writeOutcome := p.decidePermission(context.Background(), nil, writeConv, acpPermissionRequest{
		SessionID: "sess_1",
		ToolCall:  acpPermissionToolCall{ToolCallID: "call_edit", Title: "Edit main.go", Kind: "edit"},
		Options:   opts,
	})
	if writeOutcome.Outcome != "selected" || writeOutcome.OptionID != "reject" {
		t.Fatalf("expected plan mode edit to reject, got %+v", writeOutcome)
	}
	if len(notices) != 1 || notices[0].Severity != "warning" {
		t.Fatalf("expected warning notice on plan mode block, got %+v", notices)
	}
}
