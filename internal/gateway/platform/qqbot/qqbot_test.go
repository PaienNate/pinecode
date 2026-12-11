package qqbot

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sealdice/botgo/dto"
	"github.com/sealdice/botgo/interaction/webhook"

	"auth/internal/gateway"
)

func TestNewRequiresCredentials(t *testing.T) {
	t.Parallel()
	if _, err := New(gateway.ChannelConfig{Platform: gateway.PlatformQQBot}); err == nil {
		t.Fatal("expected error when credentials are missing")
	}
	plat, err := New(gateway.ChannelConfig{
		Platform:    gateway.PlatformQQBot,
		Credentials: map[string]string{"appId": "102000001", "appSecret": "secret_1234567890"},
		Options:     map[string]any{"mode": ModeWebhook, "sandbox": true},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	a := plat.(*Adapter)
	if a.Type() != gateway.PlatformQQBot || a.mode != ModeWebhook || !a.sandbox {
		t.Fatalf("unexpected adapter settings: mode=%s sandbox=%v", a.mode, a.sandbox)
	}
}

func TestMsgSeqAndCleanQQText(t *testing.T) {
	t.Parallel()
	plat, err := New(gateway.ChannelConfig{
		Platform:    gateway.PlatformQQBot,
		Credentials: map[string]string{"appId": "102000001", "appSecret": "secret_1234567890"},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	a := plat.(*Adapter)

	if s1, s2 := a.nextMsgSeq("m1"), a.nextMsgSeq("m1"); s1 != 1 || s2 != 2 {
		t.Fatalf("expected monotonic msg_seq 1,2 got %d,%d", s1, s2)
	}
	if got := cleanQQText("<@!123456>  hello world "); got != "hello world" {
		t.Fatalf("unexpected cleaned text %q", got)
	}

	ev := &dto.WSPayload{}
	ev.EventID = "ev_1"
	in := a.buildIncoming(
		ev,
		&dto.Message{
			ID:          "m_1",
			GroupOpenID: "grp_open_1",
			Content:     "<@!999> 查一下构建",
			Author:      &dto.User{MemberOpenID: "mem_1", Username: "Alice"},
		},
		"group", "group:grp_open_1", "grp_open_1", "mem_1", true, true,
	)
	if in == nil || in.Text != "查一下构建" || in.ScopeKey != "group:grp_open_1" {
		t.Fatalf("unexpected incoming message: %+v", in)
	}
}

func TestWebhookOpCode13Validation(t *testing.T) {
	t.Parallel()
	plat, err := New(gateway.ChannelConfig{
		Platform:    gateway.PlatformQQBot,
		Credentials: map[string]string{"appId": "102000001", "appSecret": "DG5g3B4j9X2KOErG"},
		Options:     map[string]any{"mode": ModeWebhook},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	a := plat.(*Adapter)
	a.whHandler = webhook.NewHandler(webhook.HandlerOptions{
		Credentials: a.creds,
		AckMode:     webhook.AckAsync,
	})

	body := `{"op":13,"d":{"plain_token":"Arq0D5A61EgUu4OxUvOp","event_ts":"1725442341"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/gateway/webhook/qqbot/gwc_1", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	a.HandleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for OpCode 13 validation, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		PlainToken string `json:"plain_token"`
		Signature  string `json:"signature"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode validation response failed: %v", err)
	}
	if resp.PlainToken != "Arq0D5A61EgUu4OxUvOp" || len(resp.Signature) == 0 {
		t.Fatalf("unexpected validation response: %+v", resp)
	}
}
