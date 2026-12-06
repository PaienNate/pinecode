package balance

import (
	"context"
	"net/http"
	"testing"
	"time"

	"auth/model"
	"auth/service/provider"
)

func TestGLMWindows(t *testing.T) {
	c := fixtureClient(t, `{"success":true,"data":{"level":"Pro","limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":75,"nextResetTime":1800000000000},{"type":"CREDIT_LIMIT","unit":6,"percentage":110},{"type":"TOKENS_LIMIT","unit":3,"percentage":0},{"type":"TOKENS_LIMIT","unit":99,"percentage":"100"},{"type":"TOKENS_LIMIT","unit":3}]}}`, func(r *http.Request) {
		if r.URL.String() != "https://open.bigmodel.cn/api/monitor/usage/quota/limit" || r.Header.Get("Authorization") != "glm-token" {
			t.Fatal("wrong GLM destination/header")
		}
	})
	got, err := c.query(context.Background(), model.ProviderModel{APIKey: "wrong-inference", BalanceToken: "glm-token"}, provider.BalanceConfig{Adapter: "glm-coding"})
	if err != nil || len(got.Entries) != 4 || len(got.Warnings) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if got.Entries[0].RemainingPercent != 25 || got.Entries[1].UsedPercent != 110 || got.Entries[1].RemainingPercent != 0 || got.Entries[3].Window != "unknown" {
		t.Fatal(got)
	}
	if got.Entries[0].ResetsAt.Unix() != 1800000000 {
		t.Fatal("bad reset timestamp")
	}
}
func TestGLMFailure(t *testing.T) {
	for _, body := range []string{`{}`, `{"success":false,"data":{"limits":[]}}`, `{"data":{"limits":[]}}`, `{"data":{"limits":[{"type":"TOKENS_LIMIT","percentage":-1}]}}`, `{"data":{"limits":[{"type":"TOKENS_LIMIT","percentage":"NaN"}]}}`, `{"data":{"limits":[{"type":"TOKENS_LIMIT"}]}}`} {
		c := fixtureClient(t, body, nil)
		_, err := c.query(context.Background(), model.ProviderModel{BalanceToken: "token"}, provider.BalanceConfig{Adapter: "glm-coding"})
		if err == nil {
			t.Fatal("accepted invalid GLM response", body)
		}
	}
}
func TestGLMResetTime(t *testing.T) {
	for _, v := range []any{"1800000000", "1800000000000", "2027-01-15T08:00:00Z"} {
		if resetTime(v) == nil {
			t.Fatalf("missing parsed time %v", v)
		}
	}
	for _, v := range []any{nil, "bad", "2027-01-15 08:00:00", "NaN", "-1"} {
		if resetTime(v) != nil {
			t.Fatalf("guessed invalid time %v", v)
		}
	}
	if at := resetTime("1000000000"); at == nil || !at.Before(time.Now()) {
		t.Fatal("past time was dropped")
	}
}
