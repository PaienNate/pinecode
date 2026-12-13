package balance

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"auth/model"
	"auth/service/provider"
)

func commandCodeJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestCommandCodeFullReport(t *testing.T) {
	t.Parallel()

	c := newClient()
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer cc-secret-key" {
			return commandCodeJSONResponse(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
		}
		if r.Header.Get("X-Command-Code-Version") == "" || r.Header.Get("X-Cli-Environment") != "production" {
			t.Fatalf("missing Command Code headers: %v", r.Header)
		}
		switch r.URL.Path {
		case "/alpha/whoami":
			return commandCodeJSONResponse(http.StatusOK, `{"user":{"name":"Alice"},"org":{"id":"org_42","name":"Demo"}}`), nil
		case "/alpha/billing/subscriptions":
			if r.URL.Query().Get("orgId") != "org_42" {
				t.Fatalf("expected orgId=org_42, got %q", r.URL.RawQuery)
			}
			return commandCodeJSONResponse(http.StatusOK, `{"data":{"planId":"individual-pro-v1","status":"active","currentPeriodStart":"2026-12-01T00:00:00Z","currentPeriodEnd":"2027-01-01T00:00:00Z"}}`), nil
		case "/alpha/billing/credits":
			return commandCodeJSONResponse(http.StatusOK, `{
				"credits":{"monthlyCredits":65.5,"purchasedCredits":10,"freeCredits":2.5,"belowThreshold":false},
				"windowLimits":{
					"limited":false,
					"fiveHour":{"used":4,"cap":16,"exceeded":false,"resetAt":"2026-12-13T16:00:00Z"},
					"weekly":{"used":12,"cap":40,"exceeded":false,"resetAt":1797600000000}
				}
			}`), nil
		case "/alpha/usage/summary":
			if r.URL.Query().Get("since") != "2026-12-01T00:00:00Z" {
				t.Fatalf("expected since query, got %q", r.URL.RawQuery)
			}
			return commandCodeJSONResponse(http.StatusOK, `{"totalMonthlyCredits":14.5}`), nil
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
			return nil, errors.New("unexpected")
		}
	})

	row := model.ProviderModel{
		Type:   "openai",
		APIKey: "cc-secret-key",
	}
	reading, err := c.query(context.Background(), row, provider.BalanceConfig{Version: 1, Adapter: "commandcode"})
	if err != nil {
		t.Fatalf("commandcode query failed: %v", err)
	}
	if reading.Plan != "Pro" {
		t.Fatalf("expected plan Pro, got %q", reading.Plan)
	}
	if reading.Available == nil || !*reading.Available {
		t.Fatalf("expected available=true, got %v", reading.Available)
	}
	if len(reading.Entries) != 4 {
		t.Fatalf("expected 4 entries (credits + monthly + 5h + weekly), got %d: %+v", len(reading.Entries), reading.Entries)
	}
	bal := reading.Entries[0]
	if bal.Kind != "balance" || bal.Remaining != "65.5" || bal.Used != "14.5" || bal.Granted != "2.5" || bal.ToppedUp != "10" || bal.Unit != "credits" {
		t.Fatalf("unexpected balance entry: %+v", bal)
	}
	fiveH := reading.Entries[2]
	if fiveH.Kind != "window" || fiveH.Window != "five_hour" || fiveH.UsedPercent != 25 || fiveH.RemainingPercent != 75 || fiveH.ResetsAt == nil {
		t.Fatalf("unexpected 5h window: %+v", fiveH)
	}
	weekly := reading.Entries[3]
	if weekly.Kind != "window" || weekly.Window != "weekly" || weekly.UsedPercent != 30 || weekly.RemainingPercent != 70 || weekly.ResetsAt == nil {
		t.Fatalf("unexpected weekly window: %+v", weekly)
	}
}

func TestCommandCodeTokenOverrideAndAuthFailure(t *testing.T) {
	t.Parallel()

	var seenAuth string
	c := newClient()
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seenAuth = r.Header.Get("Authorization")
		return commandCodeJSONResponse(http.StatusUnauthorized, `{"error":"invalid token"}`), nil
	})

	row := model.ProviderModel{
		Type:         "openai",
		APIKey:       "inference-key",
		BalanceToken: "override-token",
	}
	_, err := c.query(context.Background(), row, provider.BalanceConfig{Version: 1, Adapter: "commandcode"})
	var qErr *QueryError
	if !errors.As(err, &qErr) || qErr.Code != "unauthorized" {
		t.Fatalf("expected unauthorized QueryError, got %v", err)
	}
	if seenAuth != "Bearer override-token" {
		t.Fatalf("expected BalanceToken to override APIKey, got %q", seenAuth)
	}
}
