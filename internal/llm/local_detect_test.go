package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDetectLocalServersFindsOllamaAndLMStudio(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"name":"llama3.2:latest"},{"name":"qwen2.5-coder:7b"}]}`))
	}))
	defer ollama.Close()

	lms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-coder-v2"},{"id":"mistral-7b"}]}`))
	}))
	defer lms.Close()

	t.Setenv("OLLAMA_HOST", ollama.URL)
	prevLMS := lmStudioBaseURL
	lmStudioBaseURL = lms.URL
	defer func() { lmStudioBaseURL = prevLMS }()

	servers := DetectLocalServers(context.Background())
	if len(servers) != 2 {
		t.Fatalf("servers = %+v, want 2", servers)
	}
	if servers[0].Name != "Ollama" || servers[0].SuggestedModel != "qwen2.5-coder:7b" {
		t.Fatalf("ollama = %+v", servers[0])
	}
	if servers[1].Name != "LM Studio" || servers[1].SuggestedModel != "deepseek-coder-v2" {
		t.Fatalf("lmstudio = %+v", servers[1])
	}
}
