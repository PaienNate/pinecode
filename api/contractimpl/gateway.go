package contractimpl

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/gateway"
	"auth/internal/gateway/platform/qqbot"
)

// GatewayBackend implements gateway.Backend on top of contractimpl.Deps so the
// IM gateway shares PineCode's exact session, event, model, and permission kernel.
type GatewayBackend struct {
	deps Deps
}

// NewGatewayBackend creates a gateway.Backend backed by d.
func NewGatewayBackend(d Deps) *GatewayBackend {
	return &GatewayBackend{deps: d}
}

// DefaultDirectory returns the server's default working directory.
func (b *GatewayBackend) DefaultDirectory() string {
	return b.deps.Directory
}

// CreateSession opens a new PineCode session in the given directory.
func (b *GatewayBackend) CreateSession(_ context.Context, directory, title, modelRef string) (gateway.SessionSummary, error) {
	req := &contract.SessionCreateRequest{
		Body: contract.SessionCreateRequestBody{},
	}
	if strings.TrimSpace(directory) != "" {
		req.Body.Location = &contract.LocationPublicRef{Directory: contract.AbsolutePath(directory)}
	}
	if strings.TrimSpace(title) != "" {
		t := strings.TrimSpace(title)
		req.Body.Title = &t
	}
	if prov, mod, ok := strings.Cut(strings.TrimSpace(modelRef), "/"); ok && prov != "" && mod != "" {
		req.Body.Model = &contract.ModelRef{
			ProviderID: contract.ProviderID(prov),
			ID:         mod,
		}
	}
	raw, err := b.deps.sessionCreate(req)
	if err != nil {
		return gateway.SessionSummary{}, err
	}
	resp, ok := raw.(*contract.SessionCreateResponse)
	if !ok {
		return gateway.SessionSummary{}, errors.New("unexpected session.create response")
	}
	return sessionSummaryFromDTO(resp.Body.Data), nil
}

// GetSession fetches one session by ID.
func (b *GatewayBackend) GetSession(_ context.Context, sessionID string) (gateway.SessionSummary, bool, error) {
	raw, err := b.deps.sessionGet(&contract.SessionGetRequest{SessionID: contract.SessionID(sessionID)})
	if err != nil {
		var statusErr huma.StatusError
		if errors.As(err, &statusErr) && statusErr.GetStatus() == 404 {
			return gateway.SessionSummary{}, false, nil
		}
		return gateway.SessionSummary{}, false, err
	}
	resp, ok := raw.(*contract.SessionGetResponse)
	if !ok {
		return gateway.SessionSummary{}, false, nil
	}
	return sessionSummaryFromDTO(resp.Body.Data), true, nil
}

// ListSessions lists recent sessions in directory.
func (b *GatewayBackend) ListSessions(_ context.Context, directory string, limit int) ([]gateway.SessionSummary, error) {
	req := &contract.SessionListRequest{
		Directory: contract.AbsolutePath(directory),
		ParentID:  "null",
		Archived:  "false",
	}
	if limit > 0 {
		req.Limit = strconv.Itoa(limit)
	}
	raw, err := b.deps.sessionList(req)
	if err != nil {
		return nil, err
	}
	resp, ok := raw.(*contract.SessionListResponse)
	if !ok {
		return nil, nil
	}
	out := make([]gateway.SessionSummary, 0, len(resp.Body.Data))
	for _, item := range resp.Body.Data {
		out = append(out, sessionSummaryFromDTO(item))
	}
	return out, nil
}

// SendPrompt submits a user message (plus optional image/file attachments as data URIs) to a session.
func (b *GatewayBackend) SendPrompt(ctx context.Context, sessionID, text string, attachments []gateway.PromptAttachment) error {
	files := make([]contract.PromptInputFileAttachment, 0, len(attachments))
	for _, att := range attachments {
		if len(att.Data) == 0 {
			continue
		}
		mimeType := strings.TrimSpace(att.MimeType)
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		name := att.Name
		uri := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(att.Data)
		files = append(files, contract.PromptInputFileAttachment{
			Name: &name,
			URI:  uri,
		})
	}
	_, err := b.deps.sessionPrompt(ctx, &contract.SessionPromptRequest{
		SessionID: contract.SessionID(sessionID),
		Body: contract.SessionPromptRequestBody{
			Text:  text,
			Files: files,
		},
	})
	return err
}

// InterruptSession aborts the live run of sessionID.
func (b *GatewayBackend) InterruptSession(ctx context.Context, sessionID string) error {
	_, err := b.deps.sessionInterrupt(ctx, &contract.SessionInterruptRequest{
		SessionID: contract.SessionID(sessionID),
	})
	return err
}

// SwitchModel changes the active provider/model on a session.
func (b *GatewayBackend) SwitchModel(_ context.Context, sessionID, providerID, modelID string) error {
	_, err := b.deps.sessionSwitchModel(&contract.SessionSwitchModelRequest{
		SessionID: contract.SessionID(sessionID),
		Body: contract.SessionSwitchModelRequestBody{
			Model: contract.ModelRef{
				ProviderID: contract.ProviderID(providerID),
				ID:         modelID,
			},
		},
	})
	return err
}

// ListModels returns available models from configured providers.
func (b *GatewayBackend) ListModels(_ context.Context) ([]gateway.ModelOption, error) {
	raw, err := b.deps.modelList(&contract.ModelListRequest{})
	if err != nil {
		return nil, err
	}
	resp, ok := raw.(*contract.ModelListResponse)
	if !ok {
		return nil, nil
	}
	out := make([]gateway.ModelOption, 0, len(resp.Body.Data))
	for _, item := range resp.Body.Data {
		out = append(out, gateway.ModelOption{
			ProviderID: string(item.ProviderID),
			ModelID:    item.ModelID,
			Label:      item.Name,
		})
	}
	return out, nil
}

// ReplyPermission resolves a pending permission request on sessionID.
func (b *GatewayBackend) ReplyPermission(_ context.Context, sessionID, requestID, decision string) error {
	_, err := b.deps.sessionPermissionReply(&contract.SessionPermissionReplyRequest{
		SessionID: contract.SessionID(sessionID),
		RequestID: contract.PermissionID(requestID),
		Body: contract.SessionPermissionReplyRequestBody{
			Decision: contract.PermissionReply(decision),
		},
	})
	return err
}

// PendingPermissions lists waiting permission requests for sessionID.
func (b *GatewayBackend) PendingPermissions(sessionID string) []gateway.PermissionPrompt {
	pending := permissions.Pending(sessionID)
	out := make([]gateway.PermissionPrompt, 0, len(pending))
	for _, item := range pending {
		out = append(out, gateway.PermissionPrompt{
			ID:        item.ID,
			SessionID: item.SessionID,
			Action:    item.Action,
			Resources: item.Resources,
			Message:   item.Message,
		})
	}
	return out
}

// SubscribeEvents subscribes to PineCode's in-process SSE event hub.
func (b *GatewayBackend) SubscribeEvents() (<-chan map[string]any, func()) {
	return contract.SubscribeEvents()
}

// PublishStatusChanged broadcasts IM channel state changes to connected Web UI clients.
func (b *GatewayBackend) PublishStatusChanged(status gateway.ChannelStatus) {
	contract.PublishTypedEvent("gateway.status.changed", map[string]any{
		"channelID":      status.ChannelID,
		"platform":       status.Platform,
		"state":          status.State,
		"lastError":      status.LastError,
		"connectedAt":    status.ConnectedAt,
		"updatedAt":      status.UpdatedAt,
		"activeBindings": status.ActiveBindings,
	})
}

func sessionSummaryFromDTO(info contract.SessionInfo) gateway.SessionSummary {
	model := ""
	if info.Model != nil {
		model = string(info.Model.ProviderID) + "/" + info.Model.ID
	}
	title := ""
	if info.Title != nil {
		title = *info.Title
	}
	return gateway.SessionSummary{
		ID:        string(info.ID),
		Title:     title,
		Directory: string(info.Location.Directory),
		Model:     model,
		UpdatedAt: int64(info.Time.Updated),
	}
}

func (d Deps) requireGateway() (*gateway.Manager, error) {
	if d.Gateway == nil {
		return nil, huma.Error503ServiceUnavailable("IM gateway is not initialized")
	}
	return d.Gateway, nil
}

func (d Deps) gatewayChannelList() (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	channels, statuses, err := mgr.ListChannels()
	if err != nil {
		return nil, err
	}
	out := &contract.GatewayChannelListResponse{}
	out.Body.Data = make([]contract.GatewayChannelInfo, 0, len(channels))
	for _, ch := range channels {
		out.Body.Data = append(out.Body.Data, gatewayChannelDTO(ch, statuses[ch.ID]))
	}
	return out, nil
}

func (d Deps) gatewayChannelCreate(req *contract.GatewayChannelCreateRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	body := req.Body
	if err := d.applyQQBindTask(&body.Platform, &body.AppID, &body.AppSecret, body.QQBindTaskID); err != nil {
		return nil, err
	}
	cfg := channelConfigFromWriteBody(body)
	created, st, err := mgr.CreateChannel(cfg)
	if err != nil {
		return nil, mapGatewayError(err)
	}
	out := &contract.GatewayChannelResponse{}
	out.Body.Data = gatewayChannelDTO(*created, st)
	return out, nil
}

func (d Deps) gatewayChannelUpdate(req *contract.GatewayChannelUpdateRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	body := req.Body
	if err := d.applyQQBindTask(&body.Platform, &body.AppID, &body.AppSecret, body.QQBindTaskID); err != nil {
		return nil, err
	}
	patch := channelConfigFromWriteBody(body)
	updated, st, err := mgr.UpdateChannel(req.ChannelID, patch)
	if err != nil {
		return nil, mapGatewayError(err)
	}
	out := &contract.GatewayChannelResponse{}
	out.Body.Data = gatewayChannelDTO(*updated, st)
	return out, nil
}

func (d Deps) gatewayChannelDelete(req *contract.GatewayChannelDeleteRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	if err := mgr.DeleteChannel(req.ChannelID); err != nil {
		return nil, mapGatewayError(err)
	}
	return &contract.GatewayEmptyResponse{}, nil
}

func (d Deps) gatewayChannelStart(req *contract.GatewayChannelActionRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	st, err := mgr.StartChannel(req.ChannelID)
	if err != nil {
		return nil, mapGatewayError(err)
	}
	out := &contract.GatewayChannelStatusResponse{}
	out.Body.Data = gatewayStatusDTO(st)
	return out, nil
}

func (d Deps) gatewayChannelStop(req *contract.GatewayChannelActionRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	st, err := mgr.StopChannel(req.ChannelID)
	if err != nil {
		return nil, mapGatewayError(err)
	}
	out := &contract.GatewayChannelStatusResponse{}
	out.Body.Data = gatewayStatusDTO(st)
	return out, nil
}

func (d Deps) gatewayChannelTest(ctx context.Context, req *contract.GatewayChannelTestRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	body := req.Body
	if err := d.applyQQBindTask(&body.Platform, &body.AppID, &body.AppSecret, body.QQBindTaskID); err != nil {
		return nil, err
	}
	var draft *gateway.ChannelConfig
	if body.Platform != "" || body.AppID != "" || body.AppSecret != "" || body.Options != nil {
		creds := credentialsForPlatform(body.Platform, body.AppID, body.AppSecret)
		draft = &gateway.ChannelConfig{
			Name:        "probe",
			Platform:    body.Platform,
			Credentials: creds,
			Options:     body.Options,
		}
	}
	out := &contract.GatewayChannelTestResponse{}
	if testErr := mgr.TestChannel(ctx, body.ChannelID, draft); testErr != nil {
		out.Body.Data = contract.GatewayChannelTestResult{
			OK:      false,
			Message: testErr.Error(),
		}
		return out, nil //nolint:nilerr // probe errors are surfaced in response body as ok=false
	}
	out.Body.Data = contract.GatewayChannelTestResult{
		OK:      true,
		Message: "连接测试成功",
	}
	return out, nil
}

func (d Deps) gatewayChannelShare(ctx context.Context, req *contract.GatewayChannelActionRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	shareURL, err := mgr.GenerateShareLink(ctx, req.ChannelID)
	if err != nil {
		return nil, mapGatewayError(err)
	}
	qrImg, err := qqbot.EncodeQRDataURL(shareURL)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	out := &contract.GatewayChannelShareResponse{}
	out.Body.Data = contract.GatewayChannelShareInfo{
		URL:     shareURL,
		QRImage: qrImg,
	}
	return out, nil
}

func (d Deps) gatewayQQQRCreate(ctx context.Context) (any, error) {
	if d.QQQRBind == nil {
		return nil, huma.Error503ServiceUnavailable("QQ QR bind service is not initialized")
	}
	task, err := d.QQQRBind.CreateTask(ctx)
	if err != nil {
		return nil, huma.Error502BadGateway(err.Error())
	}
	out := &contract.GatewayQQQRCreateResponse{}
	out.Body.Data = contract.GatewayQQQRTask{
		TaskID:     task.TaskID,
		ConnectURL: task.ConnectURL,
		QRImage:    task.QRImage,
		Status:     task.Status,
	}
	return out, nil
}

func (d Deps) gatewayQQQRPoll(ctx context.Context, req *contract.GatewayQQQRPollRequest) (any, error) {
	if d.QQQRBind == nil {
		return nil, huma.Error503ServiceUnavailable("QQ QR bind service is not initialized")
	}
	res, err := d.QQQRBind.PollTask(ctx, req.TaskID)
	if err != nil {
		return nil, huma.Error502BadGateway(err.Error())
	}
	out := &contract.GatewayQQQRPollResponse{}
	out.Body.Data = contract.GatewayQQQRPollResult{
		TaskID:    res.TaskID,
		Status:    res.Status,
		AppID:     res.AppID,
		HasSecret: res.HasSecret,
		Message:   res.Message,
	}
	return out, nil
}

func (d Deps) applyQQBindTask(platform, appID, appSecret *string, taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil
	}
	if d.QQQRBind == nil {
		return huma.Error503ServiceUnavailable("QQ QR bind service is not initialized")
	}
	resolvedID, resolvedSecret, ok := d.QQQRBind.ResolveCredentials(taskID)
	if !ok {
		return huma.Error400BadRequest("QQ 扫码绑定任务未完成或已过期，请重新扫码")
	}
	if *platform == "" {
		*platform = gateway.PlatformQQBot
	}
	*appID = resolvedID
	*appSecret = resolvedSecret
	return nil
}

func (d Deps) gatewayBindingList(req *contract.GatewayBindingListRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	bindings, err := mgr.ListBindings(req.ChannelID)
	if err != nil {
		return nil, err
	}
	channels, _, _ := mgr.ListChannels()
	chMap := make(map[string]gateway.ChannelConfig, len(channels))
	for _, ch := range channels {
		chMap[ch.ID] = ch
	}

	out := &contract.GatewayBindingListResponse{}
	out.Body.Data = make([]contract.GatewayBindingInfo, 0, len(bindings))
	for _, b := range bindings {
		ch := chMap[b.ChannelID]
		plat := ch.Platform
		if plat == "" {
			plat = gateway.PlatformFeishu
		}
		out.Body.Data = append(out.Body.Data, contract.GatewayBindingInfo{
			ID:                       b.ID,
			ChannelID:                b.ChannelID,
			ChannelName:              ch.Name,
			Platform:                 plat,
			ScopeKey:                 b.ScopeKey,
			ChatID:                   b.ChatID,
			UserID:                   b.UserID,
			ChatTitle:                b.ChatTitle,
			SessionID:                b.SessionID,
			Directory:                b.Directory,
			PermissionPolicyOverride: b.PermissionPolicyOverride,
			LastActiveAt:             b.LastActiveAt,
		})
	}
	return out, nil
}

func (d Deps) gatewayBindingDelete(req *contract.GatewayBindingDeleteRequest) (any, error) {
	mgr, err := d.requireGateway()
	if err != nil {
		return nil, err
	}
	if err := mgr.DeleteBinding(req.BindingID); err != nil {
		return nil, mapGatewayError(err)
	}
	return &contract.GatewayEmptyResponse{}, nil
}

func channelConfigFromWriteBody(body contract.GatewayChannelWriteBody) gateway.ChannelConfig {
	return gateway.ChannelConfig{
		Name:             body.Name,
		Platform:         body.Platform,
		Enabled:          body.Enabled,
		Credentials:      credentialsForPlatform(body.Platform, body.AppID, body.AppSecret),
		Options:          body.Options,
		DefaultDirectory: body.DefaultDirectory,
		DefaultModel:     body.DefaultModel,
		PermissionPolicy: body.PermissionPolicy,
		GroupPolicy:      body.GroupPolicy,
		AllowFrom:        body.AllowFrom,
	}
}

func credentialsForPlatform(platform, appID, appSecret string) map[string]string {
	creds := map[string]string{}
	if strings.EqualFold(strings.TrimSpace(platform), gateway.PlatformDingTalk) {
		if strings.TrimSpace(appID) != "" {
			creds["clientId"] = strings.TrimSpace(appID)
		}
		if strings.TrimSpace(appSecret) != "" {
			creds["clientSecret"] = strings.TrimSpace(appSecret)
		}
		return creds
	}
	if strings.TrimSpace(appID) != "" {
		creds["appId"] = strings.TrimSpace(appID)
	}
	if strings.TrimSpace(appSecret) != "" {
		creds["appSecret"] = strings.TrimSpace(appSecret)
	}
	return creds
}

func extractPublicCredentials(cfg gateway.ChannelConfig) (appID string, hasSecret bool) {
	if cfg.Platform == gateway.PlatformDingTalk {
		appID = cfg.Credentials["clientId"]
		if appID == "" {
			appID = cfg.Credentials["appKey"]
		}
		hasSecret = strings.TrimSpace(cfg.Credentials["clientSecret"]) != "" || strings.TrimSpace(cfg.Credentials["appSecret"]) != ""
		return appID, hasSecret
	}
	appID = cfg.Credentials["appId"]
	hasSecret = strings.TrimSpace(cfg.Credentials["appSecret"]) != ""
	return appID, hasSecret
}

func gatewayChannelDTO(cfg gateway.ChannelConfig, st gateway.ChannelStatus) contract.GatewayChannelInfo {
	appID, hasSecret := extractPublicCredentials(cfg)
	webhookPath := ""
	if cfg.Platform == gateway.PlatformQQBot {
		webhookPath = fmt.Sprintf("/api/gateway/webhook/qqbot/%s", cfg.ID)
	}
	if st.ChannelID == "" {
		st = gateway.ChannelStatus{
			ChannelID: cfg.ID,
			Platform:  cfg.Platform,
			State:     gateway.StateStopped,
			UpdatedAt: cfg.TimeUpdated,
		}
	}
	return contract.GatewayChannelInfo{
		ID:               cfg.ID,
		Name:             cfg.Name,
		Platform:         cfg.Platform,
		Enabled:          cfg.Enabled,
		AppID:            appID,
		HasSecret:        hasSecret,
		Options:          cfg.Options,
		DefaultDirectory: cfg.DefaultDirectory,
		DefaultModel:     cfg.DefaultModel,
		PermissionPolicy: cfg.PermissionPolicy,
		GroupPolicy:      cfg.GroupPolicy,
		AllowFrom:        cfg.AllowFrom,
		WebhookPath:      webhookPath,
		Status:           gatewayStatusDTO(st),
		TimeCreated:      cfg.TimeCreated,
		TimeUpdated:      cfg.TimeUpdated,
	}
}

func gatewayStatusDTO(st gateway.ChannelStatus) contract.GatewayChannelStatusInfo {
	return contract.GatewayChannelStatusInfo{
		ChannelID:      st.ChannelID,
		Platform:       st.Platform,
		State:          st.State,
		LastError:      st.LastError,
		ConnectedAt:    st.ConnectedAt,
		UpdatedAt:      st.UpdatedAt,
		ActiveBindings: st.ActiveBindings,
	}
}

func mapGatewayError(err error) error {
	switch {
	case errors.Is(err, gateway.ErrChannelNotFound), errors.Is(err, gateway.ErrBindingNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, gateway.ErrInvalidConfig), errors.Is(err, gateway.ErrUnsupportedPlatform), errors.Is(err, gateway.ErrShareNotSupported):
		return huma.Error400BadRequest(err.Error())
	default:
		return huma.Error500InternalServerError(err.Error())
	}
}
