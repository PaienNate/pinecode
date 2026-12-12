package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSearchAndProbeShareEngine(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/search" || r.URL.Query().Get("format") != "json" {
			t.Errorf("unexpected search request: %s", r.URL)
		}
		fmt.Fprint(w, `{"results":[{"title":"Go context","url":"https://pkg.go.dev/context"},{"title":"Duplicate","url":"https://pkg.go.dev/context?utm_source=duplicate"}]}`)
	}))
	defer server.Close()
	settings := Settings{Engines: []string{"searxng"}, SearXNGURL: server.URL}
	query := Query{Text: "Go context", MaxResults: 10}
	result, err := Search(context.Background(), query, settings)
	if err != nil || len(result.Results) != 1 || result.Engines[0].Results != 1 {
		t.Fatalf("unexpected search: %+v, %v", result, err)
	}
	cached, err := Search(context.Background(), query, settings)
	if err != nil || !cached.Engines[0].Cached || calls.Load() != 1 {
		t.Fatalf("second search did not reuse engine response: %+v, %v, calls=%d", cached, err, calls.Load())
	}
	reports := Probe(context.Background(), query, settings, []string{"searxng"})
	if len(reports) != 1 || reports[0].Status != OutcomeOK || reports[0].Results != 2 || reports[0].Cached || calls.Load() != 2 {
		t.Fatalf("probe did not measure fresh, unmerged results: %+v, calls=%d", reports, calls.Load())
	}
}

func TestSearchReportsAllUnavailable(t *testing.T) {
	settings := Settings{Engines: []string{"searxng"}}
	result, err := Search(context.Background(), Query{Text: "Go context"}, settings)
	if err == nil || len(result.Engines) != 1 || result.Engines[0].Status != OutcomeBlocked {
		t.Fatalf("expected unavailable report, got %+v, %v", result, err)
	}
}

func TestProbeRedactsTheConfiguredKey(t *testing.T) {
	stubEngines(t)
	braveSearchFunc = func(context.Context, Query, Settings) ([]Result, error) {
		return nil, blocked("api rejected secret-value")
	}
	reports := Probe(context.Background(), Query{Text: "go"}, Settings{BraveAPIKey: "secret-value"}, []string{EngineBrave})
	if len(reports) != 1 || strings.Contains(reports[0].Reason, "secret-value") || !strings.Contains(reports[0].Reason, "[redacted]") {
		t.Fatalf("unexpected reason: %+v", reports)
	}
}
