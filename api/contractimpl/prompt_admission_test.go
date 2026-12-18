package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/llm/statistics"
	"auth/model"
	"auth/service/session"
)

func TestDeferredAdmissionRetainsPayloadAndCancels(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.SessionInboxModel{}); err != nil {
		t.Fatal(err)
	}
	call := New(Deps{DB: db})
	resume := false
	id := contract.SessionMessageID("msg_deferred")
	req := &contract.SessionPromptRequest{SessionID: "ses_test", Body: contract.SessionPromptRequestBody{ID: &id, Text: "see attachment", Resume: &resume, Metadata: map[string]any{"source": "test"}, Files: []contract.PromptInputFileAttachment{{URI: "data:text/plain;base64,aGVsbG8="}}}}
	for range 2 {
		v, err := call(context.Background(), "session.prompt", req)
		if err != nil {
			t.Fatal(err)
		}
		p := v.(*contract.SessionPromptResponse).Body.Data.Payload
		if len(p.Files) != 1 || p.Files[0].Data != "aGVsbG8=" || p.Metadata["source"].Value != "test" {
			t.Fatalf("payload: %+v", p)
		}
	}
	items, err := inboxPending(db, "ses_test")
	if err != nil || len(items) != 1 {
		t.Fatalf("pending=%v err=%v", items, err)
	}
	_, err = call(context.Background(), "session.inbox.cancel", &contract.SessionInboxCancelRequest{SessionID: "ses_test", InboxID: id})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := session.ListEntries(db, "ses_test", "asc", 0)
	if err != nil || len(rows) != 0 {
		raw, _ := json.Marshal(rows)
		t.Fatalf("cancelled input reached transcript: %s, %v", raw, err)
	}
}

func TestAdmissionDoesNotWaitForModelOrOwnExecutionContext(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.Model(&model.SessionModel{}).Where("id = ?", "ses_test").Update("title", "已有标题").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SessionInboxModel{}, &model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	reached := make(chan string, 1)
	release := make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if calls.Add(1) == 1 {
			reached <- string(b)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"demo","object":"chat.completion.chunk","model":"fixture","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}

data: {"id":"demo","object":"chat.completion.chunk","model":"fixture","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`)
	}))
	defer srv.Close()
	defer close(release)
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := contract.SubscribeEvents()
	defer unsubscribe()
	r := newRunRegistry()
	stats := statistics.New(t.TempDir())
	d := New(Deps{Runs: r, DB: db, Statistics: stats})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := r.acquire(ctx, "ses_test"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	id := contract.SessionMessageID("msg_retry")
	req := &contract.SessionPromptRequest{SessionID: "ses_test", Body: contract.SessionPromptRequestBody{ID: &id, Text: "receipt first"}}
	go func() {
		_, err := d(ctx, "session.prompt", req)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		r.release("ses_test")
		t.Fatal("HTTP waited on execution gate")
	}
	cancel()
	r.release("ses_test")
	select {
	case body := <-reached:
		if !strings.Contains(body, "receipt first") {
			t.Fatal("lost prompt")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("detached execution did not reach model")
	}
	for range 4 {
		go func() { _, e := d(context.Background(), "session.prompt", req); done <- e }()
	}
	for range 4 {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
	conflict := *req
	conflict.Body.Text = "changed"
	_, e := d(context.Background(), "session.prompt", &conflict)
	var status huma.StatusError
	if !errors.As(e, &status) || status.GetStatus() != 409 {
		t.Fatalf("different content: %v", e)
	}
	release <- struct{}{}
	limit := time.Now().Add(5 * time.Second)
	for {
		r.mu.Lock()
		_, running := r.workers["ses_test"]
		r.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("execution did not settle")
		}
		time.Sleep(time.Millisecond * 10)
	}
	result, err := d(context.Background(), "statistics.report", &contract.StatisticsReportRequest{Provider: "mock"})
	if err != nil {
		t.Fatal(err)
	}
	report := result.(*contract.StatisticsReportResponse).Body
	if report.Totals.Calls != 1 || report.Totals.Requests != 1 || len(report.Models) != 1 || report.Models[0].Name != "fixture" {
		t.Fatalf("recorded model call missing from report: %+v", report)
	}
	if _, err := d(context.Background(), "statistics.report", &contract.StatisticsReportRequest{From: "invalid"}); err == nil {
		t.Fatal("invalid usage date accepted")
	}
	noResume := false
	retry := *req
	retry.Body.Resume = &noResume
	if _, err := d(context.Background(), "session.prompt", &retry); err != nil {
		t.Fatal(err)
	}
	pending, err := inboxPending(db, "ses_test")
	if err != nil || len(pending) != 0 || calls.Load() != 1 {
		t.Fatalf("pending=%v err=%v provider calls=%d", pending, err, calls.Load())
	}
	entries, err := session.ListEntries(db, "ses_test", "asc", 0)
	var matches int
	for _, entry := range entries {
		if entry.ID == string(id) {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("got %d rows for %s", matches, id)
	}
	if err != nil || len(entries) < 3 || entries[len(entries)-1].Type != "idle" || !strings.Contains(entries[len(entries)-1].Data, "succeeded") {
		t.Fatalf("transcript=%v err=%v", entries, err)
	}
	var live string
	for len(events) > 0 {
		event := <-events
		if event["type"] == "session.execution.succeeded" {
			live = "msg_" + strings.TrimPrefix(event["id"].(string), "evt_")
		}
	}
	if live != entries[len(entries)-1].ID {
		t.Fatalf("idle id: live=%s persisted=%s", live, entries[len(entries)-1].ID)
	}
}
func TestRemoveSessionPersistsAndPublishes(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.SessionInboxModel{}); err != nil {
		t.Fatal(err)
	}
	d := New(Deps{DB: db})
	events, stop := contract.SubscribeEvents()
	defer stop()
	_, err := d(context.Background(), "session.remove", &contract.SessionRemoveRequest{SessionID: "ses_test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Get(db, "ses_test"); err == nil {
		t.Fatal("session still exists")
	}
	select {
	case e := <-events:
		if e["type"] != "session.deleted" {
			t.Fatal(e)
		}
	default:
		t.Fatal("missing deletion event")
	}
}

func fileURIForPath(path string) string {
	slashed := filepath.ToSlash(path)
	if len(slashed) >= 2 && isWindowsDrive(slashed[:2]) {
		slashed = "/" + slashed
	}
	return "file://" + (&url.URL{Path: slashed}).EscapedPath()
}

func TestLocalFileURIPathForOS(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		rawURI  string
		goos    string
		want    string
		wantErr bool
	}{
		{
			name:   "windows rfc8089 uploaded image",
			rawURI: "file:///C:/Users/alice/AppData/Local/Temp/pinecode-uploads-123/uploads/id-1/pic.png",
			goos:   "windows",
			want:   `C:\Users\alice\AppData\Local\Temp\pinecode-uploads-123\uploads\id-1\pic.png`,
		},
		{
			name:   "windows lowercase drive with query",
			rawURI: "file:///d:/repo/src/app.ts?start=1&end=5",
			goos:   "windows",
			want:   `d:\repo\src\app.ts`,
		},
		{
			name:   "windows unicode and encoded special chars",
			rawURI: "file:///C:/Users/alice/My%20Pictures/%E6%B5%8B%E8%AF%95%20%231%25.png",
			goos:   "windows",
			want:   `C:\Users\alice\My Pictures\测试 #1%.png`,
		},
		{
			name:   "windows localhost authority",
			rawURI: "file://localhost/C:/repo/img.png",
			goos:   "windows",
			want:   `C:\repo\img.png`,
		},
		{
			name:   "windows uppercase localhost authority",
			rawURI: "file://LOCALHOST/C:/repo/img.png",
			goos:   "windows",
			want:   `C:\repo\img.png`,
		},
		{
			name:   "windows percent encoded drive colon",
			rawURI: "file:///C%3A/repo/img.png",
			goos:   "windows",
			want:   `C:\repo\img.png`,
		},
		{
			name:   "windows two-slash drive uri",
			rawURI: "file://C:/repo/img.png",
			goos:   "windows",
			want:   `C:\repo\img.png`,
		},
		{
			name:   "windows drive-relative path stays unstripped",
			rawURI: "file:///C:relative.png",
			goos:   "windows",
			want:   `\C:relative.png`,
		},
		{
			name:    "windows rejects remote host",
			rawURI:  "file://evil.example/C:/repo/img.png",
			goos:    "windows",
			wantErr: true,
		},
		{
			name:    "windows rejects unc share host",
			rawURI:  "file://fileserver/share/img.png",
			goos:    "windows",
			wantErr: true,
		},
		{
			name:   "unix uploaded image",
			rawURI: "file:///tmp/pinecode-uploads-123/uploads/id-1/pic.png",
			goos:   "linux",
			want:   "/tmp/pinecode-uploads-123/uploads/id-1/pic.png",
		},
		{
			name:   "unix localhost authority",
			rawURI: "file://localhost/tmp/pic.png",
			goos:   "linux",
			want:   "/tmp/pic.png",
		},
		{
			name:   "unix preserves literal drive-like segment",
			rawURI: "file:///C:/repo/img.png",
			goos:   "linux",
			want:   "/C:/repo/img.png",
		},
		{
			name:    "unix rejects drive host",
			rawURI:  "file://C:/repo/img.png",
			goos:    "linux",
			wantErr: true,
		},
		{
			name:    "unix rejects remote host",
			rawURI:  "file://evil.example/etc/passwd",
			goos:    "linux",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			u, err := url.Parse(tc.rawURI)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", tc.rawURI, err)
			}
			got, err := localFileURIPathForOS(u, tc.goos)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("localFileURIPathForOS(%q, %q) = %q, want error", tc.rawURI, tc.goos, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("localFileURIPathForOS(%q, %q) unexpected error: %v", tc.rawURI, tc.goos, err)
			}
			if got != tc.want {
				t.Fatalf("localFileURIPathForOS(%q, %q) = %q, want %q", tc.rawURI, tc.goos, got, tc.want)
			}
		})
	}
}

func TestChatAttachmentUploadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	deps := Deps{Directory: dir}
	call := New(deps)
	ctx := context.Background()
	info, err := call(ctx, "server.info", nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(info.(*contract.ServerInfoResponse).Body.Paths.Tmp, "uploads", filepath.Base(dir), "message.txt")
	t.Cleanup(func() {
		if err := os.RemoveAll(filepath.Dir(path)); err != nil {
			t.Error(err)
		}
	})
	if _, err := call(ctx, "experimental.fs.write", &contract.ExperimentalFsWriteRequest{LocationDirectory: dir, Path: path, RawBody: []byte("attachment bytes")}); err != nil {
		t.Fatal(err)
	}
	uri := fileURIForPath(path)
	attachment, err := deps.prepareFile(dir, contract.PromptInputFileAttachment{URI: uri})
	if err != nil {
		t.Fatal(err)
	}
	source, ok := attachment.Source.(map[string]string)
	if !ok || attachment.Data != "YXR0YWNobWVudCBieXRlcw==" || attachment.Mime != "text/plain" || source["type"] != "inline" {
		t.Fatalf("attachment = %+v", attachment)
	}
	if _, hasURI := source["uri"]; hasURI {
		t.Fatal("inline attachment exposes the server's private upload path")
	}
	if _, err := os.Stat(filepath.Join(dir, "message.txt")); !os.IsNotExist(err) {
		t.Fatalf("attachment was not isolated from the workspace: %v", err)
	}
	t.Log("legacy attachment upload → private temporary path → prompt attachment with original bytes and MIME")
}
