package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// LocalServer describes a locally running OpenAI-compatible inference server
// (Ollama or LM Studio) discovered on loopback.
type LocalServer struct {
	Name           string   `json:"name"`
	BaseURL        string   `json:"baseURL"`
	Models         []string `json:"models"`
	SuggestedModel string   `json:"suggestedModel,omitempty"`
}

var (
	localProbeTimeout = 700 * time.Millisecond
	lmStudioBaseURL   = "http://127.0.0.1:1234"
)

// DetectLocalServers probes Ollama (honouring OLLAMA_HOST) and LM Studio in
// parallel and returns every running local server found.
func DetectLocalServers(parent context.Context) []LocalServer {
	ctx, cancel := context.WithTimeout(parent, localProbeTimeout)
	defer cancel()

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		ollamaSrv *LocalServer
		lmSrv     *LocalServer
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		if srv, ok := detectOllama(ctx, ollamaHostURL()); ok {
			mu.Lock()
			ollamaSrv = &srv
			mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		if srv, ok := detectLMStudio(ctx, lmStudioBaseURL); ok {
			mu.Lock()
			lmSrv = &srv
			mu.Unlock()
		}
	}()
	wg.Wait()

	out := make([]LocalServer, 0, 2)
	if ollamaSrv != nil {
		out = append(out, *ollamaSrv)
	}
	if lmSrv != nil {
		out = append(out, *lmSrv)
	}
	return out
}

func ollamaHostURL() string {
	h := strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	if h == "" {
		return "http://127.0.0.1:11434"
	}
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	return strings.TrimRight(h, "/")
}

func detectOllama(ctx context.Context, base string) (LocalServer, bool) {
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if !probeLocalJSON(ctx, base+"/api/tags", &tags) {
		return LocalServer{}, false
	}
	srv := LocalServer{
		Name:    "Ollama",
		BaseURL: base + "/v1",
		Models:  make([]string, 0, len(tags.Models)),
	}
	for _, m := range tags.Models {
		if id := strings.TrimSpace(m.Name); id != "" {
			srv.Models = append(srv.Models, id)
		}
	}
	sort.Strings(srv.Models)
	srv.SuggestedModel = SuggestLocalModel(srv.Models)
	return srv, true
}

func detectLMStudio(ctx context.Context, base string) (LocalServer, bool) {
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if !probeLocalJSON(ctx, base+"/v1/models", &list) {
		return LocalServer{}, false
	}
	srv := LocalServer{
		Name:    "LM Studio",
		BaseURL: base + "/v1",
		Models:  make([]string, 0, len(list.Data)),
	}
	for _, m := range list.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			srv.Models = append(srv.Models, id)
		}
	}
	sort.Strings(srv.Models)
	srv.SuggestedModel = SuggestLocalModel(srv.Models)
	return srv, true
}

func probeLocalJSON(ctx context.Context, url string, into any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	return json.NewDecoder(resp.Body).Decode(into) == nil
}

// SuggestLocalModel prefers a coding-oriented model when one is installed,
// otherwise returns the first model alphabetically.
func SuggestLocalModel(models []string) string {
	if len(models) == 0 {
		return ""
	}
	for _, m := range models {
		lower := strings.ToLower(m)
		if strings.Contains(lower, "coder") || strings.Contains(lower, "code") {
			return m
		}
	}
	return models[0]
}
