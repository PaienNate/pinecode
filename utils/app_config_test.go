package utils

import (
	"os"
	"path/filepath"
	"testing"
)

func readTestConfig(t *testing.T, yamlContent string) *AppConfig {
	t.Helper()
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)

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

func TestReadConfigLoadsPlanModePrewalkHooksAndMCPSnakeCase(t *testing.T) {
	cfg := readTestConfig(t, `agent:
  plan_mode:
    enabled: true
    yolo: true
    autosave: true
    autosave_dir: ".custom/plans"
  prewalk:
    enabled: true
    from: "p/opus"
    into: "p/mini"
    auto: "escalate"
    auto_target: "@initial"
    escalate_timeout_ms: 1500
    threshold: 0.75
    judge_timeout: 9
    judge_url: "https://judge.example"
    judge_key: "secret-key"
    judge_model: "judge-v1"
  hooks:
    - event: "PreToolUse"
      command: "/bin/true"
      timeout_seconds: 25
  mcp:
    project_trust: "allow"
    idle_timeout_seconds: 42
`)
	if !cfg.Agent.PlanMode.Enabled || !cfg.Agent.PlanMode.Yolo || !cfg.Agent.PlanMode.Autosave || cfg.Agent.PlanMode.AutosaveDir != ".custom/plans" {
		t.Fatalf("plan_mode not loaded: %+v", cfg.Agent.PlanMode)
	}
	pw := cfg.Agent.Prewalk
	if !pw.Enabled || pw.AutoTarget != "@initial" || pw.EscalateTimeoutMs != 1500 ||
		pw.JudgeTimeout != 9 || pw.JudgeURL != "https://judge.example" ||
		pw.JudgeKey != "secret-key" || pw.JudgeModel != "judge-v1" {
		t.Fatalf("prewalk snake_case fields dropped: %+v", pw)
	}
	if len(cfg.Agent.Hooks) != 1 || cfg.Agent.Hooks[0].TimeoutSeconds != 25 {
		t.Fatalf("hook timeout_seconds dropped: %+v", cfg.Agent.Hooks)
	}
	if cfg.Agent.MCP.ProjectTrust != "allow" || cfg.Agent.MCP.IdleTimeoutSeconds == nil || *cfg.Agent.MCP.IdleTimeoutSeconds != 42 {
		t.Fatalf("mcp snake_case fields dropped: %+v", cfg.Agent.MCP)
	}
}
