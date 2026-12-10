package permission

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDefaultPolicyAllowsReadingAndAsksForEverythingElse(t *testing.T) {
	set := Default()

	if got := set.Evaluate("read", "/any/path"); got != Allow {
		t.Fatalf("read should be allowed, got %s", got)
	}
	for _, action := range []string{"edit", "shell", "external_directory", "mcp_tool"} {
		if got := set.Evaluate(action, "*"); got != Ask {
			t.Fatalf("%s should ask, got %s", action, got)
		}
	}
}

func TestLastMatchingRuleWins(t *testing.T) {
	set := Ruleset{
		{Action: "shell", Resource: "*", Effect: Allow},
		{Action: "shell", Resource: "rm*", Effect: Deny},
	}

	if got := set.Evaluate("shell", "rm -rf /"); got != Deny {
		t.Fatalf("the later deny must win, got %s", got)
	}
	if got := set.Evaluate("shell", "go test ./..."); got != Allow {
		t.Fatalf("a command the deny does not match stays allowed, got %s", got)
	}
}

func TestWildcardMatchesClassOfResources(t *testing.T) {
	set := Ruleset{{Action: "shell", Resource: "go test*", Effect: Allow}}

	if got := set.Evaluate("shell", "go test ./internal/..."); got != Allow {
		t.Fatalf("a prefix pattern must match, got %s", got)
	}
	if got := set.Evaluate("shell", "go build ./..."); got != Ask {
		t.Fatalf("an unmatched command must fall through to ask, got %s", got)
	}
}

func TestEvaluateAllKeepsTheStrictestVerdict(t *testing.T) {
	set := Ruleset{
		{Action: "edit", Resource: "*", Effect: Allow},
		{Action: "edit", Resource: "/etc/*", Effect: Deny},
	}

	if got := set.EvaluateAll("edit", []string{"/tmp/a", "/etc/passwd"}); got != Deny {
		t.Fatalf("one denied resource denies the call, got %s", got)
	}
	if got := set.EvaluateAll("edit", []string{"/tmp/a", "/tmp/b"}); got != Allow {
		t.Fatalf("all-allowed resources allow the call, got %s", got)
	}
}

func TestSavedApprovalsSettleAsksButNotDenies(t *testing.T) {
	policy := NewPolicy(Default(), Ruleset{
		{Action: "edit", Resource: "*", Effect: Allow},
	})

	if got := policy.Evaluate("edit", "/tmp/a"); got != Allow {
		t.Fatalf("a saved approval should settle the ask, got %s", got)
	}

	withDeny := NewPolicy(Ruleset{{Action: "edit", Resource: "secret/*", Effect: Deny}}, Ruleset{
		{Action: "edit", Resource: "*", Effect: Allow},
	})
	if got := withDeny.Evaluate("edit", "secret/key"); got != Deny {
		t.Fatalf("an explicit deny must survive a blanket approval, got %s", got)
	}
	envDeny := NewPolicy(Ruleset{
		{Action: "read", Resource: "*", Effect: Allow},
		{Action: "read", Resource: ".env*", Effect: Deny},
	}, nil)
	for _, candidate := range []string{".env", "./.env", "a/../.env", "./a/../.env.local"} {
		if got := envDeny.Evaluate("read", candidate); got != Deny {
			t.Fatalf("Evaluate(read, %q) = %s, want deny", candidate, got)
		}
	}
}

func TestUnattendedRefusesInsteadOfWaiting(t *testing.T) {
	service := New()
	done := make(chan Decision, 1)

	go func() {
		done <- service.Ask(context.Background(), Request{
			SessionID: "ses_1",
			Action:    "shell",
			Resources: []string{"ls"},
		}, NewPolicy(Default(), nil), true)
	}()

	select {
	case decision := <-done:
		if decision != Reject {
			t.Fatalf("an unattended ask must be refused, got %s", decision)
		}
	case <-time.After(time.Second):
		t.Fatal("an unattended ask must not block")
	}
}

func TestAskWaitsForTheReply(t *testing.T) {
	service := New()
	done := make(chan Decision, 1)

	go func() {
		done <- service.Ask(context.Background(), Request{
			ID:        "per_1",
			SessionID: "ses_1",
			Action:    "shell",
			Resources: []string{"ls"},
		}, NewPolicy(Default(), nil), false)
	}()

	waitForPending(t, service, "ses_1")

	if err := service.Reply("ses_1", "per_1", Always); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if decision := <-done; decision != Always {
		t.Fatalf("the answer must reach the caller, got %s", decision)
	}
	if pending := service.Pending("ses_1"); len(pending) != 0 {
		t.Fatalf("an answered request must leave the pending set, still %d", len(pending))
	}
}

func TestReplyToAnUnknownRequestIsNotFound(t *testing.T) {
	if err := New().Reply("ses_1", "per_missing", Once); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func waitForPending(t *testing.T, service *Service, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if len(service.Pending(sessionID)) > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the request never became pending")
}
