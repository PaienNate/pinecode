package balance

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"auth/internal/host/config"
	"auth/internal/llm"
)

const maxBody = 1 << 20

type client struct {
	http             *http.Client
	defaultTransport http.RoundTripper
}

func publicIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if v := ip.To4(); v != nil {
		// Carrier-grade NAT, benchmarking, reserved and protocol-assignment ranges.
		if v[0] == 0 || v[0] >= 224 || (v[0] == 100 && v[1] >= 64 && v[1] <= 127) || (v[0] == 198 && (v[1] == 18 || v[1] == 19)) || (v[0] == 192 && v[1] == 0) {
			return false
		}
	}
	return true
}
func safeURL(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, failure("invalid_config")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !publicIP(ip) {
		return nil, failure("invalid_config")
	}
	return u, nil
}
func newClient() *client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Direct connections ensure target validation for user-supplied endpoints
	// cannot be bypassed by an unexpected proxy.
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, failure("invalid_config")
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, failure("unavailable")
		}
		for _, ip := range ips {
			if !publicIP(ip.IP) {
				return nil, failure("invalid_config")
			}
		}
		// Bound each candidate IP's dial timeout so one unreachable address
		// (for example an unresponsive IPv6 AAAA record) does not exhaust the
		// whole request timeout before remaining addresses are tried.
		dialer := net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, failure("unavailable")
	}
	return &client{
		http:             &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		defaultTransport: transport,
	}
}
func (c *client) httpClientFor(u *url.URL, proxySetting string, userEndpoint bool) (*http.Client, error) {
	// Tests replace c.http.Transport with a stub RoundTripper; keep using it verbatim.
	if c.http.Transport != c.defaultTransport {
		return c.http, nil
	}
	if !userEndpoint {
		// Official fixed endpoints (DeepSeek, GLM) follow the exact same
		// provider proxy and Happy Eyeballs transport as inference calls.
		hc, err := llm.HTTPClientForProviderProxy(proxySetting)
		if err != nil {
			return nil, failure("invalid_config")
		}
		return &http.Client{Transport: hc.Transport, Timeout: c.http.Timeout, CheckRedirect: c.http.CheckRedirect}, nil
	}
	// User-supplied endpoints (newapi): honour an explicit provider/environment
	// proxy when present; otherwise enforce the direct public-IP SSRF dialer.
	mode, _, err := config.ParseProxySetting(proxySetting)
	if err != nil {
		return nil, failure("invalid_config")
	}
	useProxy := mode == config.ProxyModeURL
	if mode == config.ProxyModeInherit {
		if envProxy, envErr := llm.EnvironmentProxyFor(u); envErr == nil && envProxy != nil {
			useProxy = true
		}
	}
	if useProxy {
		hc, err := llm.HTTPClientForProviderProxy(proxySetting)
		if err != nil {
			return nil, failure("invalid_config")
		}
		return &http.Client{Transport: hc.Transport, Timeout: c.http.Timeout, CheckRedirect: c.http.CheckRedirect}, nil
	}
	return c.http, nil
}
func (c *client) get(ctx context.Context, raw string, headers map[string]string) (map[string]any, error) {
	return c.getWithOptions(ctx, raw, headers, "", true)
}
func (c *client) getWithOptions(ctx context.Context, raw string, headers map[string]string, proxySetting string, userEndpoint bool) (map[string]any, error) {
	u, err := safeURL(raw)
	if err != nil {
		return nil, err
	}
	hc, err := c.httpClientFor(u, proxySetting, userEndpoint)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, failure("invalid_config")
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := hc.Do(req)
	if err != nil {
		var q *QueryError
		if errors.As(err, &q) {
			slog.Default().WarnContext(ctx, "balance query rejected", "host", u.Hostname(), "code", q.Code)
			return nil, q
		}
		cause := err
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			cause = urlErr.Err
		}
		slog.Default().WarnContext(ctx, "balance query request failed", "host", u.Hostname(), "error", cause)
		return nil, failure("unavailable")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, failure("unauthorized")
	case res.StatusCode == http.StatusTooManyRequests:
		delay := time.Minute
		if seconds, e := strconv.Atoi(res.Header.Get("Retry-After")); e == nil && seconds > 0 {
			delay = time.Duration(min(seconds, 300)) * time.Second
		} else if at, e := http.ParseTime(res.Header.Get("Retry-After")); e == nil {
			delay = max(time.Second, min(5*time.Minute, time.Until(at)))
		}
		return nil, &QueryError{Code: "rate_limited", RetryAfter: delay}
	case res.StatusCode < 200 || res.StatusCode >= 300:
		slog.Default().WarnContext(ctx, "balance query unexpected status", "host", u.Hostname(), "status", res.StatusCode)
		return nil, failure("unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return nil, failure("invalid_response")
	}
	var out map[string]any
	d := json.NewDecoder(strings.NewReader(string(body)))
	d.UseNumber()
	if err = d.Decode(&out); err != nil || out == nil {
		return nil, failure("invalid_response")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return nil, failure("invalid_response")
	}
	return out, nil
}
