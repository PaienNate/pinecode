package contractimpl

import (
	"context"
	"log/slog"
	"testing"

	"auth/api/contract"
	"auth/internal/gateway"
	gatewayplatform "auth/internal/gateway/platform"
	"auth/model"
)

func TestGatewayContractCRUDAndSecretMasking(t *testing.T) {
	t.Parallel()
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.GatewayChannelModel{}, &model.GatewayBindingModel{}); err != nil {
		t.Fatalf("migrate gateway tables: %v", err)
	}

	deps := PrepareDeps(Deps{
		DB:        db,
		Directory: t.TempDir(),
	})
	reg := gateway.NewRegistry()
	gatewayplatform.RegisterAll(reg)
	mgr := gateway.NewManager(reg, model.NewGatewayStore(db, db), NewGatewayBackend(deps), slog.Default())
	deps.Gateway = mgr
	h := New(deps)

	ctx := context.Background()

	// Create a disabled Feishu channel so no external network connection is attempted.
	rawCreated, err := h(ctx, "gateway.channel.create", &contract.GatewayChannelCreateRequest{
		Body: contract.GatewayChannelWriteBody{
			Name:             "研发飞书机器人",
			Platform:         "feishu",
			Enabled:          false,
			AppID:            "cli_123456",
			AppSecret:        "super_secret_value",
			PermissionPolicy: "ask",
			GroupPolicy:      "mention",
			AllowFrom:        []string{"*"},
		},
	})
	if err != nil {
		t.Fatalf("create channel failed: %v", err)
	}
	created := rawCreated.(*contract.GatewayChannelResponse).Body.Data
	if created.ID == "" || created.AppID != "cli_123456" || !created.HasSecret {
		t.Fatalf("unexpected created channel: %+v", created)
	}

	// Update channel without resending AppSecret — stored secret must be preserved.
	rawUpdated, err := h(ctx, "gateway.channel.update", &contract.GatewayChannelUpdateRequest{
		ChannelID: created.ID,
		Body: contract.GatewayChannelWriteBody{
			Name:             "研发飞书机器人-v2",
			Platform:         "feishu",
			Enabled:          false,
			AppID:            "cli_123456",
			PermissionPolicy: "auto",
			GroupPolicy:      "all",
			AllowFrom:        []string{"ou_abc"},
		},
	})
	if err != nil {
		t.Fatalf("update channel failed: %v", err)
	}
	updated := rawUpdated.(*contract.GatewayChannelResponse).Body.Data
	if updated.Name != "研发飞书机器人-v2" || !updated.HasSecret || updated.PermissionPolicy != "auto" {
		t.Fatalf("unexpected updated channel: %+v", updated)
	}

	// Create a QQ Official channel and verify WebhookPath is populated.
	rawQQ, err := h(ctx, "gateway.channel.create", &contract.GatewayChannelCreateRequest{
		Body: contract.GatewayChannelWriteBody{
			Name:      "QQ官方测试",
			Platform:  "qqbot",
			Enabled:   false,
			AppID:     "102000123",
			AppSecret: "qq_secret_123456",
			Options:   map[string]any{"mode": "webhook", "sandbox": true},
		},
	})
	if err != nil {
		t.Fatalf("create qqbot channel failed: %v", err)
	}
	qq := rawQQ.(*contract.GatewayChannelResponse).Body.Data
	if qq.WebhookPath != "/api/gateway/webhook/qqbot/"+qq.ID {
		t.Fatalf("unexpected qqbot webhookPath: %q", qq.WebhookPath)
	}

	// List channels returns both.
	rawList, err := h(ctx, "gateway.channel.list", &contract.GatewayChannelListRequest{})
	if err != nil {
		t.Fatalf("list channels failed: %v", err)
	}
	list := rawList.(*contract.GatewayChannelListResponse).Body.Data
	if len(list) != 2 {
		t.Fatalf("expected 2 channels, got %d", len(list))
	}

	// Delete channel.
	if _, err := h(ctx, "gateway.channel.delete", &contract.GatewayChannelDeleteRequest{ChannelID: created.ID}); err != nil {
		t.Fatalf("delete channel failed: %v", err)
	}
}
