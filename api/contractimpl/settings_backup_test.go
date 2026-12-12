package contractimpl_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/internal/security/egress"
	"auth/utils"
)

func TestConfigBackupExportDryRunAndSelectiveImport(t *testing.T) {
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)
	if err := os.MkdirAll(filepath.Join(tmpDir, "data"), 0o750); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	prevCfg := utils.Current()
	t.Cleanup(func() {
		_ = utils.WriteConfig(prevCfg)
	})

	cfg := prevCfg
	cfg.Egress = egress.Config{
		Enabled:       false,
		DefaultPolicy: "allow",
		Credentials: []egress.CredentialRule{
			{Name: "GH", EnvName: "GH_TOKEN", Secret: "ghp_super_secret_token_value", AllowedHosts: []string{"api.github.com"}},
		},
	}
	if err := utils.WriteConfig(cfg); err != nil {
		t.Fatalf("write seed config: %v", err)
	}

	call := contractimpl.New(contractimpl.Deps{})
	rawExp, err := call(context.Background(), "config.backup.export", &contract.ConfigBackupExportRequest{})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	bundle := rawExp.(*contract.ConfigBackupExportResponse).Body
	if bundle.Version != 1 || len(bundle.Sections) < 2 {
		t.Fatalf("unexpected backup bundle: %+v", bundle)
	}
	// Secrets must never appear in exported egress map.
	if creds, ok := bundle.Egress["credentials"]; ok && creds != nil {
		t.Fatalf("expected exported egress credentials to be omitted, got %v", creds)
	}

	// Dry-run preview must not mutate live config.
	bundle.Egress["defaultPolicy"] = "deny"
	rawDry, err := call(context.Background(), "config.backup.import", &contract.ConfigBackupImportRequest{
		Body: contract.ConfigBackupImportRequestBody{
			DryRun:   true,
			Sections: []string{"egress"},
			Bundle:   bundle,
		},
	})
	if err != nil {
		t.Fatalf("dry-run import: %v", err)
	}
	dryRes := rawDry.(*contract.ConfigBackupImportResponse).Body
	if dryRes.Applied || len(dryRes.PlannedSections) != 1 || dryRes.PlannedSections[0] != "egress" {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}
	if utils.Current().Egress.DefaultPolicy != "allow" {
		t.Fatalf("dry-run unexpectedly mutated live config")
	}

	// Selective import updates defaultPolicy while preserving existing secret!
	rawApply, err := call(context.Background(), "config.backup.import", &contract.ConfigBackupImportRequest{
		Body: contract.ConfigBackupImportRequestBody{
			DryRun:   false,
			Sections: []string{"egress"},
			Bundle:   bundle,
		},
	})
	if err != nil {
		t.Fatalf("selective import: %v", err)
	}
	applyRes := rawApply.(*contract.ConfigBackupImportResponse).Body
	if !applyRes.Applied || len(applyRes.AppliedSections) != 1 {
		t.Fatalf("unexpected apply result: %+v", applyRes)
	}
	after := utils.Current()
	if after.Egress.DefaultPolicy != "deny" {
		t.Fatalf("expected defaultPolicy=deny after import, got %q", after.Egress.DefaultPolicy)
	}
	if len(after.Egress.Credentials) != 1 || after.Egress.Credentials[0].Secret != "ghp_super_secret_token_value" {
		t.Fatalf("expected existing credential secret preserved during import")
	}
}
