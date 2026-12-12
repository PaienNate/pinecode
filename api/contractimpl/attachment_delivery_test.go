package contractimpl

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"auth/api/contract"
	"auth/internal/core/piagent"
	"auth/internal/host/agentconfig"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
)

func TestAttachmentModelInput(t *testing.T) {
	for _, tc := range []struct {
		id             string
		declared, want bool
	}{{"private-model", true, true}, {"unknown", false, false}, {"gpt-4o", false, true}} {
		info := modelDTO(model.ProviderModel{}, provider.Model{ID: tc.id}, agentconfig.ModelSettings{Multimodal: tc.declared})
		if got := slices.Contains(info.Capabilities.Input, "image"); got != tc.want {
			t.Errorf("%s: inputs %v", tc.id, info.Capabilities.Input)
		}
	}
}
func TestAttachmentFileSelection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "example.txt")
	if err := os.WriteFile(path, []byte("before\r\n中间\r\nafter\n"), 0600); err != nil {
		t.Fatal(err)
	}
	base := (&url.URL{Scheme: "file", Path: path}).String()
	d := Deps{Directory: dir}
	for _, tc := range []struct{ query, want string }{
		{"start=1&end=1", "before"},
		{"start=2&end=2", "中间"},
		{"start=2&end=3", "中间\nafter"},
	} {
		file, err := d.prepareFile(dir, contract.PromptInputFileAttachment{URI: base + "?" + tc.query})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.StdEncoding.DecodeString(string(file.Data))
		if err != nil || string(raw) != tc.want {
			t.Fatalf("%s selected %q, want %q: %v", tc.query, raw, tc.want, err)
		}
	}
	for _, q := range []string{"start=2", "start=0&end=1", "start=3&end=2", "start=1&end=4", "start=1&start=2&end=3"} {
		if _, err := d.prepareFile(dir, contract.PromptInputFileAttachment{URI: base + "?" + q}); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
}

func TestAttachmentRejectsBinaryDisguisedAsText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "example.txt")
	if err := os.WriteFile(path, []byte("%PDF-1.4\nASCII\n%%EOF"), 0600); err != nil {
		t.Fatal(err)
	}
	d := Deps{Directory: dir}
	for _, uri := range []string{
		"data:text/plain,%25PDF-1.4%0A%25%25EOF",
		"data:application/pdf,ASCII",
		"data:text/plain,text%00binary",
		(&url.URL{Scheme: "file", Path: path, RawQuery: "start=2&end=2"}).String(),
	} {
		if _, err := d.prepareFile(dir, contract.PromptInputFileAttachment{URI: uri}); err == nil {
			t.Errorf("accepted non-text attachment %q", uri)
		}
	}
}

func TestCommandAttachmentKeepsTemplateArgumentsSeparate(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.SessionInboxModel{}); err != nil {
		t.Fatal(err)
	}
	row, err := session.Get(db, "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	commandDir := filepath.Join(row.Directory, ".pinecode", "command")
	if err := os.MkdirAll(commandDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(commandDir, "attachment-fixture.md"), []byte("<$ARGUMENTS> <$ARGUMENTS>"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(row.Directory, "example.txt")
	if err := os.WriteFile(path, []byte("before\r\n选择\r\nafter\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runs := newRunRegistry()
	// An existing worker leaves this admission in the inbox for inspection.
	runs.workers[row.ID] = false
	d := Deps{DB: db, Runs: runs, Directory: row.Directory}
	_, err = d.sessionCommand(context.Background(), &contract.SessionCommandRequest{
		SessionID: contract.SessionID(row.ID),
		Body: contract.SessionCommandRequestBody{
			Name:                 "attachment-fixture",
			Text:                 "argument",
			AttachmentReferences: []string{"Attached file: `example.txt`"},
			Files: []contract.PromptInputFileAttachment{{
				URI: (&url.URL{Scheme: "file", Path: path, RawQuery: "start=2&end=2"}).String(),
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := inboxPending(db, row.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("pending: %v, err: %v", items, err)
	}
	payload := inboxInfoOf(items[0]).Value.(contract.SessionInboxUser).Payload
	if want := "<argument> <argument>\n\nAttached file: `example.txt`"; payload.Text != want {
		t.Fatalf("prompt = %q, want %q", payload.Text, want)
	}
	if len(payload.Files) != 1 {
		t.Fatalf("files = %v", payload.Files)
	}
	data, err := base64.StdEncoding.DecodeString(string(payload.Files[0].Data))
	if err != nil || string(data) != "选择" {
		t.Fatalf("file selection = %q: %v", data, err)
	}
}

func TestAttachmentBytesReachProviderOnlyOnTheirBranch(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.ProviderModel{}, &model.SessionInboxModel{}); err != nil {
		t.Fatal(err)
	}
	// Random pixels cannot compress away the size boundary this test covers.
	pic := image.NewNRGBA(image.Rect(0, 0, 640, 640))
	rand.New(rand.NewSource(73)).Read(pic.Pix)
	var b bytes.Buffer
	if err := png.Encode(&b, pic); err != nil {
		t.Fatal(err)
	}
	if b.Len() < 1<<20 {
		t.Fatal("fixture below JSON limit")
	}
	bodies := make(chan []byte, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		bodies <- raw
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", DefaultModel: "gpt-4o", BaseURL: srv.URL + "/v1", APIKey: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	row, err := session.Get(db, "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{DB: db, Runs: newRunRegistry(), Directory: row.Directory}
	call := New(d)
	base, err := privateUploads()
	if err != nil {
		t.Fatal(err)
	}
	// The write path must stay under the uploads root, so t.TempDir() cannot
	// stand in for this fixture directory.
	target, err := os.MkdirTemp(base, "fixture-") //nolint:usetesting // must live under the uploads root
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(target) }()
	path := filepath.Join(target, "测试.png")
	v, err := d.fileWrite(&contract.ExperimentalFsWriteRequest{Path: path, LocationDirectory: row.Directory, RawBody: b.Bytes()})
	if err != nil || v == nil {
		t.Fatal(err)
	}
	appendMessage(t, db, "msg_root", piagent.UserMessage{Content: piagent.UserText("shared")})
	resume := false
	imageID := contract.SessionMessageID("msg_image")
	ctx := context.Background()
	_, err = call(ctx, "session.prompt", &contract.SessionPromptRequest{SessionID: "ses_test", Body: contract.SessionPromptRequestBody{ID: &imageID, Resume: &resume, Text: "describe", Files: []contract.PromptInputFileAttachment{{URI: (&url.URL{Scheme: "file", Path: path}).String()}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.claimPrompts(db, "ses_test", "input"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		_, err := call(ctx, "session.generate", &contract.SessionGenerateRequest{SessionID: "ses_test", Body: contract.SessionGenerateRequestBody{Prompt: "what do you see?"}})
		if err != nil {
			t.Fatal(err)
		}
		var req struct {
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.Unmarshal(<-bodies, &req); err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, msg := range req.Messages {
			if !bytes.HasPrefix(msg.Content, []byte("[")) {
				continue
			}
			var parts []struct {
				Type     string
				ImageURL struct{ URL string } `json:"image_url"`
			}
			if err := json.Unmarshal(msg.Content, &parts); err != nil {
				t.Fatal(err)
			}
			for _, p := range parts {
				if p.Type != "image_url" {
					continue
				}
				found++
				raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(p.ImageURL.URL, "data:image/png;base64,"))
				if err != nil || !bytes.Equal(raw, b.Bytes()) {
					t.Fatalf("provider image mismatch: %d bytes, %v", len(raw), err)
				}
			}
		}
		if (found == 1) != want || found > 1 {
			t.Fatalf("image parts %d, expected image %v", found, want)
		}
	}
	check(true)
	if err := session.Append(db, "ses_test", session.Entry{ID: "msg_other", ParentID: "msg_root", Type: "message", Data: map[string]string{"role": "user", "content": "other"}}); err != nil {
		t.Fatal(err)
	}
	check(false)
	_, err = call(ctx, "session.tree.select", &contract.SessionTreeSelectRequest{SessionID: "ses_test", Body: contract.SessionTreeSelectBody{EntryID: "msg_image", ExpectedLeaf: "msg_other"}})
	if err != nil {
		t.Fatal(err)
	}
	check(true)
}
