// Package judge is the typed-question client behind auto-prewalk.
//
// It is not an SDK and not a chat completion: the wire is TypeSafe's System One
// route, `POST /v1/systemone`, which answers a map of named questions about one
// state. The answer to a yes/no question is a calibrated probability, which is
// the whole reason a threshold means anything here — a chat model asked the same
// question returns words, and its "yes" carries no scale.
//
// The other native dialects (OpenRouter Decisions, Workers AI, OpenAI and
// Gemini Decisions) share this body and differ in the URL or in a translation,
// so one client covers them by configuration.
package judge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// NoulQuestion asks the probability that a yes/no condition holds.
//
// Only this question type is needed here. The API also answers `choice` (one of
// a fixed set) and `score` (a position on ordered levels), which other callers
// may add without changing the wire.
type NoulQuestion struct {
	Type         string        `json:"type"`
	Instructions string        `json:"instructions"`
	Criteria     *NoulCriteria `json:"criteria,omitempty"`
}

// NoulCriteria spells out what the two answers mean, which is what keeps a
// judge from reading the question as its own.
type NoulCriteria struct {
	True  string `json:"true,omitempty"`
	False string `json:"false,omitempty"`
}

// Request is one judgment: a state, and the questions asked about it.
type Request struct {
	State     string                  `json:"state"`
	Questions map[string]NoulQuestion `json:"questions"`
}

// Usage reports the tokens and cost a judgment backend billed.
type Usage struct {
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	Cost         float64 `json:"cost,omitempty"`
}

// Result is one answer set. A question the judge skipped is absent rather than
// zero, so a caller can tell "no" from "did not answer".
type Result struct {
	Model   string            `json:"model,omitempty"`
	Answers map[string]Answer `json:"answers"`
	Usage   Usage             `json:"usage,omitempty"`
}

// Answer is one answer. The probability is a pointer because a `choice` or
// `score` answer has none, and a zero probability is a real answer.
type Answer struct {
	Answer      string   `json:"answer"`
	Probability *float64 `json:"probability,omitempty"`
}

// Probability returns the answer's probability, and whether it carried one.
func (a Answer) ProbabilityOr() (float64, bool) {
	if a.Probability == nil {
		return 0, false
	}
	return *a.Probability, true
}

// Config is where the judge lives and how it authenticates.
type Config struct {
	// BaseURL is the API root, without the route: "https://api.typesafe.ai".
	BaseURL string
	// APIKey is the bearer credential.
	APIKey string
	// Model is the wire model id, when the backend needs one in the body.
	Model string
	// Timeout bounds one judgment. The auto path fails open, so a slow judge
	// costs a missed hand-off rather than a slow turn.
	Timeout time.Duration
	// HTTPClient is optional; nil uses a client built from Timeout.
	HTTPClient *http.Client
}

// Client is a judge backend.
type Client struct {
	config Config
	http   *http.Client
}

// New returns a client. An empty BaseURL is an error rather than a silent
// fallback, because the two deployments that use this disagree on the host.
func New(config Config) (*Client, error) {
	if strings.TrimSpace(config.BaseURL) == "" {
		return nil, errors.New("judge: base url is required")
	}
	if config.Timeout <= 0 {
		config.Timeout = 4 * time.Second
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: config.Timeout}
	}
	return &Client{config: config, http: client}, nil
}

// Ask sends one judgment and returns its answers.
func (c *Client) Ask(ctx context.Context, request Request) (Result, error) {
	body, err := json.Marshal(struct {
		Request
		Model string `json:"model,omitempty"`
	}{Request: request, Model: c.config.Model})
	if err != nil {
		return Result{}, fmt.Errorf("judge: encode: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, c.config.Timeout)
	defer cancel()

	url := strings.TrimRight(c.config.BaseURL, "/") + "/v1/systemone"
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Result{}, fmt.Errorf("judge: request: %w", err)
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	if c.config.APIKey != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+c.config.APIKey)
	}

	response, err := c.http.Do(httpRequest)
	if err != nil {
		return Result{}, fmt.Errorf("judge: %w", err)
	}
	defer response.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return Result{}, fmt.Errorf("judge: read: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Result{}, fmt.Errorf("judge: %s: %s", response.Status, strings.TrimSpace(string(payload)))
	}

	var result Result
	if err := json.Unmarshal(payload, &result); err != nil {
		return Result{}, fmt.Errorf("judge: decode: %w", err)
	}
	return result, nil
}

// Probability asks one yes/no question and returns its probability.
//
// A malformed or missing answer is an error rather than a zero: a judge that
// answered nothing must not read as a confident "no".
func (c *Client) Probability(ctx context.Context, state, instructions string, criteria *NoulCriteria) (float64, error) {
	probability, _, err := c.ProbabilityWithUsage(ctx, state, instructions, criteria)
	return probability, err
}

// ProbabilityWithUsage asks one yes/no question and returns both the calibrated
// probability and the backend's reported token usage.
func (c *Client) ProbabilityWithUsage(ctx context.Context, state, instructions string, criteria *NoulCriteria) (float64, Usage, error) {
	result, err := c.Ask(ctx, Request{
		State:     state,
		Questions: map[string]NoulQuestion{"q": {Type: "noul", Instructions: instructions, Criteria: criteria}},
	})
	if err != nil {
		return 0, Usage{}, err
	}

	answer, ok := result.Answers["q"]
	if !ok {
		return 0, result.Usage, errors.New("judge: no answer to the question")
	}
	probability, ok := answer.ProbabilityOr()
	if !ok {
		return 0, result.Usage, fmt.Errorf("judge: answer %q carried no probability", answer.Answer)
	}
	if probability < 0 || probability > 1 {
		return 0, result.Usage, fmt.Errorf("judge: probability %v is outside 0..1", probability)
	}
	return probability, result.Usage, nil
}
