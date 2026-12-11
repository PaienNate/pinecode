package qqbot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sealdice/botgo"
	"github.com/sealdice/botgo/dto"
	"github.com/sealdice/botgo/event"
	"github.com/sealdice/botgo/interaction/webhook"
	"github.com/sealdice/botgo/openapi"
	"github.com/sealdice/botgo/token"
	"golang.org/x/oauth2"

	"auth/internal/gateway"
)

const (
	// ModeWebSocket uses QQ Open Platform outbound WebSocket Gateway (no public IP required).
	ModeWebSocket = "websocket"
	// ModeWebhook receives QQ Open Platform HTTP callbacks (requires HTTPS + Ed25519 verification).
	ModeWebhook = "webhook"
)

var qqMentionPattern = regexp.MustCompile(`<@!?\d+>`)

// Adapter connects PineCode to Tencent QQ Official Open Platform via github.com/sealdice/botgo.
type Adapter struct {
	cfg        gateway.ChannelConfig
	appID      string
	appSecret  string
	sandbox    bool
	mode       string
	httpClient *http.Client

	creds       *token.QQBotCredentials
	tokenSource oauth2.TokenSource
	api         openapi.OpenAPI

	mu          sync.Mutex
	cancel      context.CancelFunc
	whHandler   *webhook.Handler
	seqCounters map[string]uint32
}

// New creates a QQ Official Bot adapter backed by sealdice/botgo.
func New(cfg gateway.ChannelConfig) (gateway.Platform, error) {
	appID := strings.TrimSpace(cfg.Credentials["appId"])
	appSecret := strings.TrimSpace(cfg.Credentials["appSecret"])
	if appID == "" || appSecret == "" {
		return nil, errors.New("qqbot requires credentials.appId and credentials.appSecret")
	}
	mode := strings.ToLower(cfg.OptionString("mode", ModeWebSocket))
	if mode != ModeWebhook {
		mode = ModeWebSocket
	}
	sandbox := cfg.OptionBool("sandbox", false)

	creds := &token.QQBotCredentials{
		AppID:     appID,
		AppSecret: appSecret,
	}
	ts := token.NewQQBotTokenSource(creds)
	var api openapi.OpenAPI
	if sandbox {
		api = botgo.NewSandboxOpenAPI(appID, ts).WithTimeout(15 * time.Second)
	} else {
		api = botgo.NewOpenAPI(appID, ts).WithTimeout(15 * time.Second)
	}

	return &Adapter{
		cfg:         cfg.Clone(),
		appID:       appID,
		appSecret:   appSecret,
		sandbox:     sandbox,
		mode:        mode,
		httpClient:  &http.Client{Timeout: 15 * time.Second},
		creds:       creds,
		tokenSource: ts,
		api:         api,
		seqCounters: make(map[string]uint32),
	}, nil
}

// Type returns "qqbot".
func (a *Adapter) Type() string { return gateway.PlatformQQBot }

// Probe verifies QQ Bot OAuth credentials (and WS gateway endpoint when in websocket mode).
func (a *Adapter) Probe(ctx context.Context) error {
	tok, err := a.tokenSource.Token()
	if err != nil {
		return fmt.Errorf("qqbot oauth token failed: %w", err)
	}
	if tok == nil || strings.TrimSpace(tok.AccessToken) == "" {
		return errors.New("qqbot returned empty access token")
	}
	if a.mode == ModeWebSocket {
		if _, err := a.api.WS(ctx, nil, ""); err != nil {
			return fmt.Errorf("qqbot gateway endpoint failed: %w", err)
		}
	}
	return nil
}

// Start initializes OAuth auto-refresh and starts either WebSocket Gateway or Webhook dispatching.
func (a *Adapter) Start(ctx context.Context, onEvent gateway.EventHandler) error {
	runCtx, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	a.cancel = cancel
	a.mu.Unlock()

	if err := token.StartRefreshAccessToken(runCtx, a.tokenSource); err != nil {
		cancel()
		return fmt.Errorf("qqbot start token refresh failed: %w", err)
	}

	intent := event.RegisterHandlersByAppID(
		a.appID,
		a.c2cHandler(runCtx, onEvent),
		a.groupATHandler(runCtx, onEvent),
		a.guildATHandler(runCtx, onEvent),
		a.guildDMHandler(runCtx, onEvent),
	)

	if a.mode == ModeWebhook {
		wh := webhook.NewHandler(webhook.HandlerOptions{
			Credentials: a.creds,
			AckMode:     webhook.AckAsync,
		})
		a.mu.Lock()
		a.whHandler = wh
		a.mu.Unlock()
		return nil
	}

	wsInfo, err := a.api.WS(runCtx, nil, "")
	if err != nil {
		cancel()
		return fmt.Errorf("qqbot fetch ws endpoint failed: %w", err)
	}
	return botgo.NewSessionManager().Start(runCtx, wsInfo, a.tokenSource, &intent)
}

// Stop stops the QQ Bot adapter and clears its webhook handler.
func (a *Adapter) Stop(_ context.Context) error {
	a.mu.Lock()
	cancel := a.cancel
	a.cancel = nil
	a.whHandler = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// HandleWebhook handles QQ Open Platform HTTP callback requests (including OpCode 13 validation).
func (a *Adapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	wh := a.whHandler
	a.mu.Unlock()
	if wh == nil {
		http.Error(w, "qqbot webhook handler is not active", http.StatusServiceUnavailable)
		return
	}
	wh.ServeHTTP(w, r)
}

// GenerateShareLink requests an official QQ bot share/chat link via sealdice/botgo.
func (a *Adapter) GenerateShareLink(ctx context.Context) (string, error) {
	shareAPI, ok := a.api.(openapi.ShareAPI)
	if !ok {
		return "", gateway.ErrShareNotSupported
	}
	resp, err := shareAPI.GenerateURLLink(ctx, "")
	if err != nil {
		return "", fmt.Errorf("qqbot generate share link failed: %w", err)
	}
	if resp == nil || strings.TrimSpace(resp.Data.URL) == "" {
		return "", errors.New("qqbot returned empty share link")
	}
	return strings.TrimSpace(resp.Data.URL), nil
}

// Reply sends a passive reply linked to the triggering message with monotonic MsgSeq.
func (a *Adapter) Reply(ctx context.Context, rc gateway.ReplyContext, msg gateway.OutgoingMessage) (gateway.MessageRef, error) {
	seq := a.nextMsgSeq(rc.MessageID)
	payload := &dto.MessageToCreate{
		Content: msg.Text,
		MsgType: dto.TextMsg,
		MsgID:   rc.MessageID,
		MsgSeq:  seq,
	}
	return a.dispatchSend(ctx, rc.Extra["chatKind"], rc.ChatID, rc.UserID, payload)
}

// Send sends an active/proactive message to a QQ user, group, or guild channel.
func (a *Adapter) Send(ctx context.Context, target gateway.Target, msg gateway.OutgoingMessage) (gateway.MessageRef, error) {
	kind := ""
	if target.Extra != nil {
		kind = target.Extra["chatKind"]
	}
	if kind == "" {
		if target.IsGroup {
			kind = "group"
		} else {
			kind = "c2c"
		}
	}
	payload := &dto.MessageToCreate{
		Content: msg.Text,
		MsgType: dto.TextMsg,
	}
	return a.dispatchSend(ctx, kind, target.ChatID, target.UserID, payload)
}

// DownloadMedia fetches an attachment from its QQ CDN URL.
func (a *Adapter) DownloadMedia(ctx context.Context, att gateway.IncomingAttachment) ([]byte, string, error) {
	url := strings.TrimSpace(att.URL)
	if url == "" {
		return nil, "", errors.New("qqbot attachment has empty URL")
	}
	if strings.HasPrefix(url, "//") {
		url = "https:" + url
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("qqbot download media status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 15<<20))
	if err != nil {
		return nil, "", err
	}
	mimeType := att.MimeType
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	return data, mimeType, nil
}

func (a *Adapter) dispatchSend(ctx context.Context, kind, chatID, userID string, payload *dto.MessageToCreate) (gateway.MessageRef, error) {
	var (
		sent *dto.Message
		err  error
	)
	switch kind {
	case "group":
		sent, err = a.api.PostGroupMessage(ctx, chatID, payload)
	case "guild":
		sent, err = a.api.PostMessage(ctx, chatID, payload)
	case "guild_dm":
		sent, err = a.api.PostDirectMessage(ctx, &dto.DirectMessage{GuildID: chatID}, payload)
	default:
		targetUser := userID
		if targetUser == "" {
			targetUser = chatID
		}
		sent, err = a.api.PostC2CMessage(ctx, targetUser, payload)
	}
	if err != nil {
		return gateway.MessageRef{}, err
	}
	ref := gateway.MessageRef{ChatID: chatID}
	if sent != nil {
		ref.MessageID = sent.ID
	}
	return ref, nil
}

func (a *Adapter) nextMsgSeq(msgID string) uint32 {
	if msgID == "" {
		return 1
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.seqCounters) > 4096 {
		clear(a.seqCounters)
	}
	a.seqCounters[msgID]++
	return a.seqCounters[msgID]
}

func (a *Adapter) c2cHandler(runCtx context.Context, onEvent gateway.EventHandler) event.C2CMessageEventHandler {
	return func(ev *dto.WSPayload, data *dto.WSC2CMessageData) error {
		if data == nil {
			return nil
		}
		m := (*dto.Message)(data)
		userID := extractQQUserID(m.Author)
		if userID == "" {
			return nil
		}
		msg := a.buildIncoming(ev, m, "c2c", "dm:"+userID, userID, userID, false, true)
		if msg != nil {
			onEvent(runCtx, gateway.InboundEvent{Message: msg})
		}
		return nil
	}
}

func (a *Adapter) groupATHandler(runCtx context.Context, onEvent gateway.EventHandler) event.GroupATMessageEventHandler {
	return func(ev *dto.WSPayload, data *dto.WSGroupATMessageData) error {
		if data == nil {
			return nil
		}
		m := (*dto.Message)(data)
		groupID := strings.TrimSpace(m.GroupOpenID)
		if groupID == "" {
			groupID = strings.TrimSpace(m.GroupID)
		}
		if groupID == "" {
			return nil
		}
		userID := extractQQUserID(m.Author)
		msg := a.buildIncoming(ev, m, "group", "group:"+groupID, groupID, userID, true, true)
		if msg != nil {
			onEvent(runCtx, gateway.InboundEvent{Message: msg})
		}
		return nil
	}
}

func (a *Adapter) guildATHandler(runCtx context.Context, onEvent gateway.EventHandler) event.ATMessageEventHandler {
	return func(ev *dto.WSPayload, data *dto.WSATMessageData) error {
		if data == nil {
			return nil
		}
		m := (*dto.Message)(data)
		if m.ChannelID == "" {
			return nil
		}
		userID := extractQQUserID(m.Author)
		msg := a.buildIncoming(ev, m, "guild", "guild:"+m.ChannelID, m.ChannelID, userID, true, true)
		if msg != nil {
			onEvent(runCtx, gateway.InboundEvent{Message: msg})
		}
		return nil
	}
}

func (a *Adapter) guildDMHandler(runCtx context.Context, onEvent gateway.EventHandler) event.DirectMessageEventHandler {
	return func(ev *dto.WSPayload, data *dto.WSDirectMessageData) error {
		if data == nil {
			return nil
		}
		m := (*dto.Message)(data)
		if m.GuildID == "" {
			return nil
		}
		userID := extractQQUserID(m.Author)
		msg := a.buildIncoming(ev, m, "guild_dm", "gdm:"+m.GuildID, m.GuildID, userID, false, true)
		if msg != nil {
			onEvent(runCtx, gateway.InboundEvent{Message: msg})
		}
		return nil
	}
}

func (a *Adapter) buildIncoming(
	ev *dto.WSPayload,
	m *dto.Message,
	chatKind, scopeKey, chatID, userID string,
	isGroup, mentioned bool,
) *gateway.IncomingMessage {
	text := cleanQQText(m.Content)
	atts := extractQQAttachments(m.Attachments)
	if text == "" && len(atts) == 0 {
		return nil
	}
	userName := ""
	if m.Author != nil {
		userName = strings.TrimSpace(m.Author.Username)
	}
	eventID := m.ID
	if ev != nil && ev.EventID != "" {
		eventID = ev.EventID
	}
	return &gateway.IncomingMessage{
		EventID:     eventID,
		MessageID:   m.ID,
		ScopeKey:    scopeKey,
		ChatID:      chatID,
		UserID:      userID,
		UserName:    userName,
		IsGroup:     isGroup,
		Mentioned:   mentioned,
		Text:        text,
		Attachments: atts,
		Reply: gateway.ReplyContext{
			ChannelID: a.cfg.ID,
			Platform:  gateway.PlatformQQBot,
			ScopeKey:  scopeKey,
			ChatID:    chatID,
			UserID:    userID,
			MessageID: m.ID,
			IsGroup:   isGroup,
			Extra:     map[string]string{"chatKind": chatKind},
		},
	}
}

func extractQQUserID(u *dto.User) string {
	if u == nil {
		return ""
	}
	for _, candidate := range []string{u.UserOpenID, u.MemberOpenID, u.UnionOpenID, u.ID} {
		if s := strings.TrimSpace(candidate); s != "" {
			return s
		}
	}
	return ""
}

func extractQQAttachments(in []*dto.MessageAttachment) []gateway.IncomingAttachment {
	if len(in) == 0 {
		return nil
	}
	out := make([]gateway.IncomingAttachment, 0, len(in))
	for _, att := range in {
		if att == nil || strings.TrimSpace(att.URL) == "" {
			continue
		}
		kind := "file"
		if strings.HasPrefix(strings.ToLower(att.ContentType), "image/") {
			kind = "image"
		}
		name := strings.TrimSpace(att.FileName)
		if name == "" {
			name = "qq-attachment"
		}
		out = append(out, gateway.IncomingAttachment{
			Kind:     kind,
			Name:     name,
			MimeType: att.ContentType,
			URL:      att.URL,
		})
	}
	return out
}

func cleanQQText(raw string) string {
	return strings.TrimSpace(qqMentionPattern.ReplaceAllString(raw, ""))
}
