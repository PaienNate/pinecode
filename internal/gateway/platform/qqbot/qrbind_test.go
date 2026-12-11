package qqbot

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestQRBindCreatePollAndDecrypt(t *testing.T) {
	t.Parallel()

	var (
		mu         sync.Mutex
		savedKey   []byte
		pollCount  int
		wantAppID  = "102099887"
		wantSecret = "SuperSecretQQBotKey_2026"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lite/create_bind_task":
			var req struct {
				Key string `json:"key"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			rawKey, err := base64.StdEncoding.DecodeString(req.Key)
			if err != nil || len(rawKey) != 32 {
				http.Error(w, "bad key", http.StatusBadRequest)
				return
			}
			mu.Lock()
			savedKey = rawKey
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"data":    map[string]any{"task_id": "task_demo_001"},
			})
		case "/lite/poll_bind_result":
			mu.Lock()
			pollCount++
			cur := pollCount
			key := append([]byte(nil), savedKey...)
			mu.Unlock()

			if cur == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"retcode": 0,
					"data":    map[string]any{"status": 1},
				})
				return
			}
			block, err := aes.NewCipher(key)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			aead, err := cipher.NewGCM(block)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			nonce := make([]byte, 12)
			_, _ = rand.Read(nonce)
			sealed := aead.Seal(nonce, nonce, []byte(wantSecret), nil)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"data": map[string]any{
					"status":             2,
					"bot_appid":          wantAppID,
					"bot_encrypt_secret": base64.StdEncoding.EncodeToString(sealed),
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewQRBindManager()
	mgr.baseURL = srv.URL

	ctx := context.Background()
	task, err := mgr.CreateTask(ctx)
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if task.TaskID != "task_demo_001" {
		t.Fatalf("unexpected taskID %q", task.TaskID)
	}
	if !strings.HasPrefix(task.QRImage, "data:image/png;base64,") {
		t.Fatalf("expected PNG data URI, got prefix %q", task.QRImage[:min(len(task.QRImage), 30)])
	}
	if !strings.Contains(task.ConnectURL, "task_id=task_demo_001") {
		t.Fatalf("unexpected connectURL %q", task.ConnectURL)
	}

	// First poll -> pending
	p1, err := mgr.PollTask(ctx, task.TaskID)
	if err != nil || p1.Status != QRBindStatusPending {
		t.Fatalf("expected pending on first poll, got status=%v err=%v", p1, err)
	}

	// Second poll -> completed & secret decrypted server-side
	p2, err := mgr.PollTask(ctx, task.TaskID)
	if err != nil || p2.Status != QRBindStatusCompleted || p2.AppID != wantAppID || !p2.HasSecret {
		t.Fatalf("expected completed on second poll, got %+v err=%v", p2, err)
	}

	gotAppID, gotSecret, ok := mgr.ResolveCredentials(task.TaskID)
	if !ok || gotAppID != wantAppID || gotSecret != wantSecret {
		t.Fatalf("unexpected resolved creds: ok=%v appID=%q secret=%q", ok, gotAppID, gotSecret)
	}
}
