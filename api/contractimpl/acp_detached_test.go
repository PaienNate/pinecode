package contractimpl

import (
	"testing"
	"time"

	"auth/api/contract"
	"auth/internal/llm"
	"auth/model"
	"auth/service/session"
)

func TestACPDetachedTurnWaitsForOpenToolsAndMidTurnPauses(t *testing.T) {
	origFlush := acpDetachedFlushDelay
	origMid := acpDetachedMidTurnFlushDelay
	origBusy := acpDetachedBusyFlushDelay
	acpDetachedFlushDelay = 40 * time.Millisecond
	acpDetachedMidTurnFlushDelay = 200 * time.Millisecond
	acpDetachedBusyFlushDelay = 500 * time.Millisecond
	t.Cleanup(func() {
		acpDetachedFlushDelay = origFlush
		acpDetachedMidTurnFlushDelay = origMid
		acpDetachedBusyFlushDelay = origBusy
	})

	db := newCompactionDB(t)
	sid := "ses_acp_detached_coalesce"
	if err := db.Create(&model.SessionModel{
		ID:          sid,
		Directory:   t.TempDir(),
		TimeCreated: time.Now().UnixMilli(),
		TimeUpdated: time.Now().UnixMilli(),
	}).Error; err != nil {
		t.Fatalf("seed session: %v", err)
	}

	ch, unsub := contract.SubscribeEvents()
	t.Cleanup(unsub)

	deps := Deps{DB: db, Runs: newRunRegistry()}
	mref := contract.ModelRef{ProviderID: "prv_acp", ID: "prv_acp/model"}

	// 1. Thinking arrives, followed by a pause longer than acpDetachedFlushDelay
	//    (but shorter than acpDetachedMidTurnFlushDelay). Must NOT flush yet.
	deps.handleACPDetachedEvent(db, sid, "/tmp", "prv_acp", "model", "build", mref, "fallback", llm.ACPDetachedEvent{
		SessionID: sid,
		Reasoning: "planning step",
	})
	time.Sleep(80 * time.Millisecond)

	// 2. An in-progress tool starts and runs longer than acpDetachedMidTurnFlushDelay.
	//    Must NOT flush while the tool is open.
	deps.handleACPDetachedEvent(db, sid, "/tmp", "prv_acp", "model", "build", mref, "fallback", llm.ACPDetachedEvent{
		SessionID: sid,
		AgentTool: &llm.AgentToolCall{
			ID:     "call_1",
			Name:   "run_command",
			Title:  "go test ./...",
			Kind:   "execute",
			Status: "in_progress",
		},
	})
	time.Sleep(240 * time.Millisecond)

	// 3. Tool completes and final text arrives.
	deps.handleACPDetachedEvent(db, sid, "/tmp", "prv_acp", "model", "build", mref, "fallback", llm.ACPDetachedEvent{
		SessionID: sid,
		AgentTool: &llm.AgentToolCall{
			ID:     "call_1",
			Name:   "run_command",
			Title:  "go test ./...",
			Kind:   "execute",
			Status: "completed",
			Output: "PASS",
		},
	})
	deps.handleACPDetachedEvent(db, sid, "/tmp", "prv_acp", "model", "build", mref, "fallback", llm.ACPDetachedEvent{
		SessionID: sid,
		Text:      "All tests passed.",
	})

	// 4. After final text + acpDetachedFlushDelay, the single coalesced turn flushes once.
	deadline := time.After(500 * time.Millisecond)
	started := 0
	succeeded := 0
	for succeeded == 0 {
		select {
		case ev := <-ch:
			if ev["type"] == "session.execution.started" {
				if data, _ := ev["data"].(map[string]any); data["sessionID"] == sid {
					started++
				}
			}
			if ev["type"] == "session.execution.succeeded" {
				if data, _ := ev["data"].(map[string]any); data["sessionID"] == sid {
					succeeded++
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for detached turn settle (started=%d succeeded=%d)", started, succeeded)
		}
	}
	if started != 1 || succeeded != 1 {
		t.Fatalf("started=%d succeeded=%d, want exactly 1/1", started, succeeded)
	}

	entries, err := session.ListEntries(db, sid, "asc", 0)
	if err != nil {
		t.Fatalf("session.ListEntries: %v", err)
	}
	if len(entries) != 2 || entries[0].Type != "message" || entries[1].Type != "idle" {
		t.Fatalf("expected 1 message + 1 idle entry, got %d entries: %+v", len(entries), entries)
	}
}

func TestACPDetachedTurnAbortEmitsInterrupted(t *testing.T) {
	origMid := acpDetachedMidTurnFlushDelay
	acpDetachedMidTurnFlushDelay = 5 * time.Second
	t.Cleanup(func() {
		acpDetachedMidTurnFlushDelay = origMid
	})

	db := newCompactionDB(t)
	sid := "ses_acp_detached_abort"
	if err := db.Create(&model.SessionModel{
		ID:          sid,
		Directory:   t.TempDir(),
		TimeCreated: time.Now().UnixMilli(),
		TimeUpdated: time.Now().UnixMilli(),
	}).Error; err != nil {
		t.Fatalf("seed session: %v", err)
	}

	ch, unsub := contract.SubscribeEvents()
	t.Cleanup(unsub)

	deps := Deps{DB: db, Runs: newRunRegistry()}
	mref := contract.ModelRef{ProviderID: "prv_acp", ID: "prv_acp/model"}

	deps.handleACPDetachedEvent(db, sid, "/tmp", "prv_acp", "model", "build", mref, "fallback", llm.ACPDetachedEvent{
		SessionID: sid,
		Reasoning: "working...",
	})

	if !abortACPDetachedTurn(sid) {
		t.Fatal("expected abortACPDetachedTurn to return true for active detached turn")
	}

	deadline := time.After(500 * time.Millisecond)
	gotInterrupted := false
	for !gotInterrupted {
		select {
		case ev := <-ch:
			if ev["type"] == "session.execution.interrupted" {
				if data, _ := ev["data"].(map[string]any); data["sessionID"] == sid {
					gotInterrupted = true
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for session.execution.interrupted")
		}
	}
}
