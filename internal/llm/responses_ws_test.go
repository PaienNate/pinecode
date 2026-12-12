package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/lxzan/gws"
)

func isWSUpgradeRequest(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket")
}

type testResponsesWSServerHandler struct {
	gws.BuiltinEventHandler
	t                *testing.T
	mu               *sync.Mutex
	callNum          *int
	receivedPayloads *[]map[string]any
}

func (h *testResponsesWSServerHandler) OnMessage(socket *gws.Conn, msg *gws.Message) {
	defer func() { _ = msg.Close() }()
	var payload map[string]any
	if err := json.Unmarshal(msg.Bytes(), &payload); err != nil {
		h.t.Errorf("unmarshal create payload: %v", err)
		return
	}
	h.mu.Lock()
	*h.callNum++
	n := *h.callNum
	*h.receivedPayloads = append(*h.receivedPayloads, payload)
	h.mu.Unlock()

	writeEvent := func(v map[string]any) {
		raw, _ := json.Marshal(v)
		_ = socket.WriteMessage(gws.OpcodeText, raw)
	}

	if n == 1 {
		writeEvent(map[string]any{
			"type": "response.output_item.done",
			"item": map[string]any{
				"type":      "function_call",
				"id":        "fc_1",
				"call_id":   "call_1",
				"name":      "read",
				"arguments": `{"path":"a.go"}`,
			},
		})
		writeEvent(map[string]any{
			"type": "response.completed",
			"response": map[string]any{
				"id":    "resp_ws_1",
				"usage": map[string]any{"input_tokens": 10, "output_tokens": 4},
			},
		})
	} else {
		writeEvent(map[string]any{
			"type":  "response.output_text.delta",
			"delta": "done!",
		})
		writeEvent(map[string]any{
			"type": "response.completed",
			"response": map[string]any{
				"id":    "resp_ws_2",
				"usage": map[string]any{"input_tokens": 12, "output_tokens": 3},
			},
		})
	}
}

func TestOpenAIResponsesStickyPromptCacheKeyAndTurnState(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var seenHeaders []string
	var seenCacheKeys []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		seenHeaders = append(seenHeaders, r.Header.Get(responsesTurnStateHeader))
		if k, ok := body["prompt_cache_key"].(string); ok {
			seenCacheKeys = append(seenCacheKeys, k)
		}
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set(responsesTurnStateHeader, "sticky-turn-token-1")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n"))
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}}\n\n"))
	}))
	defer srv.Close()

	prov := newOpenAIResponsesProvider(ProviderInput{
		BaseURL: srv.URL + "/v1",
		APIKey:  "sk-test",
		Model:   "gpt-5",
	}, srv.Client())

	// Turn 1: two steps share the same ResponsesTurnState.
	turn1Ctx := WithResponsesTurnState(WithSessionCacheKey(context.Background(), "ses_42"), NewResponsesTurnState())
	if _, err := prov.Stream(turn1Ctx, []Message{{Role: RoleUser, Content: "step 1"}}, nil, nil); err != nil {
		t.Fatalf("turn1 step1: %v", err)
	}
	if _, err := prov.Stream(turn1Ctx, []Message{{Role: RoleUser, Content: "step 2"}}, nil, nil); err != nil {
		t.Fatalf("turn1 step2: %v", err)
	}

	// Turn 2: fresh ResponsesTurnState resets X-Codex-Turn-State while keeping prompt_cache_key.
	turn2Ctx := WithResponsesTurnState(WithSessionCacheKey(context.Background(), "ses_42"), NewResponsesTurnState())
	if _, err := prov.Stream(turn2Ctx, []Message{{Role: RoleUser, Content: "next turn"}}, nil, nil); err != nil {
		t.Fatalf("turn2: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seenHeaders) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(seenHeaders))
	}
	if seenHeaders[0] != "" || seenHeaders[1] != "sticky-turn-token-1" || seenHeaders[2] != "" {
		t.Fatalf("unexpected sticky headers across turns: %q", seenHeaders)
	}
	for i, key := range seenCacheKeys {
		if key != "pinecode:ses_42" {
			t.Fatalf("request %d prompt_cache_key=%q, want pinecode:ses_42", i, key)
		}
	}
}

func TestOpenAIResponsesWebSocketIncrementalChaining(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var receivedPayloads []map[string]any
	callNum := 0

	respHeader := http.Header{}
	respHeader.Set(responsesTurnStateHeader, "ws-sticky-1")
	upgrader := gws.NewUpgrader(&testResponsesWSServerHandler{
		t:                t,
		mu:               &mu,
		callNum:          &callNum,
		receivedPayloads: &receivedPayloads,
	}, &gws.ServerOption{
		ResponseHeader: respHeader,
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isWSUpgradeRequest(r) {
			http.Error(w, "expected websocket", http.StatusUpgradeRequired)
			return
		}
		socket, err := upgrader.Upgrade(w, r)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		go socket.ReadLoop()
	}))
	defer srv.Close()

	prov := newOpenAIResponsesProvider(ProviderInput{
		BaseURL: srv.URL + "/v1",
		APIKey:  "sk-test",
		Model:   "gpt-5",
	}, srv.Client())
	prov.forceWS = true

	ctx := WithResponsesTurnState(WithSessionCacheKey(context.Background(), "ses_ws"), NewResponsesTurnState())
	step1Msgs := []Message{
		{Role: RoleSystem, Content: "sys"},
		{Role: RoleUser, Content: "read a.go"},
	}
	res1, err := prov.Stream(ctx, step1Msgs, nil, nil)
	if err != nil {
		t.Fatalf("ws step 1: %v", err)
	}
	if len(res1.ToolCalls) != 1 || res1.ToolCalls[0].Name != "read" {
		t.Fatalf("unexpected step1 response: %+v", res1)
	}

	step2Msgs := make([]Message, 0, len(step1Msgs)+2)
	step2Msgs = append(step2Msgs, step1Msgs...)
	step2Msgs = append(step2Msgs,
		Message{Role: RoleAssistant, ToolCalls: res1.ToolCalls},
		Message{Role: RoleTool, ToolCallID: "call_1", Content: "package main"},
	)
	var streamed strings.Builder
	res2, err := prov.Stream(ctx, step2Msgs, nil, func(ch StreamChunk) {
		streamed.WriteString(ch.TextDelta)
	})
	if err != nil {
		t.Fatalf("ws step 2: %v", err)
	}
	if res2.Content != "done!" || streamed.String() != "done!" {
		t.Fatalf("unexpected step2 content: %q / streamed=%q", res2.Content, streamed.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(receivedPayloads) != 2 {
		t.Fatalf("expected 2 WS payloads, got %d", len(receivedPayloads))
	}
	if receivedPayloads[0]["type"] != "response.create" {
		t.Fatalf("payload 0 type = %v", receivedPayloads[0]["type"])
	}
	if prevID, _ := receivedPayloads[1]["previous_response_id"].(string); prevID != "resp_ws_1" {
		t.Fatalf("expected payload 1 previous_response_id=resp_ws_1, got %q", prevID)
	}
	rawInput, _ := json.Marshal(receivedPayloads[1]["input"])
	if strings.Contains(string(rawInput), "read a.go") {
		t.Fatalf("expected incremental WS delta to omit already-sent user prompt, got: %s", string(rawInput))
	}
}

func TestOpenAIResponsesWebSocketFallsBackToHTTPSSEAndRemoteCompact(t *testing.T) {
	t.Parallel()

	var wsAttempts, httpAttempts int
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/responses/compact") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"summary":"compacted summary text"}`))
			return
		}
		if isWSUpgradeRequest(r) {
			mu.Lock()
			wsAttempts++
			mu.Unlock()
			http.Error(w, "ws not supported", http.StatusNotFound)
			return
		}
		mu.Lock()
		httpAttempts++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"sse-ok\"}\n\n"))
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_sse\",\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}}\n\n"))
	}))
	defer srv.Close()

	prov := newOpenAIResponsesProvider(ProviderInput{
		BaseURL: srv.URL + "/v1",
		APIKey:  "sk-test",
		Model:   "gpt-5",
	}, srv.Client())
	prov.forceWS = true

	res1, err := prov.Stream(context.Background(), []Message{{Role: RoleUser, Content: "hello"}}, nil, nil)
	if err != nil || res1.Content != "sse-ok" {
		t.Fatalf("call 1 fallback failed: res=%+v err=%v", res1, err)
	}
	res2, err := prov.Stream(context.Background(), []Message{{Role: RoleUser, Content: "again"}}, nil, nil)
	if err != nil || res2.Content != "sse-ok" {
		t.Fatalf("call 2 failed: res=%+v err=%v", res2, err)
	}

	mu.Lock()
	wsCount, httpCount := wsAttempts, httpAttempts
	mu.Unlock()
	if wsCount != 1 || httpCount != 2 {
		t.Fatalf("expected 1 WS probe + 2 HTTP SSE calls, got ws=%d http=%d", wsCount, httpCount)
	}

	summary, err := prov.CompactRemote(context.Background(), []Message{{Role: RoleUser, Content: "long history"}})
	if err != nil || summary != "compacted summary text" {
		t.Fatalf("CompactRemote: summary=%q err=%v", summary, err)
	}
}
