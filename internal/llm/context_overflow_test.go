package llm

import (
	"context"
	"errors"
	"testing"
)

func TestIsContextOverflowRecognisesGatewayPromptWindowWording(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		want       bool
		wantPrompt int
		wantLimit  int
	}{
		{
			name:       "dafeiyu gateway 400 wording",
			err:        errors.New(`provider "dafeiyu" (http://42.192.94.176:5002/v1): openai stream: server error 400: the prompt is 1639853 tokens; the context window is 1048576`),
			want:       true,
			wantPrompt: 1639853,
			wantLimit:  1048576,
		},
		{
			name: "context length exceeded plain words",
			err:  errors.New("server error 400: context length exceeded for this model"),
			want: true,
		},
		{
			name: "snake_case context_window_exceeded",
			err:  errors.New("context_window_exceeded"),
			want: true,
		},
		{
			name: "unrelated max_tokens 400 is not context overflow",
			err:  errors.New("server error 400: max_tokens must be <= 8192"),
			want: false,
		},
		{
			name: "http 413 request_too_large",
			err:  &httpStatusError{label: "anthropic", status: 413, body: `{"error":{"type":"request_too_large","message":"Request exceeds the maximum size"}}`},
			want: true,
		},
		{
			name: "dashscope qwen input length range",
			err:  &httpStatusError{label: "qwen", status: 400, body: `Range of input length should be [1, 129024]`},
			want: true,
		},
		{
			name: "rate limit too many tokens without status is not context overflow",
			err:  errors.New("too many tokens per min"),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsContextOverflow(tc.err); got != tc.want {
				t.Fatalf("IsContextOverflow(%q) = %v, want %v", tc.err, got, tc.want)
			}
			if tc.wantPrompt > 0 || tc.wantLimit > 0 {
				detail := OverflowDetailOf(tc.err)
				if detail.Prompt != tc.wantPrompt || detail.Limit != tc.wantLimit {
					t.Fatalf("OverflowDetailOf = %+v, want prompt=%d limit=%d", detail, tc.wantPrompt, tc.wantLimit)
				}
			}
		})
	}
}

type overflowStubProvider struct {
	calls int
	err   error
	resp  *Response
}

func (s *overflowStubProvider) Complete(context.Context, []Message, []ToolDefinition) (*Response, error) {
	s.calls++
	return s.resp, s.err
}
func (s *overflowStubProvider) Stream(context.Context, []Message, []ToolDefinition, func(StreamChunk)) (*Response, error) {
	s.calls++
	return s.resp, s.err
}

func TestFallbackChainStopsOnContextOverflow(t *testing.T) {
	primary := &overflowStubProvider{err: errors.New("prompt is too long: 210000 tokens > 200000 maximum")}
	backup := &overflowStubProvider{resp: &Response{Content: "backup"}}
	chain := NewFallbackChain([]FallbackCandidate{
		{Provider: primary, Model: "primary"},
		{Provider: backup, Model: "backup"},
	}, nil)

	_, err := chain.Stream(context.Background(), nil, nil, nil)
	if !IsContextOverflow(err) {
		t.Fatalf("expected context overflow error to propagate, got %v", err)
	}
	if backup.calls != 0 {
		t.Fatalf("backup was called %d times on context overflow, want 0", backup.calls)
	}
}
