package contractimpl

import (
	"auth/api/contract"
	"auth/internal/statistics"
	"auth/model"
	"auth/service/session"
	"context"
	"encoding/json"
	"errors"
	"github.com/danielgtaylor/huma/v2"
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
	for i := 0; i < 2; i++ {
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
		io.WriteString(w, `data: {"id":"demo","object":"chat.completion.chunk","model":"fixture","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}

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
	for i := 0; i < 4; i++ {
		go func() { _, e := d(context.Background(), "session.prompt", req); done <- e }()
	}
	for i := 0; i < 4; i++ {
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
	uri := (&url.URL{Scheme: "file", Path: path}).String()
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
