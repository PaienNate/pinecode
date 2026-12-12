package judge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The wire is the contract: the backend is a typed-question API, so the request
// shape and the credential are what a port has to get exactly right.

func TestAskSendsTheSystemOneShape(t *testing.T) {
	var got struct {
		State     string                  `json:"state"`
		Questions map[string]NoulQuestion `json:"questions"`
		Model     string                  `json:"model"`
	}
	var auth string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			t.Errorf("path = %q, want /v1/systemone", r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		probability := 0.84
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{"q": map[string]any{"answer": "true", "probability": probability}},
		})
	}))
	defer server.Close()

	client, err := New(Config{BaseURL: server.URL, APIKey: "k", Model: "jev-1"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}

	probability, err := client.Probability(context.Background(), "fix the bug", "is it a prewalk", nil)
	if err != nil {
		t.Fatalf("probability: %v", err)
	}

	if probability != 0.84 {
		t.Errorf("probability = %v, want 0.84", probability)
	}
	if auth != "Bearer k" {
		t.Errorf("authorization = %q, want the bearer credential", auth)
	}
	if got.State != "fix the bug" {
		t.Errorf("state = %q", got.State)
	}
	if got.Questions["q"].Type != "noul" {
		t.Errorf("question type = %q, want noul", got.Questions["q"].Type)
	}
	if got.Model != "jev-1" {
		t.Errorf("model = %q, want it sent", got.Model)
	}
}

// A judge that answered nothing must not read as a confident no: the caller
// distinguishes "said no" from "did not say", and only one of them is a
// decision.
func TestMissingAnswerIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{}}`))
	}))
	defer server.Close()

	client, _ := New(Config{BaseURL: server.URL})

	if _, err := client.Probability(context.Background(), "s", "i", nil); err == nil {
		t.Fatal("an empty answer set produced a probability")
	}
}

func TestAnswerWithoutAProbabilityIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"q":{"answer":"true"}}}`))
	}))
	defer server.Close()

	client, _ := New(Config{BaseURL: server.URL})

	if _, err := client.Probability(context.Background(), "s", "i", nil); err == nil {
		t.Fatal("an answer with no probability produced one")
	}
}

// A probability outside the range is a backend bug, and a threshold applied to
// it would be a guess.
func TestOutOfRangeProbabilityIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"q":{"answer":"true","probability":1.4}}}`))
	}))
	defer server.Close()

	client, _ := New(Config{BaseURL: server.URL})

	if _, err := client.Probability(context.Background(), "s", "i", nil); err == nil {
		t.Fatal("a probability above 1 was accepted")
	}
}

// A non-2xx answer carries the backend's own words, which is what a deployment
// needs to see when a key is wrong.
func TestErrorStatusCarriesTheBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key"}`))
	}))
	defer server.Close()

	client, _ := New(Config{BaseURL: server.URL})

	_, err := client.Probability(context.Background(), "s", "i", nil)
	if err == nil {
		t.Fatal("a 401 produced an answer")
	}
	if got := err.Error(); !contains(got, "bad key") {
		t.Errorf("error = %q, want the body in it", got)
	}
}

// Auto-prewalk fails open, so a judge that never answers must not hold the turn:
// the timeout is what bounds it.
func TestTimeoutBoundsAJudgment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"answers":{"q":{"answer":"true","probability":0.9}}}`))
	}))
	defer server.Close()

	client, _ := New(Config{BaseURL: server.URL, Timeout: 20 * time.Millisecond})

	if _, err := client.Probability(context.Background(), "s", "i", nil); err == nil {
		t.Fatal("a judgment past the timeout returned an answer")
	}
}

func TestNewRequiresABaseURL(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("an empty base url was accepted")
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (haystack == needle || indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
