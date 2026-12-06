package utils

import (
	"os"
	"path/filepath"
	"testing"
)

func readTestConfig(t *testing.T, yamlContent string) *AppConfig {
	t.Helper()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	if err := os.MkdirAll(filepath.Join(tmpDir, "data"), 0755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "data", "config.yaml"), []byte(yamlContent), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := ReadConfig()
	if err != nil {
		t.Fatalf("ReadConfig failed: %v", err)
	}
	return cfg
}

func TestReadConfigLegacyEmailCompatible(t *testing.T) {
	cfg := readTestConfig(t, `email:
  enabled: true
  smtpHost: "smtpdm.aliyun.com"
  smtpPort: 80
  smtpUsername: "noreply@example.com"
  smtpPassword: "secret"
  fromAddress: "noreply@example.com"
`)
	if !cfg.Email.Enabled || cfg.Email.SMTPHost != "smtpdm.aliyun.com" || cfg.Email.SMTPPort != 80 {
		t.Fatalf("unexpected legacy email config: %+v", cfg.Email)
	}
	if cfg.Email.SMTPTLSMode != "auto" || cfg.Email.SMTPTimeout != 15 || len(cfg.Email.SMTPBackups) != 0 {
		t.Fatalf("unexpected defaults for legacy email config: mode=%q timeout=%d backups=%d",
			cfg.Email.SMTPTLSMode, cfg.Email.SMTPTimeout, len(cfg.Email.SMTPBackups))
	}
}

func TestReadConfigEmailSMTPBackups(t *testing.T) {
	cfg := readTestConfig(t, `email:
  enabled: true
  smtpHost: "smtpdm.aliyun.com"
  smtpPort: 80
  smtpTlsMode: "starttls"
  smtpTimeout: 20
  smtpUsername: "noreply@example.com"
  smtpPassword: "secret"
  fromAddress: "noreply@example.com"
  smtpBackups:
    - name: "aliyun-465"
      smtpPort: 465
    - name: "backup-provider"
      smtpHost: "smtp.backup.example"
      smtpPort: 587
      smtpTlsMode: "starttls"
      smtpTimeout: 10
      smtpUsername: "b@backup.example"
      smtpPassword: "b-secret"
      fromAddress: "b@backup.example"
`)
	if cfg.Email.SMTPTLSMode != "starttls" || cfg.Email.SMTPTimeout != 20 {
		t.Fatalf("unexpected primary smtp fields: mode=%q timeout=%d", cfg.Email.SMTPTLSMode, cfg.Email.SMTPTimeout)
	}
	if len(cfg.Email.SMTPBackups) != 2 {
		t.Fatalf("expected 2 smtpBackups, got %d", len(cfg.Email.SMTPBackups))
	}
	if cfg.Email.SMTPBackups[0].Name != "aliyun-465" || cfg.Email.SMTPBackups[0].SMTPPort != 465 {
		t.Fatalf("unexpected backup[0]: %+v", cfg.Email.SMTPBackups[0])
	}
	if cfg.Email.SMTPBackups[1].SMTPHost != "smtp.backup.example" || cfg.Email.SMTPBackups[1].SMTPPassword != "b-secret" || cfg.Email.SMTPBackups[1].SMTPTimeout != 10 {
		t.Fatalf("unexpected backup[1]: %+v", cfg.Email.SMTPBackups[1])
	}
}

func TestReloadRuntimeConfigPreservesStartupSettings(t *testing.T) {
	initial := readTestConfig(t, "dsn: ./initial.db\nserveAt: ':4007'\nagent:\n  shell:\n    command: /bin/old\n")
	if err := os.WriteFile("data/config.yaml", []byte("dsn: ./different.db\nserveAt: ':9000'\nagent:\n  shell:\n    command: /bin/new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ReloadRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	active := Current()
	if active.DSN != initial.DSN || active.ServeAt != initial.ServeAt || active.Agent.Shell.Command != "/bin/new" {
		t.Fatal("reload changed startup settings or missed agent settings")
	}
	if err := os.WriteFile("data/config.yaml", []byte("agent: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ReloadRuntimeConfig(); err == nil {
		t.Fatal("malformed configuration accepted")
	}
	if Current().Agent.Shell.Command != "/bin/new" {
		t.Fatal("failed reload disturbed active settings")
	}
}
