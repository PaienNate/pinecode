package attachment

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/model"
	"auth/utils"
)

func TestAttachmentOwnership(t *testing.T) {
	root := t.TempDir()
	config := &utils.AppConfig{
		DSN:         filepath.Join(root, "auth.db"),
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := model.DBInit(config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)

	uploadDir := filepath.Join(root, "upload")
	if err := InitFileSystem(&FSConfig{TempDir: filepath.Join(root, "temp"), UploadDir: uploadDir}); err != nil {
		t.Fatal(err)
	}

	hash := strings.Repeat("a", 64)
	first := &model.Attachment{ID: "attachment-1", UserID: "user-1", Hash: hash, Size: 4, ParentID: "parent-1"}
	second := &model.Attachment{ID: "attachment-2", UserID: "user-2", Hash: hash, Size: 4, ParentID: "parent-1"}
	if err := model.AttachmentCreate(first); err != nil {
		t.Fatal(err)
	}
	if err := model.AttachmentCreate(second); err != nil {
		t.Fatal(err)
	}

	items, err := ListByParentIDEx("user-1", "", "parent-1", "", "")
	if err != nil || len(items) != 1 || items[0].ID != first.ID {
		t.Fatalf("owned list = %#v, err=%v", items, err)
	}

	if err := SetNote("user-1", []string{first.ID, second.ID}, "owned"); err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().First(second, "id = ?", second.ID).Error; err != nil {
		t.Fatal(err)
	}
	if second.Note != "" {
		t.Fatal("another user's attachment was updated")
	}

	storedName := first.GetRealFilename()
	if err := os.WriteFile(filepath.Join(uploadDir, storedName), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, _, err := GetFileReader("user-1", storedName)
	if err != nil {
		t.Fatal(err)
	}
	if closer, ok := reader.(io.Closer); ok {
		defer closer.Close()
	}
	if _, _, err := GetFileReader("user-3", storedName); err == nil {
		t.Fatal("another user read the attachment file")
	}

	affected, err := DeleteByIDs("user-1", []string{first.ID, second.ID})
	if err != nil || affected != 1 {
		t.Fatalf("delete affected=%d err=%v", affected, err)
	}
	if err := model.GetDB().First(&model.Attachment{}, "id = ?", second.ID).Error; err != nil {
		t.Fatalf("another user's attachment was deleted: %v", err)
	}
}
