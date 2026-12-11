package gateway

import (
	"context"
	"net/http"
)

// EventHandler receives normalized inbound messages and card actions from a Platform.
type EventHandler func(ctx context.Context, ev InboundEvent)

// Platform is the minimal contract every IM platform adapter implements.
// Optional capabilities (editing, interactive cards, media download, webhooks)
// are discovered via type assertion on the companion interfaces below.
type Platform interface {
	Type() string
	Start(ctx context.Context, onEvent EventHandler) error
	Stop(ctx context.Context) error
	Reply(ctx context.Context, rc ReplyContext, msg OutgoingMessage) (MessageRef, error)
	Send(ctx context.Context, target Target, msg OutgoingMessage) (MessageRef, error)
	Probe(ctx context.Context) error
}

// MessageUpdater is an optional capability for platforms that can edit sent messages in place.
type MessageUpdater interface {
	UpdateMessage(ctx context.Context, ref MessageRef, msg OutgoingMessage) error
}

// CardSender is an optional capability for platforms that support interactive rich cards.
type CardSender interface {
	SendCard(ctx context.Context, rc ReplyContext, card Card) (MessageRef, error)
	UpdateCard(ctx context.Context, ref MessageRef, card Card) error
}

// MediaDownloader is an optional capability for platforms that fetch inbound images/files.
type MediaDownloader interface {
	DownloadMedia(ctx context.Context, att IncomingAttachment) ([]byte, string, error)
}

// WebhookReceiver is an optional capability for platforms that also accept HTTP callbacks
// (for example, QQ Official Bot in Webhook mode).
type WebhookReceiver interface {
	HandleWebhook(w http.ResponseWriter, r *http.Request)
}

// ShareLinkGenerator is an optional capability for platforms that can mint a bot invite/chat URL
// (used to render a scannable QR code in the management UI).
type ShareLinkGenerator interface {
	GenerateShareLink(ctx context.Context) (string, error)
}

// Store persists gateway channels and chat-to-session bindings.
type Store interface {
	ListChannels() ([]ChannelConfig, error)
	GetChannel(id string) (*ChannelConfig, error)
	CreateChannel(cfg *ChannelConfig) error
	UpdateChannel(cfg *ChannelConfig) error
	DeleteChannel(id string) error

	ListBindings(channelID string) ([]Binding, error)
	GetBinding(channelID, scopeKey string) (*Binding, error)
	GetBindingBySession(sessionID string) ([]Binding, error)
	UpsertBinding(b *Binding) error
	DeleteBinding(id string) error
	DeleteBindingsByChannel(channelID string) error
}

// Backend bridges gateway operations into PineCode's existing session, event, and permission kernel.
type Backend interface {
	DefaultDirectory() string
	CreateSession(ctx context.Context, directory, title, modelRef string) (SessionSummary, error)
	GetSession(ctx context.Context, sessionID string) (SessionSummary, bool, error)
	ListSessions(ctx context.Context, directory string, limit int) ([]SessionSummary, error)
	SendPrompt(ctx context.Context, sessionID, text string, attachments []PromptAttachment) error
	InterruptSession(ctx context.Context, sessionID string) error
	SwitchModel(ctx context.Context, sessionID, providerID, modelID string) error
	ListModels(ctx context.Context) ([]ModelOption, error)
	ReplyPermission(ctx context.Context, sessionID, requestID, decision string) error
	PendingPermissions(sessionID string) []PermissionPrompt
	SubscribeEvents() (<-chan map[string]any, func())
	PublishStatusChanged(status ChannelStatus)
}
