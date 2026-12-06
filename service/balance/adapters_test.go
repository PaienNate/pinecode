package balance

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"auth/model"
	"auth/service/provider"
)

func fixtureClient(t *testing.T, body string, check func(*http.Request)) *client {
	t.Helper()
	c := newClient()
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if check != nil {
			check(r)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	return c
}
func TestDeepSeekBalance(t *testing.T) {
	c := fixtureClient(t, `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"12.34"},{"currency":"USD","total_balance":"-0.01"}]}`, func(r *http.Request) {
		if r.URL.String() != "https://api.deepseek.com/user/balance" || r.Header.Get("Authorization") != "Bearer inference" {
			t.Fatal("incorrect destination or key")
		}
	})
	got, err := c.query(context.Background(), model.ProviderModel{APIKey: "inference", BalanceToken: "wrong"}, provider.BalanceConfig{Adapter: "deepseek"})
	if err != nil || len(got.Entries) != 2 || got.Entries[0].Remaining != "12.34" || *got.Available {
		t.Fatalf("%+v %v", got, err)
	}
	for _, body := range []string{`{}`, `{"balance_infos":[{"currency":"CNY"}]}`, `{"balance_infos":[{"total_balance":"0"}]}`} {
		c = fixtureClient(t, body, nil)
		if _, err = c.query(context.Background(), model.ProviderModel{APIKey: "key"}, provider.BalanceConfig{Adapter: "deepseek"}); err == nil {
			t.Fatal("accepted missing balance")
		}
	}
}
func TestNewAPIBalance(t *testing.T) {
	c := fixtureClient(t, `{"success":true,"data":{"quota":1234567,"used_quota":0}}`, func(r *http.Request) {
		if r.URL.String() != "https://relay.example/sub/api/user/self" || r.Header.Get("Authorization") != "Bearer console" || r.Header.Get("New-Api-User") != "9" {
			t.Fatal("wrong newapi request")
		}
		if r.Header.Get("X-Llm") != "" {
			t.Fatal("inference headers leaked")
		}
	})
	cfg := provider.BalanceConfig{Adapter: "newapi", Endpoint: "https://relay.example/sub", Unit: "CNY", QuotaPerUnit: 500000, UserID: "9"}
	row := model.ProviderModel{APIKey: "inference", BalanceToken: "console", HTTPHeaders: `{"X-LLM":"secret"}`}
	got, err := c.query(context.Background(), row, cfg)
	if err != nil || got.Entries[0].Remaining != "2.469134" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, body := range []string{`{"success":true,"data":{"used_quota":5}}`, `{"success":false,"data":{"quota":0}}`, `<html>login</html>`} {
		c = fixtureClient(t, body, nil)
		if _, err = c.query(context.Background(), row, cfg); err == nil {
			t.Fatal("accepted invalid response")
		}
	}
	row.BalanceToken = ""
	if _, err = c.query(context.Background(), row, cfg); err == nil {
		t.Fatal("inference key fallback must not happen")
	}
}
