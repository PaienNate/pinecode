package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"auth/internal/llm/clientpreset"
)

// chatRecorder records what a fake chat-completions server received.
type chatRecorder struct {
	header http.Header
	path   string
	body   map[string]any
}

// fakeChat answers one blocking /chat/completions call with a minimal, valid
// completion, so a test can read the request the provider actually sent.
func fakeChat(t *testing.T) (*httptest.Server, *chatRecorder) {
	t.Helper()
	rec := &chatRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		rec.header = r.Header.Clone()
		rec.path = r.URL.Path
		rec.body = body
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"cmpl-1","object":"chat.completion","created":1,"model":"m",
			"choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}
		}`))
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func presetTestMessages() []Message {
	return []Message{{Role: RoleUser, Content: "ping"}}
}

// TestClientPresetReachesTheWire is the whole point of the feature: a row that
// names a preset sends that client's headers, and nothing else changes.
func TestClientPresetReachesTheWire(t *testing.T) {
	for _, providerType := range []string{"openai", "deepseek"} {
		t.Run(providerType, func(t *testing.T) {
			srv, rec := fakeChat(t)
			p, err := NewProvider(ProviderInput{
				Type:         providerType,
				Model:        "gpt-4o-mini",
				APIKey:       "sk-test",
				BaseURL:      srv.URL,
				ClientPreset: "codex-cli",
			})
			if err != nil {
				t.Fatalf("NewProvider: %v", err)
			}
			if _, err := p.Complete(context.Background(), presetTestMessages(), nil); err != nil {
				t.Fatalf("Complete: %v", err)
			}

			// Only the headers are simulated; the endpoint and the body stay
			// the plain original ones.
			if rec.path != "/chat/completions" {
				t.Errorf("path = %q, want the untouched /chat/completions", rec.path)
			}
			if rec.body["model"] != "gpt-4o-mini" {
				t.Errorf("model = %v, want the row's model", rec.body["model"])
			}
			if rec.body["stream"] != nil && rec.body["stream"] != false {
				t.Errorf("stream = %v, want the SDK default", rec.body["stream"])
			}
			want := clientpreset.Headers("codex-cli")
			for name, value := range want {
				if got := rec.header.Get(name); got != value {
					t.Errorf("header %s = %q, want %q", name, got, value)
				}
			}
		})
	}
}

// TestClientPresetLosesToRowHeaders pins the application order: the row's own
// headers are written by hand for this endpoint, so they win over the preset.
func TestClientPresetLosesToRowHeaders(t *testing.T) {
	srv, rec := fakeChat(t)
	p, err := NewProvider(ProviderInput{
		Type:         "openai",
		Model:        "gpt-4o-mini",
		APIKey:       "sk-test",
		BaseURL:      srv.URL,
		ClientPreset: "codex-cli",
		HTTPHeaders:  map[string]string{"version": "9.9.9", "x-row": "kept"},
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := p.Complete(context.Background(), presetTestMessages(), nil); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if got := rec.header.Get("Version"); got != "9.9.9" {
		t.Errorf("version = %q, want the row's own value to win", got)
	}
	if got := rec.header.Get("Originator"); got != "codex_cli_rs" {
		t.Errorf("originator = %q, want the preset's header to survive", got)
	}
	if got := rec.header.Get("X-Row"); got != "kept" {
		t.Errorf("x-row = %q, want a row-only header to survive", got)
	}
}

// TestClientPresetBeatsSDKIdentity proves a preset's User-Agent wins over the
// SDK banner, which is what makes the request look like the real client.
func TestClientPresetBeatsSDKIdentity(t *testing.T) {
	srv, rec := fakeChat(t)
	p, err := NewProvider(ProviderInput{
		Type:         "openai",
		Model:        "gpt-4o-mini",
		APIKey:       "sk-test",
		BaseURL:      srv.URL,
		UserAgent:    "coddy",
		ClientPreset: "zcode",
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := p.Complete(context.Background(), presetTestMessages(), nil); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if got := rec.header.Get("User-Agent"); !strings.HasPrefix(got, "ZCode/") {
		t.Errorf("User-Agent = %q, want the preset's ZCode identity", got)
	}
}

// TestNoClientPresetKeepsTheOldWire proves the feature is opt-in: a row without
// a preset sends neither the preset's headers nor a stray empty one.
func TestNoClientPresetKeepsTheOldWire(t *testing.T) {
	srv, rec := fakeChat(t)
	p, err := NewProvider(ProviderInput{
		Type:    "openai",
		Model:   "gpt-4o-mini",
		APIKey:  "sk-test",
		BaseURL: srv.URL,
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := p.Complete(context.Background(), presetTestMessages(), nil); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	for name := range clientpreset.Headers("codex-cli") {
		got := rec.header.Get(name)
		if name == "User-Agent" {
			// The SDK always announces itself; without a preset that banner is
			// what the upstream sees.
			if strings.HasPrefix(got, "codex_cli_rs/") {
				t.Errorf("User-Agent = %q, want the SDK identity without a preset", got)
			}
			continue
		}
		if got != "" {
			t.Errorf("header %s = %q, want it absent without a preset", name, got)
		}
	}
}

// TestUnknownClientPresetIsIgnored: the row must still work when the id names
// nothing (an older binary's config, a hand-edited YAML).
func TestUnknownClientPresetIsIgnored(t *testing.T) {
	srv, rec := fakeChat(t)
	p, err := NewProvider(ProviderInput{
		Type:         "openai",
		Model:        "gpt-4o-mini",
		APIKey:       "sk-test",
		BaseURL:      srv.URL,
		ClientPreset: "no-such-client",
		HTTPHeaders:  map[string]string{"x-row": "kept"},
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := p.Complete(context.Background(), presetTestMessages(), nil); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if got := rec.header.Get("X-Row"); got != "kept" {
		t.Errorf("x-row = %q, want the row's own headers to survive an unknown preset", got)
	}
}
