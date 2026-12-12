package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/openai/openai-go/responses"
)

const (
	responsesTurnStateHeader = "X-Codex-Turn-State"
	responsesWSBetaHeader    = "responses_websockets=2026-02-06"
	responsesWSDialTimeout   = 10 * time.Second
)

// responsesWSUnsupported caches base URLs whose upstream rejected WebSocket
// upgrades (e.g. 404/405/426/501) so third-party relays go straight to HTTP SSE
// after a single probe.
var (
	responsesWSCompatMu    sync.RWMutex
	responsesWSUnsupported = map[string]bool{}
)

func isResponsesWSUnsupported(baseURL string) bool {
	responsesWSCompatMu.RLock()
	bad := responsesWSUnsupported[strings.TrimRight(strings.TrimSpace(baseURL), "/")]
	responsesWSCompatMu.RUnlock()
	return bad
}

func markResponsesWSUnsupported(baseURL string) {
	key := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if key == "" {
		return
	}
	responsesWSCompatMu.Lock()
	responsesWSUnsupported[key] = true
	responsesWSCompatMu.Unlock()
}

func responsesWSEnabledForBase(baseURL string, forceWS bool) bool {
	if forceWS {
		return true
	}
	if v := strings.TrimSpace(os.Getenv("PINECODE_RESPONSES_WS")); v == "1" || strings.EqualFold(v, "true") {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(baseURL))
	if strings.HasPrefix(lower, "ws://") || strings.HasPrefix(lower, "wss://") {
		return true
	}
	return false
}

func buildResponsesWSURL(baseURL string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		trimmed = openAIResponsesBaseURL
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", err
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported responses websocket scheme %q", u.Scheme)
	}
	if !strings.HasSuffix(u.Path, "/responses") {
		u.Path = strings.TrimRight(u.Path, "/") + "/responses"
	}
	return u.String(), nil
}

// streamWebSocket sends a Responses request over WebSocket (chaining
// previous_response_id with incremental delta inputs when TurnState matches a
// prior completed response in the same turn). Returns (resp, fallbackToHTTP, err).
func (p *openAIResponsesProvider) streamWebSocket(
	ctx context.Context,
	messages []Message,
	tools []ToolDefinition,
	onChunk func(StreamChunk),
) (*Response, bool, error) {
	wsURL, err := buildResponsesWSURL(p.baseURL)
	if err != nil {
		return nil, true, err
	}

	turnState := TurnStateFromContext(ctx)
	cacheKey := SessionCacheKey(ctx)

	reqHeaders := http.Header{}
	reqHeaders.Set("Openai-Beta", responsesWSBetaHeader)
	if p.apiKey != "" {
		reqHeaders.Set("Authorization", "Bearer "+p.apiKey)
	}
	for k, v := range p.extraHeaders {
		if validRowHeader(k, v) {
			reqHeaders.Set(k, v)
		}
	}
	if sticky := turnState.TurnStateHeader(); sticky != "" {
		reqHeaders.Set(responsesTurnStateHeader, sticky)
	}

	dialer := websocket.Dialer{
		HandshakeTimeout: responsesWSDialTimeout,
		Proxy:            http.ProxyFromEnvironment,
	}
	dialCtx, cancelDial := context.WithTimeout(ctx, responsesWSDialTimeout)
	conn, httpResp, dialErr := dialer.DialContext(dialCtx, wsURL, reqHeaders)
	cancelDial()
	if httpResp != nil && httpResp.Body != nil {
		defer func() { _ = httpResp.Body.Close() }()
	}
	if dialErr != nil {
		if httpResp != nil {
			switch httpResp.StatusCode {
			case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed,
				http.StatusUpgradeRequired, http.StatusNotImplemented:
				markResponsesWSUnsupported(p.baseURL)
			}
		}
		turnState.MarkWSFailed()
		return nil, true, dialErr
	}
	defer func() { _ = conn.Close() }()

	if httpResp != nil {
		if token := httpResp.Header.Get(responsesTurnStateHeader); token != "" {
			turnState.RecordTurnStateHeader(token)
		}
	}

	// Build full or incremental request payload.
	payloadMap, err := p.buildWSCreatePayload(messages, tools, cacheKey, turnState)
	if err != nil {
		return nil, true, err
	}
	if err := conn.WriteJSON(payloadMap); err != nil {
		turnState.MarkWSFailed()
		return nil, true, err
	}

	// Cancel blocked reads promptly when ctx cancels.
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetReadDeadline(time.Now())
		case <-stopWatch:
		}
	}()

	var fullContent, reasoning string
	var toolCalls []ToolCall
	streamingCalls := make(map[string]ToolCall)
	var reasoningItems []json.RawMessage
	var inputTokens, outputTokens, cachedInputTokens, reasoningTokens int
	var completedResponseID string
	stopReason := ""
	serviceTier := ""
	terminal := ""
	incompleteReason := ""
	emitted := false

	emit := func(c StreamChunk) {
		if onChunk == nil {
			return
		}
		emitted = true
		onChunk(c)
	}

	for {
		_, rawMsg, readErr := conn.ReadMessage()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, false, fmt.Errorf("openai responses ws: %w", ctx.Err())
			}
			if !emitted {
				turnState.MarkWSFailed()
				return nil, true, readErr
			}
			return nil, false, fmt.Errorf("openai responses ws: %w", &streamTransportError{cause: readErr, emitted: true})
		}

		var ev responses.ResponseStreamEventUnion
		if err := json.Unmarshal(rawMsg, &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "response.output_text.delta":
			if d := ev.Delta.OfString; d != "" {
				fullContent += d
				emit(StreamChunk{TextDelta: d})
			}
		case "response.reasoning_summary_part.added":
			if sep := reasoningPartSeparator(reasoning); sep != "" {
				reasoning += sep
				emit(StreamChunk{ReasoningDelta: sep})
			}
		case "response.reasoning_summary_text.delta", "response.reasoning_summary.delta":
			if d := ev.Delta.OfString; d != "" {
				reasoning += d
				emit(StreamChunk{ReasoningDelta: d})
			}
		case "response.output_item.added":
			if ev.Item.Type == "function_call" && strings.TrimSpace(ev.Item.Name) != "" {
				streamingCalls[ev.Item.ID] = ToolCall{ID: ev.Item.CallID, Name: ev.Item.Name}
				emit(StreamChunk{ToolCallNamed: &ToolCall{
					ID:   ev.Item.CallID,
					Name: ev.Item.Name,
				}})
			}
		case "response.function_call_arguments.delta":
			if tc, ok := streamingCalls[ev.ItemID]; ok && ev.Delta.OfString != "" {
				tc.InputJSON = ev.Delta.OfString
				emit(StreamChunk{ToolCallDelta: &tc})
			}
		case "response.output_item.done":
			switch ev.Item.Type {
			case "function_call":
				tc := ToolCall{
					ID:        ev.Item.CallID,
					Name:      ev.Item.Name,
					InputJSON: ev.Item.Arguments,
				}
				toolCalls = append(toolCalls, tc)
				emit(StreamChunk{ToolCall: &tc})
			case "reasoning":
				if raw := strings.TrimSpace(ev.Item.RawJSON()); raw != "" {
					reasoningItems = append(reasoningItems, json.RawMessage(raw))
				}
			}
		case "response.completed":
			terminal = ev.Type
			completedResponseID = ev.Response.ID
			serviceTier = string(ev.Response.ServiceTier)
			inputTokens = int(ev.Response.Usage.InputTokens)
			outputTokens = int(ev.Response.Usage.OutputTokens)
			cachedInputTokens = int(ev.Response.Usage.InputTokensDetails.CachedTokens)
			reasoningTokens = int(ev.Response.Usage.OutputTokensDetails.ReasoningTokens)
		case "response.incomplete":
			terminal = ev.Type
			completedResponseID = ev.Response.ID
			serviceTier = string(ev.Response.ServiceTier)
			inputTokens = int(ev.Response.Usage.InputTokens)
			outputTokens = int(ev.Response.Usage.OutputTokens)
			cachedInputTokens = int(ev.Response.Usage.InputTokensDetails.CachedTokens)
			reasoningTokens = int(ev.Response.Usage.OutputTokensDetails.ReasoningTokens)
			switch reason := ev.Response.IncompleteDetails.Reason; reason {
			case "max_output_tokens":
				stopReason = "max_tokens"
			case "content_filter":
				stopReason = "content_filter"
			default:
				incompleteReason = reason
			}
		case "error":
			return nil, !emitted, responsesStreamEventError("openai responses ws",
				responsesFailureMessage(ev.Code, ev.Message), ev.RawJSON(), "openai responses ws error", emitted)
		case "response.failed":
			return nil, !emitted, responsesStreamEventError("openai responses ws",
				responsesFailureMessage(string(ev.Response.Error.Code), ev.Response.Error.Message),
				ev.Response.Error.RawJSON(), "openai responses ws failed", emitted)
		}

		if terminal != "" {
			break
		}
	}

	if terminal == "" || incompleteReason != "" {
		return nil, false, fmt.Errorf("openai responses ws: incomplete response (%s)", incompleteReason)
	}
	if completedResponseID != "" {
		turnState.RecordCompletedResponse(completedResponseID, messages)
	}
	if stopReason == "" {
		stopReason = codexStopReason(toolCalls)
	}
	return &Response{
		Content:            fullContent,
		Reasoning:          reasoning,
		ReasoningSignature: p.encodeReasoningItems(reasoningItems),
		ToolCalls:          toolCalls,
		StopReason:         stopReason,
		ServiceTier:        serviceTier,
		InputTokens:        inputTokens,
		OutputTokens:       outputTokens,
		CachedInputTokens:  cachedInputTokens,
		ReasoningTokens:    reasoningTokens,
	}, false, nil
}

func (p *openAIResponsesProvider) buildWSCreatePayload(
	messages []Message,
	tools []ToolDefinition,
	cacheKey string,
	turnState *ResponsesTurnState,
) (map[string]any, error) {
	// Incremental chaining: if this turn already completed a response on this
	// endpoint and messages strictly extend that prefix, send only the trailing
	// delta items together with previous_response_id.
	var params responses.ResponseNewParams
	prevID, prefixCount := turnState.IncrementalBase(messages)
	if prevID != "" && prefixCount > 0 && prefixCount < len(messages) {
		deltaMsgs := messages[prefixCount:]
		// Preserve leading system instructions if any existed in the prefix.
		var sysMsgs []Message
		for _, m := range messages[:prefixCount] {
			if m.Role == RoleSystem {
				sysMsgs = append(sysMsgs, m)
			}
		}
		combined := make([]Message, 0, len(sysMsgs)+len(deltaMsgs))
		combined = append(combined, sysMsgs...)
		combined = append(combined, deltaMsgs...)
		params = p.buildParams(combined, tools)
	} else {
		params = p.buildParams(messages, tools)
	}

	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	payload["type"] = "response.create"
	if cacheKey != "" {
		payload["prompt_cache_key"] = cacheKey
	}
	if prevID != "" && prefixCount > 0 && prefixCount < len(messages) {
		payload["previous_response_id"] = prevID
	}
	return payload, nil
}

// CompactRemote invokes OpenAI's optional POST /responses/compact endpoint to
// compact conversation history server-side. Callers fall back to local summary
// compaction when an upstream does not support this endpoint.
func (p *openAIResponsesProvider) CompactRemote(ctx context.Context, messages []Message) (string, error) {
	params := p.buildParams(messages, nil)
	rawBody, err := json.Marshal(map[string]any{
		"model":        p.model,
		"instructions": params.Instructions,
		"input":        params.Input,
	})
	if err != nil {
		return "", err
	}

	endpoint := strings.TrimRight(p.baseURL, "/") + "/responses/compact"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	applyRowHeaders(req, p.extraHeaders)

	hc := p.httpClient
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("responses/compact returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		OutputText string `json:"output_text"`
		Summary    string `json:"summary"`
		Output     []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("decode responses/compact: %w", err)
	}
	if s := strings.TrimSpace(parsed.Summary); s != "" {
		return s, nil
	}
	if s := strings.TrimSpace(parsed.OutputText); s != "" {
		return s, nil
	}
	var b strings.Builder
	for _, item := range parsed.Output {
		for _, c := range item.Content {
			if strings.TrimSpace(c.Text) != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(strings.TrimSpace(c.Text))
			}
		}
	}
	if b.Len() == 0 {
		return "", errors.New("responses/compact returned empty compaction output")
	}
	return b.String(), nil
}
