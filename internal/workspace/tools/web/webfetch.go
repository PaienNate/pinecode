package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/html/charset"

	"auth/internal/workspace/tooling"
)

// maxFetchBodyBytes bounds what webfetch reads from a response. A page larger
// than this is refused rather than truncated: half an article is worse than a
// clear failure, and the model can fetch a narrower page instead.
const maxFetchBodyBytes = 4 << 20

const (
	fetchDefaultTimeoutSeconds = 30
	fetchMaxTimeoutSeconds     = 120
	fetchDefaultMaxChars       = 120_000
)

// WebFetchTool downloads a public page and returns its article text as markdown.
func WebFetchTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "webfetch",
			Description: "Download an http(s) page and return its main article text as Markdown. " +
				"Private networks and localhost are refused when the target IP guard is enabled. " +
				"Use it to read documentation or an article whose address you already have.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "Absolute http or https URL",
					},
					"timeout_seconds": map[string]any{
						"type":        "integer",
						"description": "HTTP timeout in seconds (default 30, max 120)",
					},
					"max_chars": map[string]any{
						"type":        "integer",
						"description": "Maximum markdown characters to return (default 120000)",
					},
				},
				"required": []string{"url"},
			},
		},
		Execute: executeWebFetch,
	}
}

type webFetchArgs struct {
	URL            string `json:"url"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	MaxChars       int    `json:"max_chars"`
}

func executeWebFetch(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	var args webFetchArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("parse args: %w", err)
	}

	timeout := args.TimeoutSeconds
	if timeout <= 0 {
		timeout = fetchDefaultTimeoutSeconds
	}
	if timeout > fetchMaxTimeoutSeconds {
		timeout = fetchMaxTimeoutSeconds
	}

	maxChars := args.MaxChars
	if maxChars <= 0 || maxChars > fetchDefaultMaxChars {
		maxChars = fetchDefaultMaxChars
	}

	validateIP := env != nil && env.WebFetchValidateIP
	body, contentType, finalURL, err := fetchPage(ctx, args.URL, time.Duration(timeout)*time.Second, validateIP)
	if err != nil {
		return "", err
	}

	text, err := renderPage(body, contentType)
	if err != nil {
		return "", fmt.Errorf("%s: %w", finalURL, err)
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("no readable text at %s", finalURL)
	}
	if len(text) > maxChars {
		cut := tooling.SafeUTF8Prefix(text, maxChars)
		text = strings.TrimRight(text[:cut], "\r\n") + "\n\n...truncated..."
	}

	return text, nil
}

// fetchPage GETs a page, judging every hop against the SSRF guard when validateIP is true.
func fetchPage(ctx context.Context, raw string, timeout time.Duration, validateIP bool) ([]byte, string, string, error) {
	if _, err := validateFetchURL(ctx, raw, validateIP); err != nil {
		return nil, "", "", err
	}

	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if !validateIP {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("%w: invalid dial address", ErrDisallowedURL)
			}
			addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
			if err != nil {
				return fmt.Errorf("%w: invalid dial ip", ErrDisallowedURL)
			}
			return checkAddrAllowed(addr)
		},
	}
	transport := &http.Transport{
		Proxy:                 nil, // Never bypass SSRF IP checks through HTTP_PROXY/HTTPS_PROXY.
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			// A redirect is the simplest way around an initial check: the first
			// address is public and the second is the metadata endpoint.
			if _, err := validateFetchURL(req.Context(), req.URL.String(), validateIP); err != nil {
				return err
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(raw), nil)
	if err != nil {
		return nil, "", "", err
	}
	// A readable page is what we are after; a client that cannot be told apart
	// is more likely to be refused.
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; PineCode/1.0)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", "", fmt.Errorf("fetch: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", "", fmt.Errorf("http %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBodyBytes+1))
	if err != nil {
		return nil, "", "", fmt.Errorf("read body: %w", err)
	}
	if len(body) > maxFetchBodyBytes {
		return nil, "", "", fmt.Errorf("response body exceeds %d bytes", maxFetchBodyBytes)
	}

	return body, resp.Header.Get("Content-Type"), resp.Request.URL.String(), nil
}

// renderPage turns a response into markdown. HTML is converted; anything else
// that is text is returned as it came, because a plain-text page, a JSON
// document or a raw markdown file is already what the model should read.
func renderPage(body []byte, contentType string) (string, error) {
	kind := contentKindOf(body)
	if kind == contentKindBinary {
		return "", fmt.Errorf("binary response (%s); webfetch reads text pages only", contentType)
	}

	text := decodeText(body, contentType)

	if kind == contentKindHTML {
		return HTMLToMarkdown(text)
	}

	return text, nil
}

// contentKind is how a body is treated.
type contentKind int

const (
	contentKindHTML contentKind = iota
	contentKindText
	contentKindBinary
)

// contentKindOf sniffs a body: markup becomes markdown, other text is returned
// as it came, and anything with a NUL byte is not text at all.
func contentKindOf(body []byte) contentKind {
	if len(body) == 0 {
		return contentKindText
	}
	if bytes.IndexByte(body, 0) >= 0 {
		return contentKindBinary
	}

	head := strings.ToLower(string(body))
	if len(head) > 512 {
		head = head[:512]
	}
	for _, marker := range []string{"<!doctype html", "<html", "<head", "<body", "<div", "<p ", "<article"} {
		if strings.Contains(head, marker) {
			return contentKindHTML
		}
	}

	return contentKindText
}

// decodeText converts a body to UTF-8, honouring the charset in the header or
// in a meta tag: a page served as GBK or Shift_JIS is unreadable otherwise.
func decodeText(body []byte, contentType string) string {
	reader, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		// An unknown charset is not a reason to refuse the page; the bytes are
		// likely UTF-8 already.
		return string(body)
	}

	decoded, err := io.ReadAll(reader)
	if err != nil {
		return string(body)
	}

	return string(decoded)
}
