package contractimpl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/model"
)

func TestSessionTitleRegenerationUsesModel(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	custom := "PineCode 验收：只输出会话标题。"
	call := New(Deps{DB: db})
	if _, err := call(context.Background(), "config.prompts.save", &contract.ConfigPromptsSaveRequest{Key: "title", Body: contract.ConfigPromptsSaveRequestBody{Source: &custom}}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Tools    []any
			Model    string
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		if len(p.Tools) != 0 || p.Model != "fixture" || len(p.Messages) != 2 || p.Messages[0].Content != custom || p.Messages[1].Content != "诊断编译失败" {
			t.Errorf("unexpected request: %+v", p)
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"编译失败诊断"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	appendMessage(t, db, "msg_seed", piagent.UserMessage{Content: piagent.UserText("诊断编译失败")})
	events, unsubscribe := contract.SubscribeEvents()
	defer unsubscribe()
	empty := ""
	req := &contract.SessionUpdateRequest{SessionID: "ses_test", Body: contract.SessionUpdateRequestBody{Title: &empty}}
	if _, err := New(Deps{DB: db})(context.Background(), "session.update", req); err != nil {
		t.Fatal(err)
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", "ses_test").Error; err != nil {
		t.Fatal(err)
	}
	if row.Title != "编译失败诊断" || calls.Load() != 1 {
		t.Fatalf("title=%q calls=%d", row.Title, calls.Load())
	}
	var renamedTitle string
	for found := false; !found; {
		select {
		case evt := <-events:
			if evt["type"] != "session.renamed" {
				continue
			}
			raw, err := json.Marshal(evt["data"])
			if err != nil {
				t.Fatal(err)
			}
			var payload struct {
				SessionID string `json:"sessionID"`
				Title     string `json:"title"`
			}
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("session.renamed data did not decode as string title: %s (%v)", string(raw), err)
			}
			renamedTitle = payload.Title
			found = true
		case <-time.After(time.Second):
			t.Fatal("missing session.renamed event")
		}
	}
	if renamedTitle != "编译失败诊断" {
		t.Fatalf("renamed event title=%q, want %q", renamedTitle, "编译失败诊断")
	}
}

func TestSessionTitleAutomaticClaimPreservesRename(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"模型标题"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", "ses_test").Error; err != nil {
		t.Fatal(err)
	}
	done := startSessionTitle(db, row, "描述")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no title request")
	}
	if another := startSessionTitle(db, row, "重复"); another != nil {
		t.Fatal("duplicate scheduled")
	}
	if err := db.Model(&row).Update("title", "人工标题").Error; err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("title did not settle")
	}
	if err := db.First(&row, "id = ?", "ses_test").Error; err != nil || row.Title != "人工标题" {
		t.Fatal(row.Title, err)
	}
}

func TestSessionTitleUsesOnlyComposerText(t *testing.T) {
	for _, text := range []string{"概括这个问题", ""} {
		m := piagent.UserMessage{Content: piagent.UserBlocks{piagent.TextContent{Text: text}, piagent.TextContent{Text: "附件或技能正文，不应发送给标题供应商"}}}
		if got := titleText(m); got != text {
			t.Errorf("title input %q, want %q", got, text)
		}
	}
}

func TestSessionRenameUsesModel(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Tools    []any
			Model    string
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		if len(p.Tools) != 0 || p.Model != "fixture" || len(p.Messages) != 2 || p.Messages[1].Content != "诊断编译失败" {
			t.Errorf("unexpected request: %+v", p)
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"编译失败诊断"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	appendMessage(t, db, "msg_seed", piagent.UserMessage{Content: piagent.UserText("诊断编译失败")})
	events, unsubscribe := contract.SubscribeEvents()
	defer unsubscribe()
	empty := ""
	req := &contract.SessionUpdateRequest{SessionID: "ses_test", Body: contract.SessionUpdateRequestBody{Title: &empty}}
	if _, err := New(Deps{DB: db})(context.Background(), "session.update", req); err != nil {
		t.Fatal(err)
	}
	var row model.SessionModel
	if err := db.First(&row, "id = ?", "ses_test").Error; err != nil {
		t.Fatal(err)
	}
	if row.Title != "编译失败诊断" || calls.Load() != 1 {
		t.Fatalf("title=%q calls=%d", row.Title, calls.Load())
	}
	var renamedTitle string
	for found := false; !found; {
		select {
		case evt := <-events:
			if evt["type"] != "session.renamed" {
				continue
			}
			raw, err := json.Marshal(evt["data"])
			if err != nil {
				t.Fatal(err)
			}
			var payload struct {
				SessionID string `json:"sessionID"`
				Title     string `json:"title"`
			}
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("session.renamed data did not decode as string title: %s (%v)", string(raw), err)
			}
			renamedTitle = payload.Title
			found = true
		case <-time.After(time.Second):
			t.Fatal("missing session.renamed event")
		}
	}
	if renamedTitle != "编译失败诊断" {
		t.Fatalf("renamed event title=%q, want %q", renamedTitle, "编译失败诊断")
	}
}

func TestSessionRenamePreservesTitleWithoutHistory(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.Model(&model.SessionModel{}).Where("id = ?", "ses_test").Update("title", "原名").Error; err != nil {
		t.Fatal(err)
	}
	empty := ""
	_, err := New(Deps{DB: db})(context.Background(), "session.update", &contract.SessionUpdateRequest{SessionID: "ses_test", Body: contract.SessionUpdateRequestBody{Title: &empty}})
	var row model.SessionModel
	if readErr := db.First(&row, "id = ?", "ses_test").Error; readErr != nil {
		t.Fatal(readErr)
	}
	if err == nil || row.Title != "原名" {
		t.Fatalf("err=%v title=%q", err, row.Title)
	}
}

func TestSessionRenameIgnoresUnusableResults(t *testing.T) {
	for _, mode := range []string{"empty", "cancel", "manual"} {
		t.Run(mode, func(t *testing.T) {
			db := newCompactionDB(t)
			if err := db.AutoMigrate(&model.ProviderModel{}); err != nil {
				t.Fatal(err)
			}
			call := New(Deps{DB: db})
			update := func(ctx context.Context, title string) error {
				_, err := call(ctx, "session.update", &contract.SessionUpdateRequest{SessionID: "ses_test", Body: contract.SessionUpdateRequestBody{Title: &title}})
				return err
			}
			if err := update(context.Background(), "original"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			expected := "original"
			if mode == "manual" {
				expected = "manual"
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				text := "late"
				switch mode {
				case "empty":
					text = " "
				case "manual":
					if err := update(context.Background(), "manual"); err != nil {
						t.Error(err)
					}
				case "cancel":
					cancel()
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": text}, "finish_reason": "stop"}}})
			}))
			defer srv.Close()
			if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
				t.Fatal(err)
			}
			appendMessage(t, db, "msg_seed", piagent.UserMessage{Content: piagent.UserText("question")})
			err := update(ctx, "")
			if (err == nil) != (mode == "manual") {
				t.Fatalf("%s: err=%v", mode, err)
			}
			var row model.SessionModel
			if err := db.First(&row, "id = ?", "ses_test").Error; err != nil || row.Title != expected {
				t.Fatalf("title=%q err=%v", row.Title, err)
			}
		})
	}
}
