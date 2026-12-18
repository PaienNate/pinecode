package contractimpl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"
)

func TestSessionGenerateKeepsQuestionOutOfTranscript(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.ProviderModel{}, &model.SessionInboxModel{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []any
			Model    string
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if len(req.Tools) != 0 || req.Model != "fixture" || len(req.Messages) < 3 ||
			req.Messages[0].Role != "system" ||
			req.Messages[1].Content != "context" ||
			req.Messages[len(req.Messages)-1].Content != "side question" {
			t.Errorf("provider request: %+v", req)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"side answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":3,"total_tokens":12}}`))
	}))
	defer srv.Close()
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", DefaultModel: "fixture", BaseURL: srv.URL + "/v1", APIKey: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	appendMessage(t, db, "msg_seed", piagent.UserMessage{Content: piagent.UserText("context")})
	reply, err := New(Deps{DB: db})(context.Background(), "session.generate", &contract.SessionGenerateRequest{SessionID: "ses_test", Body: contract.SessionGenerateRequestBody{Prompt: "side question"}})
	if err != nil {
		t.Fatal(err)
	}
	result := reply.(*contract.SessionGenerateResponse2).Body.Data
	if result.Text != "side answer" || result.Tokens.Input != 9 || result.Tokens.Output != 3 {
		t.Fatalf("reply %+v", result)
	}
	n, err := session.CountEntries(db, "ses_test")
	if err != nil || n != 1 {
		t.Fatalf("entries %d: %v", n, err)
	}
	var inbox int64
	if err := db.Model(&model.SessionInboxModel{}).Count(&inbox).Error; err != nil || inbox != 0 {
		t.Fatalf("inbox %d: %v", inbox, err)
	}
	row, err := session.Get(db, "ses_test")
	if err != nil || row.TokensInput != 9 || row.TokensOutput != 3 {
		t.Fatalf("totals %+v %v", row, err)
	}
}
