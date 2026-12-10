package contractimpl

import (
	"os"
	"path/filepath"
	"testing"

	"auth/model"
	"auth/service/session"
	"auth/utils"
)

func TestProviderDTORedactsAPIKey(t *testing.T) {
	row := model.ProviderModel{
		ID:     "prv_test",
		Name:   "openai",
		Type:   "openai",
		APIKey: "sk-super-secret-value",
	}
	dto := providerDTO(row)
	if dto.APIKey != nil && *dto.APIKey != "" {
		t.Fatalf("APIKey leaked in providerDTO: %q", *dto.APIKey)
	}
	if dto.HasAPIKey == nil || !*dto.HasAPIKey {
		t.Fatalf("HasAPIKey = %v, want true", dto.HasAPIKey)
	}

	empty := providerDTO(model.ProviderModel{ID: "prv_empty", Name: "empty", Type: "openai"})
	if empty.HasAPIKey != nil && *empty.HasAPIKey {
		t.Fatalf("empty HasAPIKey = true, want false/nil")
	}
}

func TestSessionValidateIDRejectsPathTraversal(t *testing.T) {
	bad := []string{"../evil", "a/b", `a\b`, "ses 1", ".", ".."}
	for _, id := range bad {
		if err := session.ValidateID(id); err == nil {
			t.Errorf("ValidateID(%q) = nil, want error", id)
		}
	}
	good := []string{"ses_abc123", "session-1_2", "AbC_09"}
	for _, id := range good {
		if err := session.ValidateID(id); err != nil {
			t.Errorf("ValidateID(%q) = %v, want nil", id, err)
		}
	}
}

func TestFileRootAllowsProjectOutsideWorkspaceRoot(t *testing.T) {
	serverDir := t.TempDir()
	defaultWS := filepath.Join(serverDir, "workspace")
	if err := os.MkdirAll(defaultWS, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(serverDir, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "data", "config.yaml"), []byte("workspaceRoot: "+defaultWS+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	otherProject := t.TempDir()

	oldCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(serverDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldCwd) })
	if _, err := utils.ReadConfig(); err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	t.Setenv("PINECODE_FILE_ROOT", "")

	d := Deps{Directory: defaultWS}
	root, err := d.fileRoot(otherProject)
	if err != nil {
		t.Fatalf("fileRoot(otherProject) = %v, want nil (WorkspaceRoot is default dir, not a jail)", err)
	}
	_ = root.Close()

	if root, err := d.fileRoot(filepath.Join(serverDir, "data")); err == nil {
		_ = root.Close()
		t.Fatalf("fileRoot(./data) succeeded, want error")
	}
}

func TestFileRootEnforcesEnvBoundary(t *testing.T) {
	allowed := t.TempDir()
	outside := t.TempDir()
	t.Setenv("PINECODE_FILE_ROOT", allowed)

	var d Deps
	root, err := d.fileRoot(allowed)
	if err != nil {
		t.Fatalf("fileRoot(allowed) = %v, want nil", err)
	}
	_ = root.Close()

	if root, err := d.fileRoot(outside); err == nil {
		_ = root.Close()
		t.Fatalf("fileRoot(outside) succeeded, want error")
	}
}

func TestEscapesDirectoryDetectsSymlinkEscape(t *testing.T) {
	workspace := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(workspace, "leak.txt")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if !escapesDirectory("leak.txt", workspace) {
		t.Fatalf("escapesDirectory(symlink->outside) = false, want true")
	}
	if escapesDirectory("normal.txt", workspace) {
		t.Fatalf("escapesDirectory(normal.txt) = true, want false")
	}
}
