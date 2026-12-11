package balance

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransportRejectsUnsafeTargets(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "fc00::1", "0.0.0.0", "100.64.0.1"} {
		if publicIP(net.ParseIP(ip)) {
			t.Errorf("accepted %s", ip)
		}
	}
	for _, u := range []string{"http://example.com", "https://u:p@example.com", "https://example.com/#secret"} {
		if _, err := safeURL(u); err == nil {
			t.Errorf("accepted %s", u)
		}
	}
}

func TestTransportTimeout(t *testing.T) {
	c := newClient()
	c.http.Timeout = 20 * time.Millisecond
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	_, err := c.get(context.Background(), "https://example.com", nil)
	if err == nil || err.Error() != "balance query: unavailable" {
		t.Fatalf("timeout: %v", err)
	}
}
func TestTransportDoesNotFollowRedirects(t *testing.T) {
	calls := 0
	c := newClient()
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://other.example"}}, Body: io.NopCloser(strings.NewReader("secret")), Request: r}, nil
	})
	_, err := c.get(context.Background(), "https://example.com", nil)
	if err == nil || calls != 1 {
		t.Fatalf("redirect followed: %d %v", calls, err)
	}
}
func TestTransportBodyLimitAndRedaction(t *testing.T) {
	c := newClient()
	for _, tc := range []struct {
		status int
		body   string
	}{{200, strings.Repeat("x", maxBody+1)}, {401, "console-secret"}, {500, "Bearer console-secret"}} {
		c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
		})
		_, err := c.get(context.Background(), "https://example.com", nil)
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe error: %v", err)
		}
	}
}
func TestTransportPreservesQueryErrorFromDialer(t *testing.T) {
	c := newClient()
	c.http.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return nil, failure("invalid_config")
	})
	_, err := c.get(context.Background(), "https://example.com", nil)
	if err == nil || err.Error() != "balance query: invalid_config" {
		t.Fatalf("got %v, want invalid_config", err)
	}
}

func TestTransportOfficialEndpointUsesProviderProxy(t *testing.T) {
	c := newClient()
	u, err := safeURL("https://api.deepseek.com/user/balance")
	if err != nil {
		t.Fatal(err)
	}
	hc, err := c.httpClientFor(u, "http://127.0.0.1:7890", false)
	if err != nil {
		t.Fatalf("official endpoint rejected proxy: %v", err)
	}
	if hc.Transport == c.defaultTransport {
		t.Fatal("official endpoint did not use provider proxy transport")
	}
	if _, err := c.httpClientFor(u, "ftp://127.0.0.1:21", false); err == nil {
		t.Fatal("accepted unsupported proxy scheme")
	}
}

func TestAmountNormalization(t *testing.T) {
	for _, tc := range []struct{ value, rate, want string }{{"1234567", "500000", "2.469134"}, {"0", "1", "0"}, {"-0.25", "1", "-0.25"}, {"1000000000000000000000001", "1", "1000000000000000000000001"}} {
		got, err := amount(tc.value, tc.rate)
		if err != nil || got != tc.want {
			t.Fatalf("%v => %s %v", tc, got, err)
		}
	}
	for _, v := range []string{"NaN", "", "1/2", "Infinity"} {
		if _, err := amount(v, "1"); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
}
