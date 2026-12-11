package dingtalk

import (
	"strconv"
	"testing"
	"time"

	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"

	"auth/internal/gateway"
)

func TestNewRequiresCredentials(t *testing.T) {
	t.Parallel()
	if _, err := New(gateway.ChannelConfig{Platform: gateway.PlatformDingTalk}); err == nil {
		t.Fatal("expected error when credentials are missing")
	}
	plat, err := New(gateway.ChannelConfig{
		Platform:    gateway.PlatformDingTalk,
		Credentials: map[string]string{"clientId": "ding_id", "clientSecret": "ding_sec"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if plat.Type() != gateway.PlatformDingTalk {
		t.Fatalf("unexpected type %q", plat.Type())
	}
}

func TestParseBotMessage(t *testing.T) {
	t.Parallel()
	plat, err := New(gateway.ChannelConfig{
		ID:          "gwc_dt",
		Platform:    gateway.PlatformDingTalk,
		Credentials: map[string]string{"clientId": "ding_id", "clientSecret": "ding_sec"},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	a := plat.(*Adapter)

	msg, ok := a.parseBotMessage(&chatbot.BotCallbackDataModel{
		ConversationId:            "cid_group_1",
		ConversationType:          "2",
		ConversationTitle:         "研发群",
		MsgId:                     "msg_1",
		SenderStaffId:             "staff_1",
		SenderNick:                "张三",
		IsInAtList:                true,
		SessionWebhook:            "https://oapi.dingtalk.com/robot/sendBySession?session=abc",
		SessionWebhookExpiredTime: time.Now().Add(time.Hour).UnixMilli(),
		Msgtype:                   "text",
		Text:                      chatbot.BotCallbackDataTextModel{Content: " 帮我看看日志 "},
	})
	if !ok {
		t.Fatal("expected parsed message")
	}
	if !msg.IsGroup || !msg.Mentioned || msg.ScopeKey != "group:cid_group_1" || msg.Text != "帮我看看日志" {
		t.Fatalf("unexpected parsed message: %+v", msg)
	}
	if webhookExpired(msg.Reply.Extra["sessionWebhookExpiredTime"]) {
		t.Fatal("expected fresh webhook not to be expired")
	}
	if !webhookExpired(strconv.FormatInt(time.Now().Add(-time.Minute).UnixMilli(), 10)) {
		t.Fatal("expected past webhook to be expired")
	}
}
