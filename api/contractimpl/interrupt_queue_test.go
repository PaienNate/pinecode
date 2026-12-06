package contractimpl

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"auth/api/contract"
	"auth/model"
)

func TestInterruptDoesNotPromoteQueuedNextTurn(t *testing.T) {
	for _, resume := range []string{"false", "true"} {
		t.Run(resume, func(t *testing.T) {
			db := newCompactionDB(t)
			if err := db.Model(&model.SessionModel{}).Where("id = ?", "ses_test").Update("title", "已有标题").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&model.SessionInboxModel{}, &model.ProviderModel{}); err != nil {
				t.Fatal(err)
			}
			reached := make(chan struct{})
			finish := make(chan struct{})
			var count atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if count.Add(1) == 1 {
					close(reached)
					select {
					case <-r.Context().Done():
					case <-finish:
					}
				}
				http.Error(w, "stopped", http.StatusBadRequest)
			}))
			defer srv.Close()
			defer close(finish)
			if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
				t.Fatal(err)
			}
			r := newRunRegistry()
			call := New(Deps{Runs: r, DB: db})
			ctx := context.Background()
			send := func(mode contract.SessionInboxDelivery, text string) {
				t.Helper()
				_, err := call(ctx, "session.prompt", &contract.SessionPromptRequest{SessionID: "ses_test", Body: contract.SessionPromptRequestBody{Delivery: &mode, Text: text}})
				if err != nil {
					t.Fatal(err)
				}
			}
			send("steer", "first")
			select {
			case <-reached:
			case <-time.After(5 * time.Second):
				t.Fatal("provider did not start")
			}
			send("queue", "next")
			if _, err := call(ctx, "session.interrupt", &contract.SessionInterruptRequest{SessionID: "ses_test", Resume: resume}); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(8 * time.Second)
			for {
				r.mu.Lock()
				_, busy := r.workers["ses_test"]
				r.mu.Unlock()
				if !busy {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("worker did not settle")
				}
				time.Sleep(time.Millisecond * 10)
			}
			items, err := inboxPending(db, "ses_test")
			if err != nil || len(items) != 1 || items[0].Payload["text"] != "next" || count.Load() != 1 {
				t.Fatalf("after stop: requests=%d pending=%v err=%v", count.Load(), items, err)
			}
		})
	}
}
