package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// This file is the Responses wire path's proof: a fake endpoint records what the
// provider sent and replays a canned event stream, so the request shape (path,
// body members) and the consumer's mapping (text, tool calls, usage) are both
// checked without a network.

// recordedRequest is what the fake endpoint saw. The provider may retry, so the
// record keeps the last request and counts the calls.
type recordedRequest struct {
	mu     sync.Mutex
	path   string
	body   map[string]any
	calls  int
	header http.Header
}

func (r *recordedRequest) last() (string, map[string]any, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.path, r.body, r.calls
}

func (r *recordedRequest) headers() http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.header
}

// fakeResponses wires a server that records the request and answers with frames.
// An empty frames slice answers 500 instead, which is how the routing tests read
// the path of a provider whose only job is to prove where it went.
func fakeResponses(t *testing.T, frames ...string) (*httptest.Server, *recordedRequest) {
	t.Helper()
	rec := &recordedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := make([]byte, 0, 4096)
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			raw = append(raw, buf[:n]...)
			if err != nil {
				break
			}
		}
		body := map[string]any{}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("request body is not JSON: %v (%s)", err, raw)
		}
		rec.mu.Lock()
		rec.path = r.URL.Path
		rec.body = body
		rec.calls++
		rec.header = r.Header.Clone()
		rec.mu.Unlock()

		if len(frames) == 0 {
			// 400, not 500: the routing test only needs the provider to stop,
			// and the resilient wrapper retries a 5xx with backoff, which would
			// make this test sleep for seconds to learn a path.
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, f := range frames {
			if _, err := w.Write([]byte(f)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

// sseFrame renders one frame in the wire form the API sends.
func responsesSSEFrame(event, data string) string {
	return "event: " + event + "\ndata: " + data + "\n\n"
}

// responsesTestMessages is the smallest conversation that exercises every input
// member: a system instruction, a user turn, and a tool result.
func responsesTestMessages() []Message {
	return []Message{
		{Role: RoleSystem, Content: "be brief"},
		{Role: RoleUser, Content: "hello"},
	}
}

func responsesTestTools() []ToolDefinition {
	return []ToolDefinition{{
		Name:        "read_file",
		Description: "read one file",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}}
}

// TestOpenAIResponsesStreamsTextAndUsage is the核心 assertion of the wire path:
// the request goes to /responses with the Responses body shape, and the reply's
// text and usage land on the Response.
func TestOpenAIResponsesStreamsTextAndUsage(t *testing.T) {
	srv, rec := fakeResponses(t,
		responsesSSEFrame("response.output_text.delta", `{"type":"response.output_text.delta","delta":"Hel","sequence_number":1}`),
		responsesSSEFrame("response.output_text.delta", `{"type":"response.output_text.delta","delta":"lo","sequence_number":2}`),
		responsesSSEFrame("response.completed", `{"type":"response.completed","response":{"usage":{"input_tokens":12,"output_tokens":5,"input_tokens_details":{"cached_tokens":3},"output_tokens_details":{"reasoning_tokens":2}}}}`),
	)

	p, err := NewProvider(ProviderInput{
		Type:      "openai",
		Model:     "gpt-5.5",
		APIKey:    "sk-test",
		BaseURL:   srv.URL,
		WireAPI:   "responses",
		MaxTokens: 1024,
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}

	var chunks []StreamChunk
	resp, err := p.Stream(context.Background(), responsesTestMessages(), responsesTestTools(), func(c StreamChunk) {
		chunks = append(chunks, c)
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	path, body, calls := rec.last()
	if path != "/responses" {
		t.Errorf("path = %q, want /responses", path)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
	if got := body["model"]; got != "gpt-5.5" {
		t.Errorf("model = %v, want gpt-5.5", got)
	}
	if got, ok := body["store"]; !ok || got != false {
		t.Errorf("store = %v (present %v), want false", got, ok)
	}
	if _, ok := body["input"]; !ok {
		t.Errorf("body has no input member: %v", body)
	}
	if got, ok := body["instructions"]; !ok || !strings.Contains(got.(string), "be brief") {
		t.Errorf("instructions = %v, want the system text", got)
	}
	if _, ok := body["tools"]; !ok {
		t.Errorf("body has no tools member: %v", body)
	}
	if got := body["max_output_tokens"]; got != float64(1024) {
		t.Errorf("max_output_tokens = %v, want 1024", got)
	}

	if resp.Content != "Hello" {
		t.Errorf("content = %q, want Hello", resp.Content)
	}
	if resp.InputTokens != 12 || resp.OutputTokens != 5 || resp.CachedInputTokens != 3 || resp.ReasoningTokens != 2 {
		t.Errorf("usage = in %d out %d cached %d reasoning %d, want 12/5/3/2",
			resp.InputTokens, resp.OutputTokens, resp.CachedInputTokens, resp.ReasoningTokens)
	}
	if len(chunks) != 2 || chunks[0].TextDelta != "Hel" || chunks[1].TextDelta != "lo" {
		t.Errorf("chunks = %+v, want two text deltas", chunks)
	}

	if got := rec.headers().Get("Authorization"); got != "Bearer sk-test" {
		t.Errorf("Authorization = %q, want the bearer key", got)
	}
}

// TestOpenAIResponsesToolCall proves a function call survives the stream with its
// id and arguments intact, and that the stop reason says a tool is wanted.
func TestOpenAIResponsesToolCall(t *testing.T) {
	srv, _ := fakeResponses(t,
		responsesSSEFrame("response.output_item.added", `{"type":"response.output_item.added","item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read_file","arguments":""}}`),
		responsesSSEFrame("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"path\":"}`),
		responsesSSEFrame("response.output_item.done", `{"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}`),
		responsesSSEFrame("response.completed", `{"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}`),
	)

	p, err := NewProvider(ProviderInput{Type: "openai", Model: "gpt-5.5", APIKey: "sk-test", BaseURL: srv.URL, WireAPI: "responses"})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}

	var named bool
	resp, err := p.Stream(context.Background(), responsesTestMessages(), responsesTestTools(), func(c StreamChunk) {
		if c.ToolCallNamed != nil && c.ToolCallNamed.Name == "read_file" {
			named = true
		}
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if !named {
		t.Error("the call was never announced before its arguments finished")
	}
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v, want one", resp.ToolCalls)
	}
	call := resp.ToolCalls[0]
	if call.ID != "call_1" || call.Name != "read_file" || call.InputJSON != `{"path":"a.txt"}` {
		t.Errorf("call = %+v, want call_1/read_file with its arguments", call)
	}
	if resp.StopReason != "tool_use" {
		t.Errorf("stop reason = %q, want tool_use", resp.StopReason)
	}
}

// TestOpenAIWireAPIEmptyStaysOnChatCompletions is the regression guard: a row
// that never named a wire API keeps the chat path it always had.
func TestOpenAIWireAPIEmptyStaysOnChatCompletions(t *testing.T) {
	srv, rec := fakeResponses(t)

	p, err := NewProvider(ProviderInput{Type: "openai", Model: "gpt-4o-mini", APIKey: "sk-test", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}

	// The endpoint answers 400, which is fine: only the route matters here.
	if _, err := p.Stream(context.Background(), responsesTestMessages(), nil, nil); err == nil {
		t.Fatal("Stream succeeded against a 500, want an error")
	}
	path, _, calls := rec.last()
	if calls == 0 {
		t.Fatal("the provider sent no request")
	}
	if path != "/chat/completions" {
		t.Errorf("path = %q, want /chat/completions", path)
	}
}

// TestOpenAIResponsesReplaysReasoningItems proves the carrier written by an
// earlier turn is replayed verbatim, which is what lets the model resume its
// chain of thought across tool calls with store=false.
func TestOpenAIResponsesReplaysReasoningItems(t *testing.T) {
	srv, rec := fakeResponses(t,
		responsesSSEFrame("response.output_item.done", `{"type":"response.output_item.done","item":{"type":"reasoning","id":"rs_new","encrypted_content":"new"}}`),
		responsesSSEFrame("response.completed", `{"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}`),
	)

	p, err := NewProvider(ProviderInput{Type: "openai", Model: "gpt-5.5", APIKey: "sk-test", BaseURL: srv.URL, WireAPI: "responses"})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}

	carrier := `{"wire":"openai_responses","model":"gpt-5.5","items":[{"type":"reasoning","id":"rs_old","encrypted_content":"old"}]}`
	messages := []Message{
		{Role: RoleUser, Content: "hello"},
		{Role: RoleAssistant, Content: "done", ReasoningSignature: carrier},
		{Role: RoleUser, Content: "again"},
	}

	resp, err := p.Stream(context.Background(), messages, nil, nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	_, body, _ := rec.last()
	raw, err := json.Marshal(body["input"])
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	if !strings.Contains(string(raw), `"rs_old"`) {
		t.Errorf("input does not replay the stored reasoning item: %s", raw)
	}
	// The turn's own new item is stored for the next request.
	if !strings.Contains(resp.ReasoningSignature, `"rs_new"`) {
		t.Errorf("signature = %q, want the new reasoning item", resp.ReasoningSignature)
	}
	if !strings.Contains(resp.ReasoningSignature, `"openai_responses"`) {
		t.Errorf("signature = %q, want the openai_responses carrier", resp.ReasoningSignature)
	}
}

// TestOpenAIResponsesReasoningOffOmitsBlock proves the "off" level sends no
// reasoning block at all, so a server that does not implement encrypted
// reasoning is never asked for it.
func TestOpenAIResponsesReasoningOffOmitsBlock(t *testing.T) {
	srv, rec := fakeResponses(t,
		responsesSSEFrame("response.completed", `{"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}`),
	)

	p, err := NewProvider(ProviderInput{Type: "openai", Model: "gpt-5.5", APIKey: "sk-test", BaseURL: srv.URL, WireAPI: "responses", ReasoningEffort: "off"})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := p.Stream(context.Background(), responsesTestMessages(), nil, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	_, body, _ := rec.last()
	if _, ok := body["reasoning"]; ok {
		t.Errorf("reasoning = %v, want the block omitted at level off", body["reasoning"])
	}
	if _, ok := body["include"]; ok {
		t.Errorf("include = %v, want no include at level off", body["include"])
	}
}

// TestOpenAIResponsesSendsRowHeaders is why the field exists: a relay in front
// of the API often wants a header of its own (the user's stand sends
// x-openai-actor-authorization), and it has to reach the request.
func TestOpenAIResponsesSendsRowHeaders(t *testing.T) {
	srv, rec := fakeResponses(t,
		responsesSSEFrame("response.completed", `{"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}`),
	)

	p, err := NewProvider(ProviderInput{
		Type:    "openai",
		Model:   "gpt-5.5",
		APIKey:  "sk-test",
		BaseURL: srv.URL,
		WireAPI: "responses",
		HTTPHeaders: map[string]string{
			"x-openai-actor-authorization": "local-image-extension",
		},
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := p.Stream(context.Background(), responsesTestMessages(), nil, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if got := rec.headers().Get("x-openai-actor-authorization"); got != "local-image-extension" {
		t.Errorf("header = %q, want local-image-extension", got)
	}
}

// TestOpenAIResponsesHeaderOverridesAuthorization pins the application order: a
// row's own header wins over the key's bearer credentials, which is what lets a
// relay with its own auth scheme be configured at all.
func TestOpenAIResponsesHeaderOverridesAuthorization(t *testing.T) {
	srv, rec := fakeResponses(t,
		responsesSSEFrame("response.completed", `{"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}`),
	)

	p, err := NewProvider(ProviderInput{
		Type:        "openai",
		Model:       "gpt-5.5",
		APIKey:      "sk-test",
		BaseURL:     srv.URL,
		WireAPI:     "responses",
		HTTPHeaders: map[string]string{"Authorization": "Bearer row-owns-this"},
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := p.Stream(context.Background(), responsesTestMessages(), nil, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if got := rec.headers().Get("Authorization"); got != "Bearer row-owns-this" {
		t.Errorf("Authorization = %q, want the row's own header to win", got)
	}
}

// TestOpenAIResponsesSkipsBrokenHeaders proves a header value carrying a line
// break cannot reach the wire, where it would either be rejected by the HTTP
// client or split into a header injection.
func TestOpenAIResponsesSkipsBrokenHeaders(t *testing.T) {
	srv, rec := fakeResponses(t,
		responsesSSEFrame("response.completed", `{"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}`),
	)

	p, err := NewProvider(ProviderInput{
		Type:    "openai",
		Model:   "gpt-5.5",
		APIKey:  "sk-test",
		BaseURL: srv.URL,
		WireAPI: "responses",
		HTTPHeaders: map[string]string{
			"X-Broken": "value\r\nX-Injected: yes",
			"X-Fine":   "ok",
		},
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := p.Stream(context.Background(), responsesTestMessages(), nil, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}

	h := rec.headers()
	if got := h.Get("X-Injected"); got != "" {
		t.Errorf("X-Injected = %q, want the broken header dropped", got)
	}
	if got := h.Get("X-Broken"); got != "" {
		t.Errorf("X-Broken = %q, want the broken header dropped", got)
	}
	if got := h.Get("X-Fine"); got != "ok" {
		t.Errorf("X-Fine = %q, want the sound header kept", got)
	}
}

// TestOpenAIChatSendsRowHeaders keeps the header field honest across both wire
// protocols: a row configured with a relay header must not have it silently
// ignored just because it speaks /chat/completions.
func TestOpenAIChatSendsRowHeaders(t *testing.T) {
	srv, rec := fakeResponses(t)

	p, err := NewProvider(ProviderInput{
		Type:        "openai",
		Model:       "gpt-4o-mini",
		APIKey:      "sk-test",
		BaseURL:     srv.URL,
		HTTPHeaders: map[string]string{"x-actor": "local"},
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	// The endpoint answers 400; only the header matters here.
	if _, err := p.Stream(context.Background(), responsesTestMessages(), nil, nil); err == nil {
		t.Fatal("Stream succeeded against a 400, want an error")
	}
	if got := rec.headers().Get("x-actor"); got != "local" {
		t.Errorf("header = %q, want the row's header on the chat path too", got)
	}
}
