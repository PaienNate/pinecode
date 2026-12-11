package qqbot

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	defaultQQOpenBaseURL = "https://q.qq.com"
	qrBindTTL            = 15 * time.Minute
	qrBindMaxTasks       = 128

	// QRBindStatusPending indicates waiting for the user to scan and confirm in mobile QQ.
	QRBindStatusPending = "pending"
	// QRBindStatusCompleted indicates credentials were decrypted and stored server-side.
	QRBindStatusCompleted = "completed"
	// QRBindStatusExpired indicates the QR code expired and should be refreshed.
	QRBindStatusExpired = "expired"
)

// QRBindTaskInfo is the public view returned when starting a QQ Official Bot QR bind flow.
type QRBindTaskInfo struct {
	TaskID     string `json:"taskID"`
	ConnectURL string `json:"connectURL"`
	QRImage    string `json:"qrImage"`
	Status     string `json:"status"`
}

// QRBindPollResult is the public view returned while polling a QQ QR bind task.
// Plaintext AppSecret is never returned over HTTP; it remains in memory and is bound via taskID.
type QRBindPollResult struct {
	TaskID    string `json:"taskID"`
	Status    string `json:"status"`
	AppID     string `json:"appId,omitempty"`
	HasSecret bool   `json:"hasSecret"`
	Message   string `json:"message,omitempty"`
}

type qrBindEntry struct {
	taskID     string
	keyBytes   []byte
	connectURL string
	qrImage    string
	status     string
	appID      string
	appSecret  string
	createdAt  time.Time
}

// QRBindManager coordinates QQ Official Open Platform QR code onboarding tasks.
type QRBindManager struct {
	baseURL    string
	httpClient *http.Client

	mu    sync.Mutex
	tasks map[string]*qrBindEntry
}

// NewQRBindManager creates a manager targeting https://q.qq.com.
func NewQRBindManager() *QRBindManager {
	return &QRBindManager{
		baseURL:    defaultQQOpenBaseURL,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		tasks:      make(map[string]*qrBindEntry),
	}
}

// EncodeQRDataURL encodes content into a crisp PNG data URI suitable for <img> rendering.
func EncodeQRDataURL(content string) (string, error) {
	png, err := qrcode.Encode(content, qrcode.Medium, 280)
	if err != nil {
		return "", fmt.Errorf("encode qr code failed: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}

// CreateTask creates a new official QQ Bot QR bind task and generates its QR code image.
func (m *QRBindManager) CreateTask(ctx context.Context) (*QRBindTaskInfo, error) {
	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, fmt.Errorf("generate bind key: %w", err)
	}
	keyBase64 := base64.StdEncoding.EncodeToString(keyBytes)

	var resp struct {
		RetCode int    `json:"retcode"`
		Msg     string `json:"msg"`
		Data    struct {
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	if err := m.postJSON(ctx, m.baseURL+"/lite/create_bind_task", map[string]string{"key": keyBase64}, &resp); err != nil {
		return nil, err
	}
	if resp.RetCode != 0 {
		msg := strings.TrimSpace(resp.Msg)
		if msg == "" {
			msg = fmt.Sprintf("retcode=%d", resp.RetCode)
		}
		return nil, fmt.Errorf("qq create_bind_task failed: %s", msg)
	}
	taskID := strings.TrimSpace(resp.Data.TaskID)
	if taskID == "" {
		return nil, errors.New("qq create_bind_task returned empty task_id")
	}

	connectURL := fmt.Sprintf("%s/qqbot/openclaw/connect.html?task_id=%s&_wv=2", m.baseURL, url.QueryEscape(taskID))
	qrImage, err := EncodeQRDataURL(connectURL)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.pruneLocked()
	m.tasks[taskID] = &qrBindEntry{
		taskID:     taskID,
		keyBytes:   keyBytes,
		connectURL: connectURL,
		qrImage:    qrImage,
		status:     QRBindStatusPending,
		createdAt:  time.Now(),
	}
	m.mu.Unlock()

	return &QRBindTaskInfo{
		TaskID:     taskID,
		ConnectURL: connectURL,
		QRImage:    qrImage,
		Status:     QRBindStatusPending,
	}, nil
}

// PollTask checks whether the user has finished scanning and confirming in mobile QQ.
func (m *QRBindManager) PollTask(ctx context.Context, taskID string) (*QRBindPollResult, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, errors.New("taskID is required")
	}

	m.mu.Lock()
	entry, ok := m.tasks[taskID]
	if !ok || time.Since(entry.createdAt) > qrBindTTL {
		delete(m.tasks, taskID)
		m.mu.Unlock()
		return &QRBindPollResult{
			TaskID:  taskID,
			Status:  QRBindStatusExpired,
			Message: "二维码已过期，请重新生成",
		}, nil
	}
	if entry.status == QRBindStatusCompleted && entry.appID != "" && entry.appSecret != "" {
		res := &QRBindPollResult{
			TaskID:    taskID,
			Status:    QRBindStatusCompleted,
			AppID:     entry.appID,
			HasSecret: true,
		}
		m.mu.Unlock()
		return res, nil
	}
	keyBytes := append([]byte(nil), entry.keyBytes...)
	m.mu.Unlock()

	var resp struct {
		RetCode int    `json:"retcode"`
		Msg     string `json:"msg"`
		Data    struct {
			Status           int    `json:"status"`
			BotAppID         any    `json:"bot_appid"`
			BotEncryptSecret string `json:"bot_encrypt_secret"`
		} `json:"data"`
	}
	if err := m.postJSON(ctx, m.baseURL+"/lite/poll_bind_result", map[string]string{"task_id": taskID}, &resp); err != nil {
		return nil, err
	}
	if resp.RetCode != 0 {
		msg := strings.TrimSpace(resp.Msg)
		if msg == "" {
			msg = fmt.Sprintf("retcode=%d", resp.RetCode)
		}
		return nil, fmt.Errorf("qq poll_bind_result failed: %s", msg)
	}

	switch resp.Data.Status {
	case 0, 1:
		return &QRBindPollResult{TaskID: taskID, Status: QRBindStatusPending}, nil
	case 3:
		m.mu.Lock()
		if cur, exists := m.tasks[taskID]; exists {
			cur.status = QRBindStatusExpired
		}
		m.mu.Unlock()
		return &QRBindPollResult{
			TaskID:  taskID,
			Status:  QRBindStatusExpired,
			Message: "二维码已过期，请重新生成",
		}, nil
	case 2:
		appID := stringifyJSONID(resp.Data.BotAppID)
		if appID == "" || strings.TrimSpace(resp.Data.BotEncryptSecret) == "" {
			return nil, errors.New("qq bind completed without credentials")
		}
		secret, err := decryptBindSecret(resp.Data.BotEncryptSecret, keyBytes)
		if err != nil {
			return nil, fmt.Errorf("decrypt qq bot secret failed: %w", err)
		}
		m.mu.Lock()
		if cur, exists := m.tasks[taskID]; exists {
			cur.status = QRBindStatusCompleted
			cur.appID = appID
			cur.appSecret = secret
		}
		m.mu.Unlock()
		return &QRBindPollResult{
			TaskID:    taskID,
			Status:    QRBindStatusCompleted,
			AppID:     appID,
			HasSecret: true,
		}, nil
	default:
		return &QRBindPollResult{TaskID: taskID, Status: QRBindStatusPending}, nil
	}
}

// ResolveCredentials returns the decrypted (appID, appSecret) for a completed QR bind task.
func (m *QRBindManager) ResolveCredentials(taskID string) (appID, appSecret string, ok bool) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return "", "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, exists := m.tasks[taskID]
	if !exists || time.Since(entry.createdAt) > qrBindTTL {
		delete(m.tasks, taskID)
		return "", "", false
	}
	if entry.status != QRBindStatusCompleted || entry.appID == "" || entry.appSecret == "" {
		return "", "", false
	}
	return entry.appID, entry.appSecret, true
}

func (m *QRBindManager) pruneLocked() {
	now := time.Now()
	for id, entry := range m.tasks {
		if now.Sub(entry.createdAt) > qrBindTTL {
			delete(m.tasks, id)
		}
	}
	if len(m.tasks) >= qrBindMaxTasks {
		clear(m.tasks)
	}
}

func (m *QRBindManager) postJSON(ctx context.Context, endpoint string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := range 2 {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if reqErr != nil {
			return reqErr
		}
		req.Close = true
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		resp, doErr := m.httpClient.Do(req)
		if doErr != nil {
			lastErr = doErr
			if attempt == 0 && ctx.Err() == nil {
				continue
			}
			return doErr
		}
		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if attempt == 0 && ctx.Err() == nil {
				continue
			}
			return readErr
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("qq bind endpoint HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}
		return json.Unmarshal(respBody, out)
	}
	return lastErr
}

func decryptBindSecret(encryptedBase64 string, keyBytes []byte) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encryptedBase64))
	if err != nil {
		return "", err
	}
	if len(raw) < 12+16 {
		return "", errors.New("ciphertext too short")
	}
	block, err := aes.NewCipher(keyBytes)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := raw[:12]
	plaintext, err := aead.Open(nil, nonce, raw[12:], nil)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

func stringifyJSONID(v any) string {
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case float64:
		return fmt.Sprintf("%.0f", val)
	case json.Number:
		return val.String()
	default:
		if v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
}
