package contractimpl

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/core/permission"
	"auth/model"
)

func openPermissionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.SessionModel{}, &model.PermissionSavedModel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestCommandPrefixProducesMatchingWildcards(t *testing.T) {
	cases := []struct {
		command string
		want    string
	}{
		{"", "*"},
		{"ls", "ls *"},
		{"ls -la /tmp", "ls *"},
		{`echo "--- journal ---"`, "echo *"},
		{"grep ':53' /etc/hosts", "grep *"},
		{"journalctl -u pinecode -n 50", "journalctl *"},
		{"tail -n 20", "tail *"},
		{"which v2raya", "which *"},
		{"go test ./...", "go test *"},
		{"go tool cover -func=out", "go tool cover *"},
		{"git status -s", "git status *"},
		{"git remote add origin https://example.com/repo.git", "git remote add *"},
		{"docker compose up -d", "docker compose up *"},
		{"npm run build", "npm run build *"},
		{"systemctl status pinecode", "systemctl status *"},
		{"resolvectl status", "resolvectl status *"},
		{"sudo ls /root", "sudo ls *"},
		{"sudo systemctl status pinecode", "sudo systemctl status *"},
		{"CGO_ENABLED=0 go test ./api/...", "CGO_ENABLED=0 go test *"},
	}

	for _, tc := range cases {
		got := commandPrefix(tc.command)
		if got != tc.want {
			t.Errorf("commandPrefix(%q) = %q, want %q", tc.command, got, tc.want)
			continue
		}
		if tc.command != "" {
			policy := permission.NewPolicy(
				permission.Ruleset{{Action: "shell", Resource: "*", Effect: permission.Ask}},
				permission.Ruleset{{Action: "shell", Resource: got, Effect: permission.Allow}},
			)
			if effect := policy.Evaluate("shell", tc.command); effect != permission.Allow {
				t.Errorf("saved pattern %q failed to match original command %q (got %s)", got, tc.command, effect)
			}
		}
	}
}

func TestPermissionForToolDeduplicatesShellSavePatterns(t *testing.T) {
	raw := json.RawMessage(`{"command":"echo a && echo b | grep foo && ls -la"}`)
	action, resources, saves := permissionForTool("shell", raw, "/work")
	if action != "shell" {
		t.Fatalf("action = %q, want shell", action)
	}
	wantResources := []string{"echo a", "echo b", "grep foo", "ls -la"}
	if !reflect.DeepEqual(resources, wantResources) {
		t.Fatalf("resources = %v, want %v", resources, wantResources)
	}
	wantSaves := []string{"echo *", "grep *", "ls *"}
	if !reflect.DeepEqual(saves, wantSaves) {
		t.Fatalf("saves = %v, want %v", saves, wantSaves)
	}
}

func TestPermissionSetDefaultsAndModeOverrides(t *testing.T) {
	db := openPermissionTestDB(t)

	t.Setenv("PINECODE_PERMISSION_MODE", "")
	p := permissionSet(db, "prj_1")
	if got := p.Evaluate("shell", "ls -la"); got != permission.Allow {
		t.Fatalf("default shell = %s, want allow", got)
	}
	if got := p.Evaluate("edit", "main.go"); got != permission.Allow {
		t.Fatalf("default edit = %s, want allow", got)
	}
	if got := p.Evaluate("external_directory", "/etc/hosts"); got != permission.Ask {
		t.Fatalf("default external_directory = %s, want ask", got)
	}

	t.Setenv("PINECODE_PERMISSION_MODE", "ask")
	pAsk := permissionSet(db, "prj_1")
	if got := pAsk.Evaluate("shell", "ls -la"); got != permission.Ask {
		t.Fatalf("ask mode shell = %s, want ask", got)
	}
	if got := pAsk.Evaluate("edit", "main.go"); got != permission.Ask {
		t.Fatalf("ask mode edit = %s, want ask", got)
	}

	t.Setenv("PINECODE_PERMISSION_MODE", "accept_edits")
	pAccept := permissionSet(db, "prj_1")
	if got := pAccept.Evaluate("edit", "main.go"); got != permission.Allow {
		t.Fatalf("accept_edits edit = %s, want allow", got)
	}
	if got := pAccept.Evaluate("shell", "ls -la"); got != permission.Ask {
		t.Fatalf("accept_edits shell = %s, want ask", got)
	}
}

func TestSessionPermissionReplyAlwaysSavesBeforeUnblockingAndDeduplicates(t *testing.T) {
	db := openPermissionTestDB(t)
	if err := db.Create(&model.SessionModel{
		ID:        "ses_perm_1",
		ProjectID: "prj_perm_1",
		Directory: "/work",
	}).Error; err != nil {
		t.Fatalf("seed session: %v", err)
	}

	t.Setenv("PINECODE_PERMISSION_MODE", "ask")
	deps := Deps{DB: db}

	// Ask two concurrent shell requests with overlapping prefixes.
	req1ID := "per_test_1"
	req2ID := "per_test_2"
	done1 := make(chan permission.Decision, 1)
	done2 := make(chan permission.Decision, 1)

	_, res1, save1 := permissionForTool("shell", json.RawMessage(`{"command":"journalctl -u foo | grep err | tail -n 20"}`), "/work")
	_, res2, save2 := permissionForTool("shell", json.RawMessage(`{"command":"journalctl -n 5 | tail -n 5"}`), "/work")

	policy := permissionSet(db, "prj_perm_1")
	go func() {
		done1 <- permissions.Ask(context.Background(), permission.Request{
			ID:        req1ID,
			SessionID: "ses_perm_1",
			Action:    "shell",
			Resources: res1,
			Save:      save1,
		}, policy, false)
	}()
	go func() {
		done2 <- permissions.Ask(context.Background(), permission.Request{
			ID:        req2ID,
			SessionID: "ses_perm_1",
			Action:    "shell",
			Resources: res2,
			Save:      save2,
		}, policy, false)
	}()

	deadline := time.Now().Add(time.Second)
	for len(permissions.Pending("ses_perm_1")) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := len(permissions.Pending("ses_perm_1")); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}

	_, err := deps.sessionPermissionReply(&contract.SessionPermissionReplyRequest{
		SessionID: "ses_perm_1",
		RequestID: contract.PermissionID(req1ID),
		Body:      contract.SessionPermissionReplyRequestBody{Decision: "always"},
	})
	if err != nil {
		t.Fatalf("reply: %v", err)
	}

	// Both requests must resolve (req2 auto-resolved by newly saved patterns).
	select {
	case d1 := <-done1:
		if d1 != permission.Always {
			t.Fatalf("req1 decision = %s, want always", d1)
		}
	case <-time.After(time.Second):
		t.Fatal("req1 did not unblock")
	}
	select {
	case d2 := <-done2:
		if d2 != permission.Once {
			t.Fatalf("req2 decision = %s, want once", d2)
		}
	case <-time.After(time.Second):
		t.Fatal("req2 did not auto-resolve after matching always approval")
	}

	// Immediately after unblock, subsequent matching commands must evaluate Allow.
	updated := permissionSet(db, "prj_perm_1")
	if got := updated.EvaluateAll("shell", []string{"journalctl -f", "grep warn", "tail"}); got != permission.Allow {
		t.Fatalf("subsequent matching commands = %s, want allow", got)
	}
	if got := updated.Evaluate("shell", "git push origin main"); got != permission.Ask {
		t.Fatalf("unrelated command = %s, want ask", got)
	}

	// Saving the same patterns again must not create duplicate rows.
	if err := deps.savePermission(&permission.Request{
		SessionID: "ses_perm_1",
		Action:    "shell",
		Save:      []string{"journalctl *", "grep *", "tail *"},
	}); err != nil {
		t.Fatalf("repeat save: %v", err)
	}
	var count int64
	if err := db.Model(&model.PermissionSavedModel{}).Where("project_id = ?", "prj_perm_1").Count(&count).Error; err != nil {
		t.Fatalf("count saved: %v", err)
	}
	if count != 3 {
		t.Fatalf("saved row count = %d, want 3 (deduplicated)", count)
	}
}
