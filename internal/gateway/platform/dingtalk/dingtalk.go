package dingtalk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"
	dtclient "github.com/open-dingtalk/dingtalk-stream-sdk-go/client"

	"auth/internal/gateway"
)

const dingTalkAPIBase = "https://api.dingtalk.com"

// Adapter connects PineCode to DingTalk via official Stream Mode.
type Adapter struct {
	cfg          gateway.ChannelConfig
	clientID     string
	clientSecret string
	replier      *chatbot.ChatbotReplier
	httpClient   *http.Client

	mu          sync.Mutex
	streamCli   *dtclient.StreamClient
	accessToken string
	tokenExpiry time.Time
}

// New constructs a DingTalk Stream adapter from a ChannelConfig.
func New(cfg gateway.ChannelConfig) (gateway.Platform, error) {
	clientID := strings.TrimSpace(cfg.Credentials["clientId"])
	if clientID == "" {
		clientID = strings.TrimSpace(cfg.Credentials["appKey"])
	}
	clientSecret := strings.TrimSpace(cfg.Credentials["clientSecret"])
	if clientSecret == "" {
		clientSecret = strings.TrimSpace(cfg.Credentials["appSecret"])
	}
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("dingtalk requires credentials.clientId and credentials.clientSecret")
	}
	return &Adapter{
		cfg:          cfg.Clone(),
		clientID:     clientID,
		clientSecret: clientSecret,
		replier:      chatbot.NewChatbotReplier(),
		httpClient:   &http.Client{Timeout: 15 * time.Second},
	}, nil
}

// Type returns "dingtalk".
func (a *Adapter) Type() string { return gateway.PlatformDingTalk }

// Probe verifies DingTalk ClientID/ClientSecret and Stream endpoint reachability.
func (a *Adapter) Probe(ctx context.Context) error {
	if _, err := a.getAccessToken(ctx); err != nil {
		return fmt.Errorf("dingtalk auth failed: %w", err)
	}
	cli := dtclient.NewStreamClient(
		dtclient.WithAppCredential(dtclient.NewAppCredentialConfig(a.clientID, a.clientSecret)),
	)
	if _, err := cli.GetConnectionEndpoint(ctx); err != nil {
		return fmt.Errorf("dingtalk stream endpoint probe failed: %w", err)
	}
	return nil
}

// Start connects to DingTalk Stream Mode and dispatches incoming chatbot messages until ctx cancels.
func (a *Adapter) Start(ctx context.Context, onEvent gateway.EventHandler) error {
	cli := dtclient.NewStreamClient(
		dtclient.WithAppCredential(dtclient.NewAppCredentialConfig(a.clientID, a.clientSecret)),
		dtclient.WithAutoReconnect(true),
	)
	cli.RegisterChatBotCallbackRouter(func(evCtx context.Context, data *chatbot.BotCallbackDataModel) ([]byte, error) {
		msg, ok := a.parseBotMessage(data)
		if ok {
			onEvent(evCtx, gateway.InboundEvent{Message: msg})
		}
		return []byte(""), nil
	})

	a.mu.Lock()
	a.streamCli = cli
	a.mu.Unlock()

	if err := cli.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	cli.Close()
	return nil
}

// Stop closes the DingTalk Stream connection.
func (a *Adapter) Stop(_ context.Context) error {
	a.mu.Lock()
	cli := a.streamCli
	a.streamCli = nil
	a.mu.Unlock()
	if cli != nil {
		cli.Close()
	}
	return nil
}

// Reply responds to an inbound DingTalk message using sessionWebhook when still valid,
// falling back to OpenAPI robot messaging if the webhook expired.
func (a *Adapter) Reply(ctx context.Context, rc gateway.ReplyContext, msg gateway.OutgoingMessage) (gateway.MessageRef, error) {
	title := msg.Title
	if strings.TrimSpace(title) == "" {
		title = "PineCode"
	}
	webhook := rc.Extra["sessionWebhook"]
	if webhook != "" && !webhookExpired(rc.Extra["sessionWebhookExpiredTime"]) {
		var err error
		if msg.Markdown {
			err = a.replier.SimpleReplyMarkdown(ctx, webhook, []byte(title), []byte(msg.Text))
		} else {
			err = a.replier.SimpleReplyText(ctx, webhook, []byte(msg.Text))
		}
		if err == nil {
			return gateway.MessageRef{ChatID: rc.ChatID}, nil
		}
	}
	return a.Send(ctx, gateway.Target{
		ChatID:  rc.ChatID,
		UserID:  rc.UserID,
		IsGroup: rc.IsGroup,
		Extra:   rc.Extra,
	}, msg)
}

// Send proactively delivers a DingTalk robot message via OpenAPI.
func (a *Adapter) Send(ctx context.Context, target gateway.Target, msg gateway.OutgoingMessage) (gateway.MessageRef, error) {
	token, err := a.getAccessToken(ctx)
	if err != nil {
		return gateway.MessageRef{}, err
	}
	title := msg.Title
	if strings.TrimSpace(title) == "" {
		title = "PineCode"
	}
	msgKey := "sampleText"
	msgParamObj := map[string]string{"content": msg.Text}
	if msg.Markdown {
		msgKey = "sampleMarkdown"
		msgParamObj = map[string]string{"title": title, "text": msg.Text}
	}
	paramBytes, err := json.Marshal(msgParamObj)
	if err != nil {
		return gateway.MessageRef{}, err
	}

	var endpoint string
	var payload map[string]any
	if target.IsGroup {
		endpoint = dingTalkAPIBase + "/v1.0/robot/groupMessages/send"
		payload = map[string]any{
			"robotCode":          a.clientID,
			"openConversationId": target.ChatID,
			"msgKey":             msgKey,
			"msgParam":           string(paramBytes),
		}
	} else {
		endpoint = dingTalkAPIBase + "/v1.0/robot/oToMessages/batchSend"
		payload = map[string]any{
			"robotCode": a.clientID,
			"userIds":   []string{target.UserID},
			"msgKey":    msgKey,
			"msgParam":  string(paramBytes),
		}
	}
	if err := a.postJSON(ctx, endpoint, token, payload, nil); err != nil {
		return gateway.MessageRef{}, err
	}
	return gateway.MessageRef{ChatID: target.ChatID}, nil
}

// DownloadMedia exchanges a DingTalk downloadCode for a temporary URL and downloads the media bytes.
func (a *Adapter) DownloadMedia(ctx context.Context, att gateway.IncomingAttachment) ([]byte, string, error) {
	if att.FileKey == "" {
		return nil, "", errors.New("dingtalk media download requires downloadCode in FileKey")
	}
	token, err := a.getAccessToken(ctx)
	if err != nil {
		return nil, "", err
	}
	var res struct {
		DownloadURL string `json:"downloadUrl"`
	}
	if err := a.postJSON(ctx, dingTalkAPIBase+"/v1.0/robot/messageFiles/download", token, map[string]any{
		"downloadCode": att.FileKey,
		"robotCode":    a.clientID,
	}, &res); err != nil {
		return nil, "", err
	}
	if res.DownloadURL == "" {
		return nil, "", errors.New("dingtalk returned empty downloadUrl")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, res.DownloadURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("dingtalk download media status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 15<<20))
	if err != nil {
		return nil, "", err
	}
	return data, http.DetectContentType(data), nil
}

func (a *Adapter) getAccessToken(ctx context.Context) (string, error) {
	a.mu.Lock()
	if a.accessToken != "" && time.Now().Before(a.tokenExpiry) {
		tok := a.accessToken
		a.mu.Unlock()
		return tok, nil
	}
	a.mu.Unlock()

	var resp struct {
		AccessToken string `json:"accessToken"`
		ExpireIn    int64  `json:"expireIn"`
	}
	if err := a.postJSON(ctx, dingTalkAPIBase+"/v1.0/oauth2/accessToken", "", map[string]any{
		"appKey":    a.clientID,
		"appSecret": a.clientSecret,
	}, &resp); err != nil {
		return "", err
	}
	if resp.AccessToken == "" {
		return "", errors.New("dingtalk returned empty accessToken")
	}
	ttl := time.Duration(max(resp.ExpireIn-120, 60)) * time.Second
	a.mu.Lock()
	a.accessToken = resp.AccessToken
	a.tokenExpiry = time.Now().Add(ttl)
	a.mu.Unlock()
	return resp.AccessToken, nil
}

func (a *Adapter) postJSON(ctx context.Context, url, token string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-Acs-Dingtalk-Access-Token", token)
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("dingtalk api status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	if out != nil && len(respBody) > 0 {
		return json.Unmarshal(respBody, out)
	}
	return nil
}

func (a *Adapter) parseBotMessage(data *chatbot.BotCallbackDataModel) (*gateway.IncomingMessage, bool) {
	if data == nil {
		return nil, false
	}
	isGroup := data.ConversationType == "2"
	userID := strings.TrimSpace(data.SenderStaffId)
	if userID == "" {
		userID = strings.TrimSpace(data.SenderId)
	}
	chatID := strings.TrimSpace(data.ConversationId)
	if chatID == "" {
		chatID = userID
	}

	text, attachments := parseDingTalkContent(data)
	text = strings.TrimSpace(text)
	if text == "" && len(attachments) == 0 {
		return nil, false
	}

	scopeKey := "dm:" + userID
	if isGroup {
		scopeKey = "group:" + chatID
	}
	extra := map[string]string{
		"sessionWebhook":            data.SessionWebhook,
		"sessionWebhookExpiredTime": strconv.FormatInt(data.SessionWebhookExpiredTime, 10),
	}

	return &gateway.IncomingMessage{
		EventID:     data.MsgId,
		MessageID:   data.MsgId,
		ScopeKey:    scopeKey,
		ChatID:      chatID,
		ChatTitle:   strings.TrimSpace(data.ConversationTitle),
		UserID:      userID,
		UserName:    strings.TrimSpace(data.SenderNick),
		IsGroup:     isGroup,
		Mentioned:   !isGroup || data.IsInAtList,
		Text:        text,
		Attachments: attachments,
		Reply: gateway.ReplyContext{
			ChannelID: a.cfg.ID,
			Platform:  gateway.PlatformDingTalk,
			ScopeKey:  scopeKey,
			ChatID:    chatID,
			UserID:    userID,
			MessageID: data.MsgId,
			IsGroup:   isGroup,
			Extra:     extra,
		},
	}, true
}

func parseDingTalkContent(data *chatbot.BotCallbackDataModel) (string, []gateway.IncomingAttachment) {
	switch strings.ToLower(strings.TrimSpace(data.Msgtype)) {
	case "", "text":
		return data.Text.Content, nil
	case "picture":
		if m, ok := data.Content.(map[string]any); ok {
			if code, _ := m["downloadCode"].(string); code != "" {
				return "", []gateway.IncomingAttachment{{
					Kind:     "image",
					Name:     "dingtalk-image.png",
					MimeType: "image/png",
					FileKey:  code,
				}}
			}
		}
	case "richtext":
		raw, err := json.Marshal(data.Content)
		if err != nil {
			return "", nil
		}
		var payload struct {
			RichText []struct {
				Text         string `json:"text"`
				DownloadCode string `json:"downloadCode"`
			} `json:"richText"`
		}
		if err := json.Unmarshal(raw, &payload); err == nil {
			var sb strings.Builder
			var atts []gateway.IncomingAttachment
			for _, part := range payload.RichText {
				if part.Text != "" {
					sb.WriteString(part.Text)
				}
				if part.DownloadCode != "" {
					atts = append(atts, gateway.IncomingAttachment{
						Kind:     "image",
						Name:     "dingtalk-image.png",
						MimeType: "image/png",
						FileKey:  part.DownloadCode,
					})
				}
			}
			return sb.String(), atts
		}
	}
	return data.Text.Content, nil
}

func webhookExpired(rawMillis string) bool {
	if rawMillis == "" {
		return false
	}
	exp, err := strconv.ParseInt(rawMillis, 10, 64)
	if err != nil || exp <= 0 {
		return false
	}
	return time.Now().UnixMilli() >= exp-10_000
}
