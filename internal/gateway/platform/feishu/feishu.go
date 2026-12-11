package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"

	"auth/internal/gateway"
)

var mentionTagPattern = regexp.MustCompile(`<at\b[^>]*>.*?</at>|@_user_\d+`)

// Adapter connects PineCode to Feishu / Lark via official WebSocket long connection.
type Adapter struct {
	cfg       gateway.ChannelConfig
	appID     string
	appSecret string
	baseURL   string

	client *lark.Client

	mu        sync.Mutex
	wsCancel  context.CancelFunc
	botOpenID string
}

// New creates a Feishu/Lark platform adapter from a ChannelConfig.
func New(cfg gateway.ChannelConfig) (gateway.Platform, error) {
	appID := strings.TrimSpace(cfg.Credentials["appId"])
	appSecret := strings.TrimSpace(cfg.Credentials["appSecret"])
	if appID == "" || appSecret == "" {
		return nil, errors.New("feishu requires credentials.appId and credentials.appSecret")
	}
	baseURL := lark.FeishuBaseUrl
	if strings.EqualFold(cfg.OptionString("domain", "feishu"), "lark") {
		baseURL = lark.LarkBaseUrl
	}
	cli := lark.NewClient(appID, appSecret, lark.WithOpenBaseUrl(baseURL))
	return &Adapter{
		cfg:       cfg.Clone(),
		appID:     appID,
		appSecret: appSecret,
		baseURL:   baseURL,
		client:    cli,
	}, nil
}

// Type returns "feishu".
func (a *Adapter) Type() string { return gateway.PlatformFeishu }

// Probe verifies AppID/AppSecret by fetching a tenant access token and bot info.
func (a *Adapter) Probe(ctx context.Context) error {
	resp, err := a.client.GetTenantAccessTokenBySelfBuiltApp(ctx, &larkcore.SelfBuiltTenantAccessTokenReq{
		AppID:     a.appID,
		AppSecret: a.appSecret,
	})
	if err != nil {
		return fmt.Errorf("feishu auth failed: %w", err)
	}
	if resp == nil || !resp.Success() {
		msg := "unknown error"
		if resp != nil {
			msg = fmt.Sprintf("code=%d msg=%s", resp.Code, resp.Msg)
		}
		return fmt.Errorf("feishu auth rejected: %s", msg)
	}
	if openID, infoErr := a.fetchBotOpenID(ctx, resp.TenantAccessToken); infoErr == nil && openID != "" {
		a.mu.Lock()
		a.botOpenID = openID
		a.mu.Unlock()
	}
	return nil
}

// Start runs the Feishu WebSocket event client until ctx is canceled.
func (a *Adapter) Start(ctx context.Context, onEvent gateway.EventHandler) error {
	// Best-effort fetch bot open_id for accurate group @mention matching.
	_ = a.Probe(ctx)

	eventDispatcher := dispatcher.NewEventDispatcher("", "").
		OnP2MessageReceiveV1(func(evCtx context.Context, event *larkim.P2MessageReceiveV1) error {
			msg, ok := a.parseMessageEvent(event)
			if !ok {
				return nil
			}
			onEvent(evCtx, gateway.InboundEvent{Message: msg})
			return nil
		}).
		OnP2CardActionTrigger(func(evCtx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
			act, ok := a.parseCardAction(event)
			if ok {
				onEvent(evCtx, gateway.InboundEvent{Action: act})
			}
			return &callback.CardActionTriggerResponse{
				Toast: &callback.Toast{
					Type:    "info",
					Content: "已提交处理",
				},
			}, nil
		})

	runCtx, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	a.wsCancel = cancel
	a.mu.Unlock()

	wsClient := larkws.NewClient(
		a.appID,
		a.appSecret,
		larkws.WithDomain(a.baseURL),
		larkws.WithEventHandler(eventDispatcher),
		larkws.WithAutoReconnect(true),
		larkws.WithLogLevel(larkcore.LogLevelWarn),
	)
	return wsClient.Start(runCtx)
}

// Stop cancels the running Feishu WebSocket client.
func (a *Adapter) Stop(_ context.Context) error {
	a.mu.Lock()
	cancel := a.wsCancel
	a.wsCancel = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// Reply sends a text or Markdown card reply to the inbound message.
func (a *Adapter) Reply(ctx context.Context, rc gateway.ReplyContext, msg gateway.OutgoingMessage) (gateway.MessageRef, error) {
	if msg.Markdown {
		title := msg.Title
		if title == "" {
			title = "PineCode"
		}
		return a.SendCard(ctx, rc, gateway.Card{
			Title:  title,
			Header: "blue",
			Body:   msg.Text,
		})
	}
	contentBytes, err := json.Marshal(map[string]string{"text": msg.Text})
	if err != nil {
		return gateway.MessageRef{}, err
	}
	if rc.MessageID != "" {
		return a.replyRaw(ctx, rc.MessageID, rc.ChatID, larkim.MsgTypeText, string(contentBytes))
	}
	return a.createRaw(ctx, rc.ChatID, larkim.MsgTypeText, string(contentBytes))
}

// Send proactively posts a message to a Feishu chat.
func (a *Adapter) Send(ctx context.Context, target gateway.Target, msg gateway.OutgoingMessage) (gateway.MessageRef, error) {
	if msg.Markdown {
		cardJSON, err := buildFeishuCardJSON(gateway.Card{
			Title:  fallbackTitle(msg.Title),
			Header: "blue",
			Body:   msg.Text,
		})
		if err != nil {
			return gateway.MessageRef{}, err
		}
		return a.createRaw(ctx, target.ChatID, larkim.MsgTypeInteractive, cardJSON)
	}
	contentBytes, err := json.Marshal(map[string]string{"text": msg.Text})
	if err != nil {
		return gateway.MessageRef{}, err
	}
	return a.createRaw(ctx, target.ChatID, larkim.MsgTypeText, string(contentBytes))
}

// SendCard sends a Feishu Card 2.0 interactive card as a reply or chat message.
func (a *Adapter) SendCard(ctx context.Context, rc gateway.ReplyContext, card gateway.Card) (gateway.MessageRef, error) {
	cardJSON, err := buildFeishuCardJSON(card)
	if err != nil {
		return gateway.MessageRef{}, err
	}
	if rc.MessageID != "" {
		return a.replyRaw(ctx, rc.MessageID, rc.ChatID, larkim.MsgTypeInteractive, cardJSON)
	}
	return a.createRaw(ctx, rc.ChatID, larkim.MsgTypeInteractive, cardJSON)
}

// UpdateCard patches an existing Feishu interactive card in place.
func (a *Adapter) UpdateCard(ctx context.Context, ref gateway.MessageRef, card gateway.Card) error {
	if ref.MessageID == "" {
		return errors.New("feishu update card requires messageID")
	}
	cardJSON, err := buildFeishuCardJSON(card)
	if err != nil {
		return err
	}
	req := larkim.NewPatchMessageReqBuilder().
		MessageId(ref.MessageID).
		Body(larkim.NewPatchMessageReqBodyBuilder().Content(cardJSON).Build()).
		Build()
	resp, err := a.client.Im.Message.Patch(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu patch message failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

// DownloadMedia downloads an image or file attachment from a Feishu message.
func (a *Adapter) DownloadMedia(ctx context.Context, att gateway.IncomingAttachment) ([]byte, string, error) {
	if att.MessageID == "" || att.FileKey == "" {
		return nil, "", errors.New("feishu media download requires messageID and fileKey")
	}
	resType := "image"
	if att.Kind == "file" {
		resType = "file"
	}
	req := larkim.NewGetMessageResourceReqBuilder().
		MessageId(att.MessageID).
		FileKey(att.FileKey).
		Type(resType).
		Build()
	resp, err := a.client.Im.MessageResource.Get(ctx, req)
	if err != nil {
		return nil, "", err
	}
	if !resp.Success() {
		return nil, "", fmt.Errorf("feishu download media failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	if resp.File == nil {
		return nil, "", errors.New("feishu media response had empty body")
	}
	data, err := io.ReadAll(io.LimitReader(resp.File, 15<<20))
	if err != nil {
		return nil, "", err
	}
	mimeType := http.DetectContentType(data)
	return data, mimeType, nil
}

func (a *Adapter) replyRaw(ctx context.Context, messageID, chatID, msgType, content string) (gateway.MessageRef, error) {
	req := larkim.NewReplyMessageReqBuilder().
		MessageId(messageID).
		Body(larkim.NewReplyMessageReqBodyBuilder().
			MsgType(msgType).
			Content(content).
			Build()).
		Build()
	resp, err := a.client.Im.Message.Reply(ctx, req)
	if err != nil {
		return gateway.MessageRef{}, err
	}
	if !resp.Success() {
		return gateway.MessageRef{}, fmt.Errorf("feishu reply failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	outID := ""
	if resp.Data != nil && resp.Data.MessageId != nil {
		outID = *resp.Data.MessageId
	}
	return gateway.MessageRef{MessageID: outID, ChatID: chatID}, nil
}

func (a *Adapter) createRaw(ctx context.Context, chatID, msgType, content string) (gateway.MessageRef, error) {
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType("chat_id").
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(chatID).
			MsgType(msgType).
			Content(content).
			Build()).
		Build()
	resp, err := a.client.Im.Message.Create(ctx, req)
	if err != nil {
		return gateway.MessageRef{}, err
	}
	if !resp.Success() {
		return gateway.MessageRef{}, fmt.Errorf("feishu send failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	outID := ""
	if resp.Data != nil && resp.Data.MessageId != nil {
		outID = *resp.Data.MessageId
	}
	return gateway.MessageRef{MessageID: outID, ChatID: chatID}, nil
}

func (a *Adapter) fetchBotOpenID(ctx context.Context, tenantToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/open-apis/bot/v3/info", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+tenantToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Code int `json:"code"`
		Bot  struct {
			OpenID string `json:"open_id"`
		} `json:"bot"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", err
	}
	if body.Code != 0 {
		return "", fmt.Errorf("bot/v3/info code=%d", body.Code)
	}
	return strings.TrimSpace(body.Bot.OpenID), nil
}

func (a *Adapter) parseMessageEvent(ev *larkim.P2MessageReceiveV1) (*gateway.IncomingMessage, bool) {
	if ev == nil || ev.Event == nil || ev.Event.Message == nil {
		return nil, false
	}
	// Ignore messages sent by bots themselves.
	if ev.Event.Sender != nil && ev.Event.Sender.SenderType != nil && *ev.Event.Sender.SenderType == "app" {
		return nil, false
	}

	m := ev.Event.Message
	msgID := derefStr(m.MessageId)
	chatID := derefStr(m.ChatId)
	chatType := derefStr(m.ChatType)
	msgType := derefStr(m.MessageType)
	rawContent := derefStr(m.Content)
	rootID := derefStr(m.RootId)

	userID := ""
	if ev.Event.Sender != nil && ev.Event.Sender.SenderId != nil {
		userID = derefStr(ev.Event.Sender.SenderId.OpenId)
		if userID == "" {
			userID = derefStr(ev.Event.Sender.SenderId.UserId)
		}
	}

	isGroup := chatType == "group"
	mentioned := !isGroup
	if isGroup && len(m.Mentions) > 0 {
		a.mu.Lock()
		botID := a.botOpenID
		a.mu.Unlock()
		for _, mention := range m.Mentions {
			if mention == nil {
				continue
			}
			if botID == "" {
				mentioned = true
				break
			}
			if mention.Id != nil && derefStr(mention.Id.OpenId) == botID {
				mentioned = true
				break
			}
		}
	}

	text, attachments := parseFeishuContent(msgType, rawContent, msgID)
	text = cleanFeishuText(text)
	if text == "" && len(attachments) == 0 {
		return nil, false
	}

	scopeKey := "dm:" + userID
	if isGroup {
		if a.cfg.OptionBool("threadMode", false) && rootID != "" {
			scopeKey = "thread:" + chatID + ":" + rootID
		} else {
			scopeKey = "group:" + chatID
		}
	}

	eventID := ""
	if ev.EventV2Base != nil && ev.EventV2Base.Header != nil {
		eventID = ev.EventV2Base.Header.EventID
	}

	return &gateway.IncomingMessage{
		EventID:     eventID,
		MessageID:   msgID,
		ScopeKey:    scopeKey,
		ChatID:      chatID,
		UserID:      userID,
		ThreadID:    rootID,
		IsGroup:     isGroup,
		Mentioned:   mentioned,
		Text:        text,
		Attachments: attachments,
		Reply: gateway.ReplyContext{
			ChannelID: a.cfg.ID,
			Platform:  gateway.PlatformFeishu,
			ScopeKey:  scopeKey,
			ChatID:    chatID,
			UserID:    userID,
			MessageID: msgID,
			ThreadID:  rootID,
			IsGroup:   isGroup,
		},
	}, true
}

func (a *Adapter) parseCardAction(ev *callback.CardActionTriggerEvent) (*gateway.ActionEvent, bool) {
	if ev == nil || ev.Event == nil || ev.Event.Action == nil {
		return nil, false
	}
	valMap := ev.Event.Action.Value
	if len(valMap) == 0 {
		return nil, false
	}
	actionID, _ := valMap["action_id"].(string)
	value, _ := valMap["value"].(string)
	if value == "" {
		return nil, false
	}
	userID := ""
	if ev.Event.Operator != nil {
		userID = ev.Event.Operator.OpenID
	}
	chatID := ""
	msgID := ""
	if ev.Event.Context != nil {
		chatID = ev.Event.Context.OpenChatID
		msgID = ev.Event.Context.OpenMessageID
	}
	eventID := ""
	if ev.EventV2Base != nil && ev.EventV2Base.Header != nil {
		eventID = ev.EventV2Base.Header.EventID
	}
	return &gateway.ActionEvent{
		EventID:   eventID,
		ActionID:  actionID,
		Value:     value,
		UserID:    userID,
		ChatID:    chatID,
		MessageID: msgID,
		Reply: gateway.ReplyContext{
			ChannelID: a.cfg.ID,
			Platform:  gateway.PlatformFeishu,
			ChatID:    chatID,
			UserID:    userID,
			MessageID: msgID,
		},
	}, true
}

func parseFeishuContent(msgType, raw, msgID string) (string, []gateway.IncomingAttachment) {
	switch msgType {
	case "text":
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err == nil {
			return payload.Text, nil
		}
	case "image":
		var payload struct {
			ImageKey string `json:"image_key"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err == nil && payload.ImageKey != "" {
			return "", []gateway.IncomingAttachment{{
				Kind:      "image",
				Name:      "feishu-image.png",
				MimeType:  "image/png",
				FileKey:   payload.ImageKey,
				MessageID: msgID,
			}}
		}
	case "post":
		var payload struct {
			Title   string `json:"title"`
			Content [][]struct {
				Tag      string `json:"tag"`
				Text     string `json:"text"`
				ImageKey string `json:"image_key"`
			} `json:"content"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err == nil {
			var sb strings.Builder
			var atts []gateway.IncomingAttachment
			if strings.TrimSpace(payload.Title) != "" {
				sb.WriteString(payload.Title)
				sb.WriteByte('\n')
			}
			for _, line := range payload.Content {
				for _, node := range line {
					switch node.Tag {
					case "text":
						sb.WriteString(node.Text)
					case "img":
						if node.ImageKey != "" {
							atts = append(atts, gateway.IncomingAttachment{
								Kind:      "image",
								Name:      "feishu-image.png",
								MimeType:  "image/png",
								FileKey:   node.ImageKey,
								MessageID: msgID,
							})
						}
					}
				}
				sb.WriteByte('\n')
			}
			return strings.TrimSpace(sb.String()), atts
		}
	}
	return "", nil
}

func cleanFeishuText(s string) string {
	return strings.TrimSpace(mentionTagPattern.ReplaceAllString(s, ""))
}

func buildFeishuCardJSON(card gateway.Card) (string, error) {
	template := card.Header
	switch template {
	case "blue", "orange", "green", "red", "grey":
	default:
		template = "blue"
	}

	elements := []map[string]any{
		{
			"tag":     "markdown",
			"content": card.Body,
		},
	}

	if len(card.Buttons) > 0 && !card.Disabled {
		cols := make([]map[string]any, 0, len(card.Buttons))
		for _, btn := range card.Buttons {
			btnType := "default"
			switch btn.Style {
			case "primary":
				btnType = "primary"
			case "danger":
				btnType = "danger"
			}
			cols = append(cols, map[string]any{
				"tag":            "column",
				"width":          "auto",
				"vertical_align": "center",
				"elements": []map[string]any{
					{
						"tag":  "button",
						"type": btnType,
						"text": map[string]any{
							"tag":     "plain_text",
							"content": btn.Label,
						},
						"value": map[string]any{
							"action_id": btn.ActionID,
							"value":     btn.Value,
						},
					},
				},
			})
		}
		elements = append(elements, map[string]any{
			"tag":                "column_set",
			"flex_mode":          "none",
			"background_style":   "default",
			"horizontal_spacing": "small",
			"columns":            cols,
		})
	}

	if strings.TrimSpace(card.Footer) != "" {
		elements = append(elements, map[string]any{
			"tag":     "markdown",
			"content": "<font color='grey'>" + card.Footer + "</font>",
		})
	}

	doc := map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"wide_screen_mode": true,
			"update_multi":     true,
		},
		"header": map[string]any{
			"template": template,
			"title": map[string]any{
				"tag":     "plain_text",
				"content": fallbackTitle(card.Title),
			},
		},
		"body": map[string]any{
			"elements": elements,
		},
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func fallbackTitle(t string) string {
	if strings.TrimSpace(t) == "" {
		return "PineCode"
	}
	return t
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
