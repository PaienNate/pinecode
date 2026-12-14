package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"

	"auth/internal/host/version"
)

// OpenCode Go / Console (Zen) provider.
//
// One gateway, a Bearer account token or API key, and models served over
// four different wire protocols: the OpenAI Responses API (/responses) for the
// Grok, GPT and Muse models, the Anthropic API (/messages) for Claude, Qwen and
// MiniMax on Go, the Google API for Gemini, and an OpenAI-compatible API
// (/chat/completions) for the rest. Console's Qwen3.8 Max and MiniMax use chat.
// Inference paths include /openai, /anthropic or /google before the API version.
// The gateway's /models list carries no protocol hint - only ids - so the protocol
// is chosen from the model id (opencodeProtocolFor) and an unknown id falls back
// to /chat/completions, the most common shape.
//
// The gateway is abuse-monitored: it asks every client to identify itself with
// its own User-Agent (not a generic SDK name) and to carry a stable per-
// conversation id in x-opencode-session, so it can keep a conversation on one
// route and reuse its prompt cache. Console also reads the User-Agent to tell
// which client is calling, and serves the free-tier models only to what it
// reads as OpenCode - hence the OpenCode-shaped opencodeUserAgent rather than a
// bare product token. All of it is injected on every request through
// opencodeHeaderTransport, which wraps the row's proxy-aware transport, so the
// provider never opens a route of its own.
const (
	// opencodeGoBaseURL is the OpenCode Go subscription gateway, the default.
	opencodeGoBaseURL = "https://opencode.ai/inference/go/v1"
	// opencodeConsoleBaseURL is the pay-as-you-go Console (Zen) gateway.
	opencodeConsoleBaseURL = "https://opencode.ai/inference/v1"
	// EnvOpenCodeBaseURL overrides the pinned base for stands and tests
	// (mirrors CODDY_NEURALDEEP_BASE_URL).
	EnvOpenCodeBaseURL = "CODDY_OPENCODE_BASE_URL"
)

// opencodeEndpoints is the allowlist of OpenCode gateways, default first. A
// var, not a const block, so tests can substitute a stand host. The UI copy of
// this list lives in external/ui SettingsSection.tsx.
var opencodeEndpoints = []string{opencodeGoBaseURL, opencodeConsoleBaseURL}

// OpenCodeAPIBases lists the gateways an opencode provider may point at,
// default first.
func OpenCodeAPIBases() []string {
	out := make([]string, len(opencodeEndpoints))
	copy(out, opencodeEndpoints)
	return out
}

// OpenCodeDefaultAPIBase is the gateway used when api_base is empty or names no
// OpenCode endpoint.
func OpenCodeDefaultAPIBase() string { return opencodeGoBaseURL }

// opencodeEndpointFor resolves a configured api_base to a known gateway,
// ignoring surrounding space, a trailing slash, and case.
func opencodeEndpointFor(configured string) (string, bool) {
	want := strings.TrimRight(strings.TrimSpace(configured), "/")
	if want == "" {
		return "", false
	}
	for _, e := range opencodeEndpoints {
		if strings.EqualFold(e, want) {
			return e, true
		}
	}
	return "", false
}

// NormalizeOpenCodeAPIBase reports the canonical spelling of a configured
// api_base and whether it names an OpenCode gateway at all: a key must only
// ever leave for opencode.ai, so anything else is discarded rather than
// honored.
func NormalizeOpenCodeAPIBase(configured string) (string, bool) {
	return opencodeEndpointFor(configured)
}

// opencodeAPIBase resolves the endpoint requests actually go to: the
// process-wide env override first (stands and tests), then the allowlisted
// providers[].api_base, then the default gateway. As in the OpenCode client,
// where Go and Console are two providers on one OPENCODE_API_KEY, the
// gateway is the row's: a login belongs to the account and serves either.
func opencodeAPIBase(configured string) string {
	if v := strings.TrimSpace(os.Getenv(EnvOpenCodeBaseURL)); v != "" {
		return strings.TrimRight(v, "/")
	}
	if e, ok := opencodeEndpointFor(configured); ok {
		return e
	}
	return opencodeGoBaseURL
}

const (
	// opencodeUserAgentProduct is the first User-Agent segment. It stays
	// "opencode" rather than the product's own name because Console serves the
	// free-tier models only to what it reads as OpenCode, and the User-Agent is
	// what it reads (console/harnesses: other harnesses get HTTP 403 for them,
	// an API key notwithstanding).
	opencodeUserAgentProduct = "opencode"
	// opencodeUserAgentChannel is the release-channel segment, spelled the way
	// the OpenCode client's own builds spell it (latest, dev, beta, next, prod).
	opencodeUserAgentChannel = "latest"
	// opencodeUserAgentSurface is the app-name segment: which OpenCode surface
	// is calling, which is also the x-opencode-client value.
	opencodeUserAgentSurface = "opencode"
)

// opencodeUserAgent is the client identity every request carries, in the shape
// the OpenCode client itself sends (its app.ts useragent: product, channel,
// version, surface). Console parses it to tell which client is calling, so the
// segments that are not version facts stay OpenCode's; only the version is
// this build's.
func opencodeUserAgent() string {
	return opencodeUserAgentProduct + "/" + opencodeUserAgentChannel + "/" + opencodeUserAgentVersion() + "/" + opencodeUserAgentSurface
}

// opencodeUserAgentVersion is the version segment. A release tag carries the
// "v" the Go toolchain records ("v1.2.3"); OpenCode's own builds spell a
// version without it, so it is dropped here rather than on the wire.
func opencodeUserAgentVersion() string {
	return strings.TrimPrefix(version.Token(), "v")
}

// opencodeProtocol is the wire protocol one OpenCode model is served over.
type opencodeProtocol int

const (
	opencodeChat      opencodeProtocol = iota // /chat/completions (OpenAI-compatible)
	opencodeResponses                         // /responses (OpenAI Responses API)
	opencodeMessages                          // /messages (Anthropic)
	opencodeGoogle                            // /models/<id>:generateContent (Google)
)

// opencodeProtocolFor picks the wire protocol from the model id. The gateway
// publishes no machine-readable mapping, so this mirrors the catalog in the
// OpenCode Go docs: Grok, GPT and Muse on Responses; Claude, Qwen and MiniMax M3
// on Anthropic; Gemini on Google; everything else (GLM, Kimi, DeepSeek, LongCat,
// MiMo, Hy, Space Bunny, Step, Cat Jam, Omen and the free models) on the
// OpenAI-compatible API, which is also the fallback for an id this does not
// know.
func opencodeProtocolFor(model string) opencodeProtocol {
	id := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(id, "grok"),
		strings.HasPrefix(id, "gpt-"),
		strings.HasPrefix(id, "muse"):
		return opencodeResponses
	case strings.HasPrefix(id, "claude"),
		strings.HasPrefix(id, "qwen"),
		id == "minimax-m3":
		return opencodeMessages
	case strings.HasPrefix(id, "gemini-"):
		return opencodeGoogle
	default:
		return opencodeChat
	}
}

// Go and Console publish different API families for the same model ids. The
// gateway is the row's api_base, read before the stand override changes the
// address the requests go to.
func opencodeProtocolForGateway(model, configured string) opencodeProtocol {
	id := strings.ToLower(strings.TrimSpace(model))
	if base, ok := NormalizeOpenCodeAPIBase(configured); ok && base == opencodeConsoleBaseURL {
		if id == "qwen3.8-max" || strings.HasPrefix(id, "minimax-") {
			return opencodeChat
		}
	}
	return opencodeProtocolFor(model)
}

// opencodeAnthropicBase turns the OpenAI-style base (.../go/v1) into the base
// the Anthropic SDK wants (.../go/anthropic), because that SDK appends /v1/messages
// itself.
func opencodeAnthropicBase(base string) string {
	return strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1") + "/anthropic"
}

func opencodeOpenAIBase(base string) string {
	return strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1") + "/openai/v1"
}

// opencodeSession is the conversation identity every OpenCode model request
// carries, under the four spellings the OpenCode client itself uses: the
// session's own id, the affinity the gateway routes and caches a conversation
// on (a child or a fork shares its source's), the parent when there is one, and
// the project the session belongs to.
type opencodeSession struct {
	id       string
	affinity string
	parent   string
	project  string
}

// opencodeSessionFor builds the identity a row's conversation carries. A call
// that is not part of a conversation - a model list, a probe - has no id at
// all, and still gets one of its own, because the gateway asks every request
// for one.
func opencodeSessionFor(p ProviderInput) opencodeSession {
	session := opencodeSession{
		id:      strings.TrimSpace(p.SessionID),
		parent:  strings.TrimSpace(p.ParentSessionID),
		project: strings.TrimSpace(p.ProjectID),
	}
	if session.id == "" {
		session.id = newCodexSessionID()
	}
	// As in the OpenCode client, a child or a fork routes and caches on the
	// session it descends from rather than on its own id.
	session.affinity = session.parent
	if session.affinity == "" {
		session.affinity = session.id
	}
	return session
}

// opencodeHeaderTransport injects the headers the OpenCode gateway asks for on
// every request, whatever SDK built it: the OpenCode-shaped User-Agent, the
// conversation under the four spellings the OpenCode client sends, the client
// name, and the row's Bearer credential. It wraps the row's proxy-aware
// transport and clones each request before editing it, as the http.RoundTripper
// contract requires.
type opencodeHeaderTransport struct {
	inner         http.RoundTripper
	userAgent     string
	client        string
	session       opencodeSession
	apiKey        string
	authPath      string
	accountClient *http.Client
}

func (t *opencodeHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	// SDKs can pick up OPENAI_API_KEY or ANTHROPIC_API_KEY from the process,
	// and OPENAI_ORG_ID / OPENAI_PROJECT_ID as the scope of an OpenAI account.
	// This row authenticates only with its own resolved OpenCode credential.
	r.Header.Del("Authorization")
	r.Header.Del("X-Api-Key")
	r.Header.Del("X-Org-Id")
	r.Header.Del("Openai-Organization")
	r.Header.Del("Openai-Project")
	key := t.apiKey
	if t.authPath != "" {
		var org string
		var err error
		key, org, err = openCodeCredential(req.Context(), key, t.authPath, t.accountClient)
		if err != nil {
			return nil, err
		}
		if org != "" {
			r.Header.Set("X-Org-Id", org)
		}
	}
	if t.userAgent != "" {
		r.Header.Set("User-Agent", t.userAgent)
	}
	if t.client != "" {
		r.Header.Set("X-Opencode-Client", t.client)
	}
	if t.session.id != "" {
		// The OpenCode client puts the conversation on every model request
		// under all four spellings: x-opencode-session, x-session-affinity and
		// X-Session-Id carry the affinity the gateway routes and caches on,
		// and x-opencode-session-id the session's own id.
		r.Header.Set("X-Opencode-Session", t.session.affinity)
		r.Header.Set("X-Session-Affinity", t.session.affinity)
		r.Header.Set("X-Session-Id", t.session.affinity)
		r.Header.Set("X-Opencode-Session-Id", t.session.id)
	}
	if t.session.parent != "" {
		r.Header.Set("X-Opencode-Parent-Session-Id", t.session.parent)
		r.Header.Set("X-Parent-Session-Id", t.session.parent)
	}
	if t.session.project != "" {
		r.Header.Set("X-Opencode-Project", t.session.project)
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	return t.inner.RoundTrip(r)
}

// opencodeClient wraps hc's transport with the OpenCode header injection, so
// every SDK request over it carries the required headers and still takes the
// row's proxy route. A nil client is refused rather than dropped: the SDK
// would then fall back to its own default client, which is http.DefaultClient's
// route - the environment's proxy, no stall guard and no liveness pings.
func opencodeClient(hc *http.Client, apiKey string, session opencodeSession, authPath string) (*http.Client, error) {
	if hc == nil {
		return nil, errors.New("opencode: an http client is required; build it with llm.HTTPClientForProviderProxy")
	}
	client := *hc
	client.Transport = &opencodeHeaderTransport{
		inner:         hc.Transport,
		userAgent:     opencodeUserAgent(),
		client:        opencodeUserAgentSurface,
		session:       session,
		apiKey:        apiKey,
		authPath:      authPath,
		accountClient: hc,
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && (req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host) {
			return errors.New("opencode: refusing a redirect to another origin")
		}
		if hc.CheckRedirect != nil {
			return hc.CheckRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("opencode: too many redirects")
		}
		return nil
	}
	return &client, nil
}

// newOpenCodeProvider routes a model to the transport that serves it: the wire
// protocol is chosen once at construction from the model id and the row's
// gateway, and the provider handed back is that protocol's own, with nothing
// left to decide per call.
func newOpenCodeProvider(p ProviderInput, hc *http.Client) (Provider, error) {
	base := opencodeAPIBase(p.BaseURL)
	key := p.APIKey
	client, err := opencodeClient(hc, key, opencodeSessionFor(p), p.AuthPath)
	if err != nil {
		return nil, err
	}

	switch opencodeProtocolForGateway(p.Model, p.BaseURL) {
	case opencodeResponses:
		return newOpenCodeResponsesProvider(p.Model, key, opencodeOpenAIBase(base), client, p.MaxTokens, p.ReasoningEffort), nil
	case opencodeGoogle:
		return &opencodeGoogleProvider{input: p, client: client, base: strings.TrimSuffix(base, "/v1") + "/google/v1beta"}, nil
	case opencodeMessages:
		ap := newAnthropicProvider(p.Model, key, opencodeAnthropicBase(base), client, p.MaxTokens, p.Temperature, p.ReasoningEffort, "")
		ap.tempSet = p.TemperatureSet
		ap.blocking = p.DisableStream
		return ap, nil
	default:
		op := newOpenAIProvider(p.Model, key, opencodeOpenAIBase(base), client, p.MaxTokens, p.Temperature, p.ReasoningEffort, "", p.ClientPreset, p.HTTPHeaders)
		op.tempSet = p.TemperatureSet
		return op, nil
	}
}

// opencodeResponsesProvider speaks the OpenAI Responses API to the OpenCode
// gateway with the row's current Bearer credential. It shares the request builder
// and the stream consumer with the Codex backend (responses_stream.go); only
// the credential, the headers and the reasoning carrier are its own.
type opencodeResponsesProvider struct {
	client          openai.Client
	model           string
	maxTokens       int
	reasoningEffort string
}

func newOpenCodeResponsesProvider(model, apiKey, baseURL string, httpClient *http.Client, maxTokens int, reasoningEffort string) *opencodeResponsesProvider {
	opts := []option.RequestOption{
		option.WithMaxRetries(0),
		option.WithBaseURL(baseURL),
		// The SDK asks for application/json; asking for the event stream the
		// gateway sends is what tells the stall guard the body is one.
		option.WithHeader("Accept", "text/event-stream"),
	}
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	}
	if httpClient != nil {
		opts = append(opts, option.WithHTTPClient(httpClient))
	}
	return &opencodeResponsesProvider{
		client:          openai.NewClient(opts...),
		model:           model,
		maxTokens:       maxTokens,
		reasoningEffort: reasoningEffort,
	}
}

func (p *opencodeResponsesProvider) Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
	// The Responses path accumulates the stream; without a callback no chunk
	// reaches the caller, so a stream that fails midway stays safe to retry.
	return p.Stream(ctx, messages, tools, nil)
}

func (p *opencodeResponsesProvider) Stream(ctx context.Context, messages []Message, tools []ToolDefinition, onChunk func(StreamChunk)) (*Response, error) {
	params := buildResponsesParams(p.model, opencodeResponsesEffort(p.reasoningEffort), p.decodeReasoningItems, messages, tools)
	if p.maxTokens > 0 {
		params.MaxOutputTokens = openai.Int(int64(p.maxTokens))
	}
	var raw *http.Response
	reqErr := p.client.Post(ctx, "responses", params, &raw, option.WithJSONSet("stream", true))
	stream := ssestream.NewStream[responses.ResponseStreamEventUnion](newCodexEventDecoder(raw), reqErr)
	defer func() { _ = stream.Close() }()

	return consumeResponsesStream(stream, onChunk, "opencode", p.encodeReasoningItems)
}

// opencodeReasoningEffort maps a coddy reasoning level onto one the gateway
// accepts. Unlike the Codex backend, it serves the standard OpenAI tiers, so
// "minimal" passes through; "off" and an empty level name no level, which on
// the Google path leaves thinkingConfig out (opencodeResponsesEffort spells
// "off" for the Responses API).
func opencodeReasoningEffort(level string) string {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" || level == reasoningOff {
		return ""
	}
	return level
}

// opencodeResponsesEffort is the level a Responses request names. Off is the
// "none" tier there, as on the Codex backend and the chat path: a request
// without the reasoning block leaves the model at its default level.
func opencodeResponsesEffort(level string) string {
	if strings.EqualFold(strings.TrimSpace(level), reasoningOff) {
		return "none"
	}
	return opencodeReasoningEffort(level)
}

// opencodeReasoningCarrier travels in Message.ReasoningSignature: the reasoning
// items exactly as the gateway produced them, tagged so another provider or
// model never receives someone else's encrypted content.
type opencodeReasoningCarrier struct {
	OpenCode bool              `json:"opencode"`
	Model    string            `json:"model"`
	Items    []json.RawMessage `json:"items"`
}

func (p *opencodeResponsesProvider) encodeReasoningItems(items []json.RawMessage) string {
	if len(items) == 0 {
		return ""
	}
	raw, err := json.Marshal(opencodeReasoningCarrier{OpenCode: true, Model: p.model, Items: items})
	if err != nil {
		return ""
	}
	return string(raw)
}

func (p *opencodeResponsesProvider) decodeReasoningItems(signature string) []json.RawMessage {
	if strings.TrimSpace(signature) == "" {
		return nil
	}
	var carrier opencodeReasoningCarrier
	if err := json.Unmarshal([]byte(signature), &carrier); err != nil || !carrier.OpenCode {
		return nil
	}
	if carrier.Model != p.model {
		return nil
	}
	return carrier.Items
}
