package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"
)

type fakeACPRPC struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

type fakeInMemoryACP struct {
	proc   *acpProcess
	inR    *io.PipeReader
	inW    *io.PipeWriter
	outR   *io.PipeReader
	outW   *io.PipeWriter
	writeM sync.Mutex
	reqs   chan fakeACPRPC
}

func newFakeInMemoryACP(t *testing.T) *fakeInMemoryACP {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	initResp := acpsdk.InitializeResponse{
		ProtocolVersion: 1,
		AgentInfo: &acpsdk.Implementation{
			Name:    "antigravity",
			Version: "1.5.2",
		},
	}
	p := &acpProcess{
		spec:            acpSpec{name: "agy-test", command: "agy"},
		log:             log,
		stdin:           inW,
		stderr:          &acpTail{},
		sinks:           map[string]*acpSink{},
		detached:        map[string]*acpDetachedQueue{},
		loading:         map[string]*acpLoadGate{},
		states:          map[string]*acpSessionState{},
		defaults:        map[string]acpSessionDefaults{},
		thoughtSet:      map[string]string{},
		prompts:         map[string][]*acpPromptTrack{},
		permReplies:     map[string][]acpPermissionRoute{},
		elicitReplies:   map[string][]acpElicitationRoute{},
		clientFS:        newACPClientFS(),
		clientTerminals: newACPClientTerminals(),
		mcpBridge:       newACPMCPBridgeRouter(),
		sent:            map[string]acpSentRequest{},
		writeTimeout:    acpWriteTimeout,
		done:            make(chan struct{}),
		stopped:         make(chan struct{}),
		writes:          make(chan acpWrite),
		init:            initResp,
		exts:            matchACPExtensions(initResp, nil),
	}
	p.conn = acpsdk.NewConnection(p.handle, acpStdin{p}, &acpRouter{r: outR, p: p})
	p.conn.SetLogger(log)
	go p.writeLoop()

	f := &fakeInMemoryACP{
		proc: p,
		inR:  inR,
		inW:  inW,
		outR: outR,
		outW: outW,
		reqs: make(chan fakeACPRPC, 16),
	}
	go func() {
		sc := bufio.NewScanner(inR)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			var req fakeACPRPC
			if err := json.Unmarshal(sc.Bytes(), &req); err == nil {
				f.reqs <- req
			}
		}
		close(f.reqs)
	}()

	t.Cleanup(func() {
		_ = outW.Close()
		_ = inW.Close()
		_ = inR.Close()
		_ = outR.Close()
		select {
		case <-p.done:
		default:
			close(p.done)
		}
		select {
		case <-p.stopped:
		default:
			close(p.stopped)
		}
	})
	return f
}

func (f *fakeInMemoryACP) sendLine(v any) {
	b, _ := json.Marshal(v)
	b = append(b, '\n')
	f.writeM.Lock()
	defer f.writeM.Unlock()
	_, _ = f.outW.Write(b)
}

func (f *fakeInMemoryACP) sendUpdate(sessionID string, update map[string]any) {
	f.sendLine(map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/update",
		"params": map[string]any{
			"sessionId": sessionID,
			"update":    update,
		},
	})
}

func (f *fakeInMemoryACP) sendPromptResult(id json.RawMessage, stopReason string) {
	f.sendLine(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"result":  map[string]any{"stopReason": stopReason},
	})
}

func TestACPRunPromptNativeSteerStaysAttachedWhenPrimarySettlesEarly(t *testing.T) {
	for _, primaryStop := range []string{"end_turn", "cancelled"} {
		t.Run("primary_"+primaryStop, func(t *testing.T) {
			fake := newFakeInMemoryACP(t)
			prov := &acpProvider{}
			sessionID := "acp_sess_steer"

			steerWake := make(chan struct{}, 1)
			var detachedMu sync.Mutex
			var detachedEvents []ACPDetachedEvent
			var chunksMu sync.Mutex
			var chunks []StreamChunk

			conv := &Conversation{
				SessionID: "ses_local",
				CWD:       t.TempDir(),
				SteerWake: steerWake,
				ClaimSteer: func() ([]Message, error) {
					return []Message{{Role: RoleUser, Content: "steered clarification"}}, nil
				},
				OnDetachedEvent: func(ev ACPDetachedEvent) {
					detachedMu.Lock()
					detachedEvents = append(detachedEvents, ev)
					detachedMu.Unlock()
				},
			}
			prov.installDetachedHandler(fake.proc, sessionID, conv)

			done := make(chan acpPromptOutcome, 1)
			go func() {
				out := prov.runPrompt(
					context.Background(),
					fake.proc,
					sessionID,
					[]acpContentBlock{{Type: "text", Text: "initial prompt"}},
					conv,
					func(c StreamChunk) {
						chunksMu.Lock()
						chunks = append(chunks, c)
						chunksMu.Unlock()
					},
				)
				done <- out
			}()

			// 1. Primary prompt arrives.
			req1 := <-fake.reqs
			if req1.Method != "session/prompt" {
				t.Fatalf("first method = %q, want session/prompt", req1.Method)
			}
			fake.sendUpdate(sessionID, map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": "before steer"},
			})

			// 2. Mid-turn steer wakes runPrompt -> sends second session/prompt.
			steerWake <- struct{}{}
			req2 := <-fake.reqs
			if req2.Method != "session/prompt" {
				t.Fatalf("second method = %q, want session/prompt", req2.Method)
			}

			// 3. Agent immediately resolves prompt #1 while continuing work under prompt #2 (agy behavior).
			fake.sendPromptResult(req1.ID, primaryStop)

			// Give runPrompt a moment; it MUST NOT return early.
			select {
			case early := <-done:
				t.Fatalf("runPrompt returned prematurely when primary settled while steer was still active: %+v", early)
			case <-time.After(60 * time.Millisecond):
			}

			// 4. Steered prompt #2 streams thinking, tool call, and final answer.
			fake.sendUpdate(sessionID, map[string]any{
				"sessionUpdate": "agent_thought_chunk",
				"content":       map[string]any{"type": "text", "text": "adapting to steer"},
			})
			fake.sendUpdate(sessionID, map[string]any{
				"sessionUpdate": "tool_call",
				"toolCallId":    "tc_1",
				"title":         "Run tests",
				"kind":          "execute",
				"status":        "in_progress",
			})
			fake.sendUpdate(sessionID, map[string]any{
				"sessionUpdate": "tool_call_update",
				"toolCallId":    "tc_1",
				"status":        "completed",
			})
			fake.sendUpdate(sessionID, map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": "after steer final"},
			})
			fake.sendPromptResult(req2.ID, "end_turn")

			var out acpPromptOutcome
			select {
			case out = <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for steered runPrompt to finish")
			}

			if out.err != nil {
				t.Fatalf("runPrompt error = %v, want nil", out.err)
			}
			if len(out.steered) != 1 || out.steered[0].Content != "steered clarification" {
				t.Fatalf("steered = %+v, want 1 steered message", out.steered)
			}
			if out.resp == nil || !strings.Contains(out.resp.Content, "before steer") || !strings.Contains(out.resp.Content, "after steer final") {
				t.Fatalf("unexpected combined response: %+v", out.resp)
			}

			detachedMu.Lock()
			gotDetached := len(detachedEvents)
			detachedMu.Unlock()
			if gotDetached != 0 {
				t.Fatalf("expected 0 detached events during steered turn, got %d", gotDetached)
			}
		})
	}
}

func TestACPRunPromptNativeSteerCancelAfterPrimarySettled(t *testing.T) {
	fake := newFakeInMemoryACP(t)
	prov := &acpProvider{}
	sessionID := "acp_sess_cancel"

	steerWake := make(chan struct{}, 1)
	conv := &Conversation{
		SessionID: "ses_cancel",
		CWD:       t.TempDir(),
		SteerWake: steerWake,
		ClaimSteer: func() ([]Message, error) {
			return []Message{{Role: RoleUser, Content: "steer"}}, nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan acpPromptOutcome, 1)
	go func() {
		done <- prov.runPrompt(ctx, fake.proc, sessionID, []acpContentBlock{{Type: "text", Text: "first"}}, conv, nil)
	}()

	req1 := <-fake.reqs
	steerWake <- struct{}{}
	req2 := <-fake.reqs
	fake.sendPromptResult(req1.ID, "end_turn")
	time.Sleep(20 * time.Millisecond)

	// Cancel while prompt #2 is still running.
	cancel()
	cancelNotif := <-fake.reqs
	if cancelNotif.Method != "session/cancel" {
		t.Fatalf("expected session/cancel notification, got %q", cancelNotif.Method)
	}
	fake.sendPromptResult(req2.ID, "cancelled")

	select {
	case out := <-done:
		if out.abandoned {
			t.Fatal("expected clean cancellation of steered prompt, got abandoned=true")
		}
		if out.err == nil {
			t.Fatal("expected context canceled error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cancelled steered prompt to settle")
	}
}

func TestACPDetachedQueuePreservesWireOrder(t *testing.T) {
	fake := newFakeInMemoryACP(t)
	prov := &acpProvider{}
	sessionID := "acp_sess_order"

	const total = 25
	var mu sync.Mutex
	var received []string
	allDone := make(chan struct{})

	conv := &Conversation{
		SessionID: "ses_order",
		CWD:       t.TempDir(),
		OnDetachedEvent: func(ev ACPDetachedEvent) {
			if ev.Text == "" {
				return
			}
			mu.Lock()
			received = append(received, ev.Text)
			n := len(received)
			mu.Unlock()
			if n == total {
				close(allDone)
			}
		},
	}
	prov.installDetachedHandler(fake.proc, sessionID, conv)

	for i := 0; i < total; i++ {
		fake.sendUpdate(sessionID, map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": fmt.Sprintf("[%02d]", i)},
		})
	}

	select {
	case <-allDone:
	case <-time.After(2 * time.Second):
		mu.Lock()
		got := len(received)
		mu.Unlock()
		t.Fatalf("timed out waiting for detached updates: got %d/%d", got, total)
	}

	mu.Lock()
	defer mu.Unlock()
	for i := 0; i < total; i++ {
		want := fmt.Sprintf("[%02d]", i)
		if received[i] != want {
			t.Fatalf("detached update %d = %q, want %q (full=%v)", i, received[i], want, received)
		}
	}
}
