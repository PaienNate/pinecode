package feishu

import (
	"encoding/json"
	"strings"
	"testing"

	"auth/internal/gateway"
)

func TestNewRequiresCredentials(t *testing.T) {
	t.Parallel()
	if _, err := New(gateway.ChannelConfig{Platform: gateway.PlatformFeishu}); err == nil {
		t.Fatal("expected error when credentials are missing")
	}
	plat, err := New(gateway.ChannelConfig{
		Platform:    gateway.PlatformFeishu,
		Credentials: map[string]string{"appId": "cli_test", "appSecret": "sec_test"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if plat.Type() != gateway.PlatformFeishu {
		t.Fatalf("unexpected type %q", plat.Type())
	}
}

func TestBuildFeishuCardJSON(t *testing.T) {
	t.Parallel()
	card := gateway.BuildPermissionCard(gateway.PermissionPrompt{
		ID:        "per_1",
		SessionID: "ses_1",
		Action:    "shell",
		Resources: []string{"ls -la"},
	})
	raw, err := buildFeishuCardJSON(card)
	if err != nil {
		t.Fatalf("buildFeishuCardJSON failed: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if doc["schema"] != "2.0" {
		t.Fatalf("expected schema 2.0, got %v", doc["schema"])
	}
	if !strings.Contains(raw, "perm:ses_1:per_1:once") {
		t.Fatalf("expected permission button payload in card: %s", raw)
	}
}

func TestParseFeishuContentAndCleanText(t *testing.T) {
	t.Parallel()
	txt, atts := parseFeishuContent("text", `{"text":"@_user_1 你好 <at user_id=\"ou_1\">Bot</at>"}`, "om_1")
	if len(atts) != 0 {
		t.Fatalf("unexpected attachments: %+v", atts)
	}
	if got := cleanFeishuText(txt); got != "你好" {
		t.Fatalf("expected cleaned text '你好', got %q", got)
	}

	txt, atts = parseFeishuContent("post", `{"title":"标题","content":[[{"tag":"text","text":"正文"},{"tag":"img","image_key":"img_k1"}]]}`, "om_2")
	if !strings.Contains(txt, "标题") || !strings.Contains(txt, "正文") {
		t.Fatalf("unexpected post text: %q", txt)
	}
	if len(atts) != 1 || atts[0].FileKey != "img_k1" {
		t.Fatalf("unexpected post attachments: %+v", atts)
	}
}
