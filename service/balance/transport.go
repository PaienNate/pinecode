package balance

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxBody = 1 << 20

type client struct{ http *http.Client }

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
	// Direct connections ensure target validation cannot be bypassed by a proxy.
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, failure("invalid_config")
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, failure("unavailable")
		}
		if len(ips) == 0 {
			return nil, failure("unavailable")
		}
		for _, ip := range ips {
			if !publicIP(ip.IP) {
				return nil, failure("invalid_config")
			}
		}
		dialer := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, failure("unavailable")
	}
	return &client{http: &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *client) get(ctx context.Context, raw string, headers map[string]string) (map[string]any, error) {
	if _, err := safeURL(raw); err != nil {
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
	res, err := c.http.Do(req)
	if err != nil {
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
