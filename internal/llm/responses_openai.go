package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"

	"auth/internal/host/version"
)

// The OpenAI Responses API over a plain API key: the second wire protocol an
// `openai` row may name (providers[].wire_api / provider.wireAPI). It exists for
// the endpoints that implement Responses without being the Codex backend - the
// official API, and the relays that front it - whose credential is a bearer key
// rather than a ChatGPT OAuth token.
//
// The request body and the event stream are the shared ones: buildResponsesParams
// assembles the former, consumeResponsesStream reads the latter. What lives here
// is what is this provider's own: the key it authenticates with, the headers the
// row adds, the level mapping, and the carrier its reasoning items travel in.

// Wire API names a row may name. An empty value means WireAPIChat, so rows made
// before the field existed keep the protocol they always spoke.
const (
	WireAPIChat      = "chat"
	WireAPIResponses = "responses"
)

// responsesCarrierWire marks the reasoning carrier this provider writes. It is
// the protocol name, not the wire_api value: a signature written by the chat
// path or by another provider must never be replayed here, and the model check
// in decodeReasoningItems covers the rest.
const responsesCarrierWire = "openai_responses"

// openAIResponsesBaseURL is where a row with no api_base goes: the official
// endpoint, whose Responses resource lives under /v1.
const openAIResponsesBaseURL = "https://api.openai.com/v1"

// normalizeWireAPI folds a configured wire API onto one of the two names. An
// unrecognised value is returned as written, lower cased, so the caller's error
// can name what the row actually said.
func normalizeWireAPI(v string) string {
	switch trimmed := strings.ToLower(strings.TrimSpace(v)); trimmed {
	case "", WireAPIChat:
		return WireAPIChat
	default:
		return trimmed
	}
}

// openAIResponsesProvider implements Provider over the Responses API with a
// bearer API key.
type openAIResponsesProvider struct {
	client       openai.Client
	httpClient   *http.Client
	baseURL      string
	apiKey       string
	extraHeaders map[string]string
	forceWS      bool
	model        string
	maxTokens    int
	temp         float64
	tempSet      bool
	topP         *float64
	// effort is the reasoning level already mapped to what the API takes: empty
	// disables the reasoning block, which also stops the request from asking for
	// encrypted reasoning content.
	effort string
}

var _ Provider = (*openAIResponsesProvider)(nil)

func newOpenAIResponsesProvider(in ProviderInput, hc *http.Client) *openAIResponsesProvider {
	base := strings.TrimSpace(in.BaseURL)
	if base == "" {
		base = openAIResponsesBaseURL
	}
	opts := []option.RequestOption{
		// Coddy owns retry pacing through resilientProvider; the SDK's hidden
		// retries would replay a request the caller already decided to retry.
		option.WithMaxRetries(0),
		option.WithBaseURL(base),
	}
	if key := strings.TrimSpace(in.APIKey); key != "" {
		opts = append(opts, option.WithAPIKey(key))
	}
	if in.UserAgent == "coddy" {
		opts = append(opts, option.WithHeader("User-Agent", "Coddy/"+version.Token()))
	}
	if hc != nil {
		opts = append(opts, option.WithHTTPClient(hc))
	}
	// The simulated client fingerprint, then the row's own headers on top of
	// it, so they can override everything above including Authorization: a
	// relay with its own auth scheme is the reason the field exists, and one
	// that wants a second header next to the key still gets the key.
	resolvedHeaders := presetHeaders(in.ClientPreset, in.HTTPHeaders)
	for name, value := range resolvedHeaders {
		if !validRowHeader(name, value) {
			continue
		}
		opts = append(opts, option.WithHeader(name, value))
	}
	return &openAIResponsesProvider{
		client:       openai.NewClient(opts...),
		httpClient:   hc,
		baseURL:      base,
		apiKey:       strings.TrimSpace(in.APIKey),
		extraHeaders: resolvedHeaders,
		model:        in.Model,
		maxTokens:    in.MaxTokens,
		temp:         in.Temperature,
		tempSet:      in.TemperatureSet,
		topP:         in.TopP,
		effort:       openaiResponsesEffort(in.ReasoningEffort),
	}
}

// openaiResponsesEffort maps a coddy reasoning level onto the Responses API.
// "off" (and its alias "disabled") means no reasoning block at all: the request
// then carries neither reasoning nor include, so a server that does not
// implement encrypted reasoning is never asked for it. Every other level is sent
// as written - the API's own tiers are the names coddy already offers.
func openaiResponsesEffort(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", reasoningOff, "disabled":
		return ""
	default:
		return strings.ToLower(strings.TrimSpace(level))
	}
}

// openAIResponsesCarrier is how this provider stores the turn's encrypted
// reasoning items on an assistant message. The wire and model are stamped in so
// a signature from another protocol, or from the same row after the user
// switched models, is discarded instead of replayed at the wrong backend.
type openAIResponsesCarrier struct {
	Wire  string            `json:"wire"`
	Model string            `json:"model"`
	Items []json.RawMessage `json:"items"`
}

func (p *openAIResponsesProvider) encodeReasoningItems(items []json.RawMessage) string {
	if len(items) == 0 {
		return ""
	}
	b, err := json.Marshal(openAIResponsesCarrier{Wire: responsesCarrierWire, Model: p.model, Items: items})
	if err != nil {
		return ""
	}
	return string(b)
}

func (p *openAIResponsesProvider) decodeReasoningItems(signature string) []json.RawMessage {
	if strings.TrimSpace(signature) == "" {
		return nil
	}
	var c openAIResponsesCarrier
	if json.Unmarshal([]byte(signature), &c) != nil || c.Wire != responsesCarrierWire || c.Model != p.model {
		return nil
	}
	return c.Items
}

func (p *openAIResponsesProvider) buildParams(messages []Message, tools []ToolDefinition) responses.ResponseNewParams {
	params := buildResponsesParams(p.model, p.effort, p.decodeReasoningItems, messages, tools)
	if p.maxTokens > 0 {
		params.MaxOutputTokens = openai.Int(int64(p.maxTokens))
	}
	// A reasoning request refuses a custom temperature, so a configured one is
	// left out and only one the caller asked for is sent - the same rule the
	// chat path applies.
	if p.tempSet || (p.temp > 0 && p.effort == "") {
		params.Temperature = openai.Float(p.temp)
	}
	if p.topP != nil {
		params.TopP = openai.Float(*p.topP)
	}
	return params
}

// newResponsesEventDecoder frames a Responses stream leniently: comments and
// empty keep-alive frames are dropped rather than decoded as empty JSON, which
// is what the SDK's own decoder does with them. The Codex backend's decoder is
// the same lenient reader under the name of the first backend that needed it.
func newResponsesEventDecoder(res *http.Response) ssestream.Decoder {
	return newCodexEventDecoder(res)
}

// Stream sends one request and reads the event stream to its terminal event.
func (p *openAIResponsesProvider) Stream(ctx context.Context, messages []Message, tools []ToolDefinition, onChunk func(StreamChunk)) (*Response, error) {
	turnState := TurnStateFromContext(ctx)
	if responsesWSEnabledForBase(p.baseURL, p.forceWS) &&
		!isResponsesWSUnsupported(p.baseURL) &&
		!turnState.WSFailed() {
		resp, fallback, err := p.streamWebSocket(ctx, messages, tools, onChunk)
		if err == nil {
			return resp, nil
		}
		if !fallback {
			return resp, err
		}
	}

	params := p.buildParams(messages, tools)
	reqOpts := []option.RequestOption{
		option.WithJSONSet("stream", true),
	}
	if cacheKey := SessionCacheKey(ctx); cacheKey != "" {
		reqOpts = append(reqOpts, option.WithJSONSet("prompt_cache_key", cacheKey))
	}
	if sticky := turnState.TurnStateHeader(); sticky != "" {
		reqOpts = append(reqOpts, option.WithHeader(responsesTurnStateHeader, sticky))
	}
	var raw *http.Response
	reqErr := p.client.Post(ctx, "responses", params, &raw, reqOpts...)
	if raw != nil {
		if token := raw.Header.Get(responsesTurnStateHeader); token != "" {
			turnState.RecordTurnStateHeader(token)
		}
	}
	stream := ssestream.NewStream[responses.ResponseStreamEventUnion](newResponsesEventDecoder(raw), reqErr)
	defer func() { _ = stream.Close() }()

	return consumeResponsesStream(stream, onChunk, "openai responses", p.encodeReasoningItems)
}

// Complete accumulates the stream: the Responses API serves a blocking request
// too, but reading the one path keeps a relay's event-order quirks to a single
// implementation. Without a callback no delta reaches anyone, so a stream that
// dies midway stays as safe to retry as one that never started.
func (p *openAIResponsesProvider) Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
	return p.Stream(ctx, messages, tools, nil)
}

// ValidateWireAPI checks the configured value for the row's type. Only an openai
// row may name one: silently ignoring the field elsewhere would leave a user
// believing they changed a protocol that has no such switch.
func ValidateWireAPI(providerType, wireAPI string) error {
	wire := normalizeWireAPI(wireAPI)
	if wire == WireAPIChat {
		return nil
	}
	if strings.TrimSpace(providerType) != "openai" {
		return fmt.Errorf("wire_api is only supported on an openai provider, not %s", providerType)
	}
	if wire != WireAPIResponses {
		return fmt.Errorf("wire_api must be %s or %s, not %q", WireAPIChat, WireAPIResponses, wireAPI)
	}
	return nil
}

// validRowHeader reports whether a row-supplied header may go on the wire. A
// name or value carrying a line break is refused rather than handed to net/http,
// where it would either fail the whole request or split into a second header.
func validRowHeader(name, value string) bool {
	return strings.TrimSpace(name) != "" &&
		!strings.ContainsAny(name, "\r\n") &&
		!strings.ContainsAny(value, "\r\n")
}

// applyRowHeaders puts a row's own headers on a plain request, last, so they win
// over the ones a caller set before - the same order the Responses client uses.
func applyRowHeaders(req *http.Request, headers map[string]string) {
	for name, value := range headers {
		if !validRowHeader(name, value) {
			continue
		}
		req.Header.Set(name, value)
	}
}
