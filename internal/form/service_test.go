package form

import (
	"context"
	"errors"
	"testing"
	"time"
)

func waitForPending(t *testing.T, service *Service) Form {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := service.Pending(""); len(pending) > 0 {
			return pending[0]
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("form never became pending")
	return Form{}
}

func TestAskReturnsTheReplyItWasGiven(t *testing.T) {
	service := New()
	done := make(chan Result, 1)
	go func() {
		done <- service.Ask(context.Background(), Form{
			SessionID: "ses_1",
			Title:     "Questions",
			Fields:    []Field{{Key: "q0", Kind: "string"}},
		})
	}()

	waiting := waitForPending(t, service)
	if err := service.Reply("ses_1", waiting.ID, map[string][]string{"q0": {"Postgres"}}); err != nil {
		t.Fatalf("Reply: %v", err)
	}

	result := <-done
	if result.Cancelled {
		t.Fatal("result reported cancelled")
	}
	if got := result.Answer["q0"]; len(got) != 1 || got[0] != "Postgres" {
		t.Fatalf("answer = %v, want [Postgres]", got)
	}
}

func TestAskReportsACancellationWithItsMessage(t *testing.T) {
	service := New()
	done := make(chan Result, 1)
	go func() {
		done <- service.Ask(context.Background(), Form{SessionID: "ses_1"})
	}()

	waiting := waitForPending(t, service)
	if err := service.Cancel("ses_1", waiting.ID, "not now"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}

	result := <-done
	if !result.Cancelled || result.Message != "not now" {
		t.Fatalf("result = %+v, want a cancellation carrying the message", result)
	}
}

// A reply from another session must not settle this one's form.
func TestReplyIsRefusedForAnotherSession(t *testing.T) {
	service := New()
	done := make(chan Result, 1)
	go func() {
		done <- service.Ask(context.Background(), Form{SessionID: "ses_1"})
	}()

	waiting := waitForPending(t, service)
	if err := service.Reply("ses_other", waiting.ID, nil); err == nil {
		t.Fatal("expected a reply from another session to be refused")
	}
	// It is still waiting, so the owner can answer it.
	if len(service.Pending("ses_1")) != 1 {
		t.Fatal("the form was lost by a refused reply")
	}

	if err := service.Cancel("ses_1", waiting.ID, ""); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	<-done
}

// A cancelled turn must not leave a question hanging on the reader's screen.
func TestAskEndsWhenTheTurnEnds(t *testing.T) {
	service := New()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan Result, 1)
	go func() {
		done <- service.Ask(ctx, Form{SessionID: "ses_1"})
	}()

	waitForPending(t, service)
	cancel()

	result := <-done
	if !result.Cancelled {
		t.Fatalf("result = %+v, want a cancellation", result)
	}
	if len(service.Pending("")) != 0 {
		t.Fatal("a form outlived the turn that asked it")
	}
}

// A client cannot answer a question the tool never asked.
func TestReplyKeepsOnlyTheDeclaredFields(t *testing.T) {
	service := New()
	done := make(chan Result, 1)
	go func() {
		done <- service.Ask(context.Background(), Form{
			SessionID: "ses_1",
			Fields:    []Field{{Key: "q0", Kind: "string"}},
		})
	}()

	waiting := waitForPending(t, service)
	if err := service.Reply("ses_1", waiting.ID, map[string][]string{
		"q0":       {"a"},
		"injected": {"b"},
	}); err != nil {
		t.Fatalf("Reply: %v", err)
	}

	result := <-done
	if _, ok := result.Answer["injected"]; ok {
		t.Fatal("an undeclared field reached the tool result")
	}
}

// A reply that arrives after another client answered, after a cancel, or after the
// turn withdrew the form is a no-op for the caller; only an id this server never
// issued is a fault. The UI reacts differently to the two, so they must differ.
func TestReplyToASettledFormDiffersFromAnUnknownOne(t *testing.T) {
	service := New()
	done := make(chan Result, 1)
	go func() {
		done <- service.Ask(context.Background(), Form{
			SessionID: "ses_1",
			Title:     "Questions",
			Fields:    []Field{{Key: "q0", Kind: "string"}},
		})
	}()

	waiting := waitForPending(t, service)
	if err := service.Reply("ses_1", waiting.ID, map[string][]string{"q0": {"Postgres"}}); err != nil {
		t.Fatalf("first Reply: %v", err)
	}
	<-done

	if err := service.Reply("ses_1", waiting.ID, map[string][]string{"q0": {"Postgres"}}); !errors.Is(err, ErrSettled) {
		t.Fatalf("second Reply = %v, want ErrSettled", err)
	}
	if err := service.Reply("ses_1", "frm_unknown", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown Reply = %v, want ErrNotFound", err)
	}
}

// Cancelling withdraws the form, so a later answer is settled rather than unknown.
func TestCancelThenReplyReportsSettled(t *testing.T) {
	service := New()
	done := make(chan Result, 1)
	go func() {
		done <- service.Ask(context.Background(), Form{
			SessionID: "ses_1",
			Title:     "Questions",
			Fields:    []Field{{Key: "q0", Kind: "string"}},
		})
	}()

	waiting := waitForPending(t, service)
	if err := service.Cancel("ses_1", waiting.ID, "not now"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	<-done

	if err := service.Reply("ses_1", waiting.ID, nil); !errors.Is(err, ErrSettled) {
		t.Fatalf("Reply after Cancel = %v, want ErrSettled", err)
	}
}
