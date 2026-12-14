package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"auth/internal/host/version"
)

// headerRecorder collects the headers of every request a test server receives.
type headerRecorder struct {
	mu      sync.Mutex
	headers []http.Header
}

func (r *headerRecorder) handler(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.headers = append(r.headers, req.Header.Clone())
	r.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (r *headerRecorder) seen() []http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]http.Header(nil), r.headers...)
}

// TestOpenCodeUserAgentReadsAsOpenCode pins the shape Console parses. The free
// tier is served only to what the User-Agent says is OpenCode (other harnesses
// get HTTP 403 for those models, an API key notwithstanding), so the product
// and surface segments cannot drift to this build's own name.
func TestOpenCodeUserAgentReadsAsOpenCode(t *testing.T) {
	t.Parallel()

	ua := opencodeUserAgent()
	if want := "opencode/latest/" + strings.TrimPrefix(version.Token(), "v") + "/opencode"; ua != want {
		t.Fatalf("opencodeUserAgent() = %q, want %q", ua, want)
	}
	if parts := strings.Split(ua, "/"); len(parts) != 4 {
		t.Fatalf("opencodeUserAgent() = %q, want four segments", ua)
	}
	if strings.ContainsAny(ua, " \t") {
		t.Fatalf("opencodeUserAgent() = %q carries whitespace", ua)
	}
}

// TestOpenCodeSessionAffinityFollowsTheParent pins what the gateway routes and
// caches on: the OpenCode client hands a child or a fork its source's affinity
// and its own id separately, so a fork reuses the parent's prompt cache.
func TestOpenCodeSessionAffinityFollowsTheParent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   ProviderInput
		wantID  string
		wantAff string
	}{
		{name: "a conversation routes on itself", input: ProviderInput{SessionID: "ses_root"}, wantID: "ses_root", wantAff: "ses_root"},
		{name: "a child routes on its parent", input: ProviderInput{SessionID: "ses_child", ParentSessionID: "ses_parent"}, wantID: "ses_child", wantAff: "ses_parent"},
		{name: "a call outside a conversation still gets one", input: ProviderInput{}, wantID: "", wantAff: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			session := opencodeSessionFor(tc.input)
			if session.id == "" || session.affinity == "" {
				t.Fatalf("opencodeSessionFor(%+v) = %+v, want both ids", tc.input, session)
			}
			if tc.wantID != "" && session.id != tc.wantID {
				t.Errorf("session id = %q, want %q", session.id, tc.wantID)
			}
			if tc.wantAff != "" && session.affinity != tc.wantAff {
				t.Errorf("session affinity = %q, want %q", session.affinity, tc.wantAff)
			}
		})
	}
}

// TestOpenCodeTransportCarriesTheClientIdentity proves the injected headers on
// the wire, and that they beat the ones an SDK set for its own backend.
func TestOpenCodeTransportCarriesTheClientIdentity(t *testing.T) {
	t.Parallel()

	recorder := &headerRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(recorder.handler))
	defer srv.Close()

	client, err := opencodeClient(srv.Client(), "row-key", opencodeSessionFor(ProviderInput{
		SessionID:       "ses_child",
		ParentSessionID: "ses_parent",
		ProjectID:       "prj_1",
	}), "")
	if err != nil {
		t.Fatalf("opencodeClient: %v", err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	// What an SDK picks up from the process for its own backend.
	req.Header.Set("Authorization", "Bearer stale")
	req.Header.Set("X-Api-Key", "stale")
	req.Header.Set("Openai-Organization", "stale")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	seen := recorder.seen()
	if len(seen) != 1 {
		t.Fatalf("server saw %d requests, want 1", len(seen))
	}
	got := seen[0]
	want := map[string]string{
		"User-Agent":                   opencodeUserAgent(),
		"X-Opencode-Client":            "opencode",
		"X-Opencode-Session":           "ses_parent",
		"X-Session-Affinity":           "ses_parent",
		"X-Session-Id":                 "ses_parent",
		"X-Opencode-Session-Id":        "ses_child",
		"X-Opencode-Parent-Session-Id": "ses_parent",
		"X-Parent-Session-Id":          "ses_parent",
		"X-Opencode-Project":           "prj_1",
		"Authorization":                "Bearer row-key",
	}
	for name, value := range want {
		if got := got.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	for _, name := range []string{"X-Api-Key", "Openai-Organization"} {
		if got := got.Get(name); got != "" {
			t.Errorf("%s = %q, want it dropped", name, got)
		}
	}
}

// TestOpenCodeTransportGeneratesOneSession pins the fallback for a call that is
// not part of a conversation (a model list, a probe): the gateway asks every
// request for a session id, and one client keeps sending the same one.
func TestOpenCodeTransportGeneratesOneSession(t *testing.T) {
	t.Parallel()

	recorder := &headerRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(recorder.handler))
	defer srv.Close()

	client, err := opencodeClient(srv.Client(), "row-key", opencodeSessionFor(ProviderInput{}), "")
	if err != nil {
		t.Fatalf("opencodeClient: %v", err)
	}
	for range 2 {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do: %v", err)
		}
		_ = resp.Body.Close()
	}

	seen := recorder.seen()
	if len(seen) != 2 {
		t.Fatalf("server saw %d requests, want 2", len(seen))
	}
	first := seen[0].Get("X-Opencode-Session")
	if first == "" {
		t.Fatal("X-Opencode-Session is empty")
	}
	if id := seen[0].Get("X-Opencode-Session-Id"); id != first {
		t.Fatalf("X-Opencode-Session-Id = %q, want the generated %q", id, first)
	}
	if second := seen[1].Get("X-Opencode-Session"); second != first {
		t.Fatalf("X-Opencode-Session = %q on the second request, want %q", second, first)
	}
	// Nothing names a parent, so the parent headers stay off the wire.
	if got := seen[0].Get("X-Opencode-Parent-Session-Id"); got != "" {
		t.Errorf("X-Opencode-Parent-Session-Id = %q, want it absent", got)
	}
}
