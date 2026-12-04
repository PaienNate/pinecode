package audit

import (
	"path/filepath"
	"testing"

	"auth/model"
	"auth/utils"
)

func TestAuditLogFailurePersistsFalse(t *testing.T) {
	config := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "audit.db"),
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := model.DBInit(config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)

	LogFailure("", "alice", ActionUserSigninFailed, "user", "", "203.0.113.10", "test-agent", "invalid credentials", nil)
	LogSuccess("u1", "alice", ActionUserSignin, "user", "u1", "203.0.113.10", "test-agent", nil)

	wantFalse := false
	res, err := Query(QueryParams{Success: &wantFalse, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || len(res.Items) != 1 {
		t.Fatalf("failure query total=%d len=%d, want 1", res.Total, len(res.Items))
	}
	if res.Items[0].Success {
		t.Fatal("failed audit log was stored with success=true")
	}
	if res.Items[0].Action != ActionUserSigninFailed || res.Items[0].IP != "203.0.113.10" {
		t.Fatalf("unexpected audit item: %+v", res.Items[0])
	}
}
