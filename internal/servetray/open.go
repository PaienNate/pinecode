package servetray

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var openControlClient = &http.Client{
	Timeout:       10 * time.Second,
	Transport:     &http.Transport{},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func OpenProject(instance, folder string) (string, error) {
	folder, err := validOpenFolder(folder)
	if err != nil {
		return "", err
	}
	st, err := readOpenControl(instance)
	if err != nil {
		return "", errors.New("PineCode is not running for this instance")
	}
	u, err := url.Parse(st.Control)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || u.Path != "/open" || u.User != nil {
		return "", errors.New("invalid PineCode loopback control address")
	}
	return requestOpenProject(st, folder)
}

func requestOpenProject(state openControlState, folder string) (string, error) {
	body, err := json.Marshal(map[string]string{"cwd": folder})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, state.Control, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+state.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := openControlClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("PineCode did not answer: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return "", fmt.Errorf("PineCode answered %s: %s", res.Status, strings.TrimSpace(string(msg)))
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.SessionID) == "" {
		return "", errors.New("PineCode returned no session id")
	}
	return SessionURL(state.URL, out.SessionID), nil
}
