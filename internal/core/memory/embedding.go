package memory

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

// EmbeddingPresets returns curated Chinese-capable embedding configurations for
// both local Ollama and cloud OpenAI-compatible APIs.
func EmbeddingPresets() []EmbeddingPreset {
	return []EmbeddingPreset{
		{
			ID:    "ollama-bge-m3",
			Name:  "Ollama · BGE-M3（本机免费 · 中英多语言首选）",
			URL:   "http://127.0.0.1:11434/v1",
			Model: "bge-m3",
			Dim:   0,
			Local: true,
			Note:  "本机运行 ollama pull bge-m3 即可，默认原生 1024 维，中英混排与代码术语召回极稳",
		},
		{
			ID:          "ollama-qwen3-embedding",
			Name:        "Ollama · Qwen3-Embedding（本机免费 · 中文代码极强）",
			URL:         "http://127.0.0.1:11434/v1",
			Model:       "qwen3-embedding",
			QueryPrefix: "Instruct: 根据查询检索最相关的历史记忆与工程决策\nQuery: ",
			Dim:         0,
			Local:       true,
			Note:        "本机运行 ollama pull qwen3-embedding，使用模型原生维度并自动附带中文指令前缀",
		},
		{
			ID:    "dashscope-v4",
			Name:  "阿里云百炼 · text-embedding-v4",
			URL:   "https://dashscope.aliyuncs.com/compatible-mode/v1",
			Model: "text-embedding-v4",
			Dim:   0,
			Note:  "中文 MTEB 表现第一梯队，默认原生 1024 维，直接兼容 OpenAI Embeddings 协议",
		},
		{
			ID:    "siliconflow-bge-m3",
			Name:  "硅基流动 · BAAI/bge-m3",
			URL:   "https://api.siliconflow.cn/v1",
			Model: "BAAI/bge-m3",
			Dim:   0,
			Note:  "高性价比托管 BGE-M3（原生 1024 维，不传 dimensions 参数以兼容硅基流动接口）",
		},
		{
			ID:          "siliconflow-qwen3",
			Name:        "硅基流动 · Qwen/Qwen3-Embedding-4B",
			URL:         "https://api.siliconflow.cn/v1",
			Model:       "Qwen/Qwen3-Embedding-4B",
			QueryPrefix: "Instruct: 根据查询检索最相关的历史记忆与工程决策\nQuery: ",
			Dim:         0,
			Note:        "通义新一代开源中文/代码 Embedding，使用原生维度并附带推荐 QueryPrefix",
		},
		{
			ID:    "openai-small",
			Name:  "OpenAI · text-embedding-3-small",
			URL:   "https://api.openai.com/v1",
			Model: "text-embedding-3-small",
			Dim:   0,
			Note:  "通用多语言 Embedding（默认原生 1536 维），中英混排表现均衡",
		},
	}
}

// EmbedUsage captures token and latency telemetry for one embedding request.
type EmbedUsage struct {
	BaseURL      string
	Model        string
	InputTokens  int64
	DurationMS   int64
	StatusCode   int
	ErrorMessage string
}

// EmbedClient calls any OpenAI-compatible `/v1/embeddings` endpoint (cloud or
// local Ollama/vLLM/LM Studio) using pure Go net/http with zero CGO.
type EmbedClient struct {
	BaseURL     string
	APIKey      string
	Model       string
	QueryPrefix string
	Dimensions  int
	HTTPClient  *http.Client
	OnUsage     func(ctx context.Context, usage EmbedUsage)
}

// Enabled reports whether the client has enough config to embed text.
func (c *EmbedClient) Enabled() bool {
	return c != nil && strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// EmbedDocument embeds one stored memory document (never prepending QueryPrefix).
func (c *EmbedClient) EmbedDocument(ctx context.Context, text string) ([]float32, error) {
	vecs, err := c.EmbedBatch(ctx, []string{text}, false)
	if err != nil {
		return nil, err
	}
	if len(vecs) == 0 {
		return nil, errors.New("embedding endpoint returned empty vectors")
	}
	return vecs[0], nil
}

// EmbedQuery embeds a search query, prepending QueryPrefix when configured for
// asymmetric retrievers such as Qwen3-Embedding or E5.
func (c *EmbedClient) EmbedQuery(ctx context.Context, query string) ([]float32, error) {
	vecs, err := c.EmbedBatch(ctx, []string{query}, true)
	if err != nil {
		return nil, err
	}
	if len(vecs) == 0 {
		return nil, errors.New("embedding endpoint returned empty vectors")
	}
	return vecs[0], nil
}

// EmbedBatch embeds a batch of inputs in one request.
func (c *EmbedClient) EmbedBatch(ctx context.Context, inputs []string, isQuery bool) ([][]float32, error) {
	if !c.Enabled() {
		return nil, errors.New("embedding client is not configured")
	}
	if len(inputs) == 0 {
		return nil, nil
	}

	prepared := make([]string, len(inputs))
	for i, s := range inputs {
		trimmed := TruncateRunes(strings.TrimSpace(s), 2048)
		if isQuery && c.QueryPrefix != "" {
			trimmed = c.QueryPrefix + trimmed
		}
		prepared[i] = trimmed
	}

	endpoint := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if !strings.HasSuffix(endpoint, "/embeddings") {
		endpoint += "/embeddings"
	}

	started := time.Now()
	statusCode, respBody, err := c.doEmbedRequest(ctx, endpoint, prepared, c.Dimensions > 0)
	if err != nil {
		if c.OnUsage != nil {
			c.OnUsage(ctx, EmbedUsage{
				BaseURL:      strings.TrimSpace(c.BaseURL),
				Model:        strings.TrimSpace(c.Model),
				DurationMS:   time.Since(started).Milliseconds(),
				StatusCode:   statusCode,
				ErrorMessage: err.Error(),
			})
		}
		return nil, err
	}
	// Many OpenAI-compatible models (notably SiliconFlow BAAI/bge-m3, returning
	// HTTP 400 code 20015) reject the optional `dimensions` parameter because they
	// do not support Matryoshka truncation. Automatically retry once without it.
	if (statusCode == http.StatusBadRequest || statusCode == http.StatusUnprocessableEntity) && c.Dimensions > 0 {
		if retryCode, retryBody, retryErr := c.doEmbedRequest(ctx, endpoint, prepared, false); retryErr == nil && retryCode >= 200 && retryCode < 300 {
			statusCode, respBody = retryCode, retryBody
		}
	}
	elapsedMS := time.Since(started).Milliseconds()
	if statusCode < 200 || statusCode >= 300 {
		msg := strings.TrimSpace(string(respBody))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		errOut := fmt.Errorf("embedding endpoint HTTP %d: %s", statusCode, msg)
		if c.OnUsage != nil {
			c.OnUsage(ctx, EmbedUsage{
				BaseURL:      strings.TrimSpace(c.BaseURL),
				Model:        strings.TrimSpace(c.Model),
				DurationMS:   elapsedMS,
				StatusCode:   statusCode,
				ErrorMessage: errOut.Error(),
			})
		}
		return nil, errOut
	}

	var parsed struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int64 `json:"prompt_tokens"`
			TotalTokens  int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(parsed.Data) == 0 {
		return nil, errors.New("embedding endpoint returned no data")
	}

	if c.OnUsage != nil {
		inTok := parsed.Usage.PromptTokens
		if inTok <= 0 {
			inTok = parsed.Usage.TotalTokens
		}
		if inTok <= 0 {
			for _, s := range prepared {
				inTok += int64(EstimateTokens(s))
			}
		}
		c.OnUsage(ctx, EmbedUsage{
			BaseURL:     strings.TrimSpace(c.BaseURL),
			Model:       strings.TrimSpace(c.Model),
			InputTokens: inTok,
			DurationMS:  elapsedMS,
			StatusCode:  statusCode,
		})
	}

	out := make([][]float32, len(inputs))
	for i, item := range parsed.Data {
		idx := item.Index
		if idx < 0 || idx >= len(out) {
			idx = i
		}
		if idx < len(out) {
			out[idx] = item.Embedding
		}
	}
	return out, nil
}

func (c *EmbedClient) doEmbedRequest(ctx context.Context, endpoint string, prepared []string, includeDimensions bool) (int, []byte, error) {
	var inputPayload any = prepared
	if len(prepared) == 1 {
		inputPayload = prepared[0]
	}
	payload := map[string]any{
		"model": strings.TrimSpace(c.Model),
		"input": inputPayload,
	}
	if includeDimensions && c.Dimensions > 0 {
		payload["dimensions"] = c.Dimensions
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(c.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("request embedding endpoint: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, nil, fmt.Errorf("read embedding response: %w", err)
	}
	return resp.StatusCode, respBody, nil
}
