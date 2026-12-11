package gateway

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

// Supported IM platform identifiers.
const (
	PlatformFeishu   = "feishu"
	PlatformDingTalk = "dingtalk"
	PlatformQQBot    = "qqbot"
)

// Permission policies for IM-triggered turns.
const (
	PermPolicyAsk  = "ask"
	PermPolicyAuto = "auto"
)

// Group chat trigger policies.
const (
	GroupPolicyMention  = "mention"
	GroupPolicyAll      = "all"
	GroupPolicyDisabled = "disabled"
)

// Channel runtime connection states.
const (
	StateStopped    = "stopped"
	StateConnecting = "connecting"
	StateConnected  = "connected"
	StateError      = "error"
)

// Sentinel errors returned by gateway operations.
var (
	ErrChannelNotFound     = errors.New("gateway channel not found")
	ErrBindingNotFound     = errors.New("gateway binding not found")
	ErrUnsupportedPlatform = errors.New("unsupported gateway platform")
	ErrInvalidConfig       = errors.New("invalid gateway channel config")
	ErrWebhookNotSupported = errors.New("gateway channel does not accept webhooks")
	ErrShareNotSupported   = errors.New("gateway channel does not support share QR links")
)

// ChannelConfig stores the persisted configuration of one IM bot channel.
type ChannelConfig struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Platform         string            `json:"platform"`
	Enabled          bool              `json:"enabled"`
	Credentials      map[string]string `json:"credentials"`
	Options          map[string]any    `json:"options"`
	DefaultDirectory string            `json:"defaultDirectory"`
	DefaultModel     string            `json:"defaultModel"`
	PermissionPolicy string            `json:"permissionPolicy"`
	GroupPolicy      string            `json:"groupPolicy"`
	AllowFrom        []string          `json:"allowFrom"`
	TimeCreated      int64             `json:"timeCreated"`
	TimeUpdated      int64             `json:"timeUpdated"`
}

// Normalized returns a copy with defaults populated and whitespace trimmed.
func (c ChannelConfig) Normalized() ChannelConfig {
	out := c.Clone()
	out.Name = strings.TrimSpace(out.Name)
	out.Platform = strings.ToLower(strings.TrimSpace(out.Platform))
	out.DefaultDirectory = strings.TrimSpace(out.DefaultDirectory)
	out.DefaultModel = strings.TrimSpace(out.DefaultModel)
	out.PermissionPolicy = strings.ToLower(strings.TrimSpace(out.PermissionPolicy))
	if out.PermissionPolicy != PermPolicyAuto {
		out.PermissionPolicy = PermPolicyAsk
	}
	out.GroupPolicy = strings.ToLower(strings.TrimSpace(out.GroupPolicy))
	switch out.GroupPolicy {
	case GroupPolicyAll, GroupPolicyDisabled:
	default:
		out.GroupPolicy = GroupPolicyMention
	}
	if out.Credentials == nil {
		out.Credentials = map[string]string{}
	}
	if out.Options == nil {
		out.Options = map[string]any{}
	}
	cleaned := make([]string, 0, len(out.AllowFrom))
	for _, entry := range out.AllowFrom {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if len(cleaned) == 0 {
		cleaned = []string{"*"}
	}
	out.AllowFrom = cleaned
	return out
}

// Clone returns a deep copy of the configuration.
func (c ChannelConfig) Clone() ChannelConfig {
	out := c
	out.Credentials = maps.Clone(c.Credentials)
	out.Options = maps.Clone(c.Options)
	out.AllowFrom = slices.Clone(c.AllowFrom)
	return out
}

// OptionString returns a trimmed string option or fallback.
func (c ChannelConfig) OptionString(key, fallback string) string {
	if c.Options == nil {
		return fallback
	}
	raw, ok := c.Options[key]
	if !ok || raw == nil {
		return fallback
	}
	if s, ok := raw.(string); ok {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			return trimmed
		}
	}
	return fallback
}

// OptionBool returns a boolean option or fallback.
func (c ChannelConfig) OptionBool(key string, fallback bool) bool {
	if c.Options == nil {
		return fallback
	}
	raw, ok := c.Options[key]
	if !ok || raw == nil {
		return fallback
	}
	if b, ok := raw.(bool); ok {
		return b
	}
	return fallback
}

// IsAllowed checks whether a user or chat ID is permitted by AllowFrom.
func (c ChannelConfig) IsAllowed(userID, chatID string) bool {
	if len(c.AllowFrom) == 0 {
		return true
	}
	for _, entry := range c.AllowFrom {
		if entry == "*" {
			return true
		}
		if entry != "" && (entry == userID || entry == chatID) {
			return true
		}
	}
	return false
}

// ChannelStatus describes the live connection state of one channel.
type ChannelStatus struct {
	ChannelID      string `json:"channelID"`
	Platform       string `json:"platform"`
	State          string `json:"state"`
	LastError      string `json:"lastError,omitempty"`
	ConnectedAt    int64  `json:"connectedAt,omitempty"`
	UpdatedAt      int64  `json:"updatedAt"`
	ActiveBindings int    `json:"activeBindings"`
}

// Binding maps an IM chat scope to a PineCode session.
type Binding struct {
	ID                       string `json:"id"`
	ChannelID                string `json:"channelID"`
	ScopeKey                 string `json:"scopeKey"`
	ChatID                   string `json:"chatID"`
	UserID                   string `json:"userID"`
	ChatTitle                string `json:"chatTitle"`
	SessionID                string `json:"sessionID"`
	Directory                string `json:"directory"`
	PermissionPolicyOverride string `json:"permissionPolicyOverride,omitempty"`
	LastActiveAt             int64  `json:"lastActiveAt"`
}

// ReplyContext carries the platform metadata needed to reply inside an IM thread/chat.
type ReplyContext struct {
	ChannelID string            `json:"channelID"`
	Platform  string            `json:"platform"`
	ScopeKey  string            `json:"scopeKey"`
	ChatID    string            `json:"chatID"`
	UserID    string            `json:"userID"`
	MessageID string            `json:"messageID"`
	ThreadID  string            `json:"threadID,omitempty"`
	IsGroup   bool              `json:"isGroup"`
	Extra     map[string]string `json:"extra,omitempty"`
}

// Clone returns a copy of ReplyContext with cloned Extra map.
func (rc ReplyContext) Clone() ReplyContext {
	out := rc
	out.Extra = maps.Clone(rc.Extra)
	return out
}

// Target identifies a destination chat for proactive Send calls.
type Target struct {
	ChatID   string            `json:"chatID"`
	UserID   string            `json:"userID"`
	ThreadID string            `json:"threadID,omitempty"`
	IsGroup  bool              `json:"isGroup"`
	Extra    map[string]string `json:"extra,omitempty"`
}

// IncomingAttachment represents an image or file attached to an IM message.
type IncomingAttachment struct {
	Kind      string            `json:"kind"` // "image" | "file"
	Name      string            `json:"name"`
	MimeType  string            `json:"mimeType"`
	URL       string            `json:"url,omitempty"`
	FileKey   string            `json:"fileKey,omitempty"`
	MessageID string            `json:"messageID,omitempty"`
	Data      []byte            `json:"-"`
	Extra     map[string]string `json:"extra,omitempty"`
}

// IncomingMessage is a normalized user message delivered by a platform adapter.
type IncomingMessage struct {
	EventID     string               `json:"eventID"`
	MessageID   string               `json:"messageID"`
	ScopeKey    string               `json:"scopeKey"`
	ChatID      string               `json:"chatID"`
	ChatTitle   string               `json:"chatTitle,omitempty"`
	UserID      string               `json:"userID"`
	UserName    string               `json:"userName,omitempty"`
	ThreadID    string               `json:"threadID,omitempty"`
	IsGroup     bool                 `json:"isGroup"`
	Mentioned   bool                 `json:"mentioned"`
	Text        string               `json:"text"`
	Attachments []IncomingAttachment `json:"attachments,omitempty"`
	Reply       ReplyContext         `json:"reply"`
}

// ActionEvent is a normalized interactive button callback delivered by a platform adapter.
type ActionEvent struct {
	EventID   string       `json:"eventID"`
	ActionID  string       `json:"actionID"`
	Value     string       `json:"value"`
	UserID    string       `json:"userID"`
	ChatID    string       `json:"chatID"`
	MessageID string       `json:"messageID"`
	Reply     ReplyContext `json:"reply"`
}

// InboundEvent wraps either a normalized message or an interactive button callback.
type InboundEvent struct {
	Message *IncomingMessage
	Action  *ActionEvent
}

// OutgoingMessage is a plain or Markdown message sent back to an IM platform.
type OutgoingMessage struct {
	Text     string
	Markdown bool
	Title    string
}

// MessageRef identifies a sent message/card so platforms supporting updates can patch it.
type MessageRef struct {
	MessageID string
	ChatID    string
	Extra     map[string]string
}

// CardButton describes one interactive action button on a card.
type CardButton struct {
	Label    string // Display label
	ActionID string // Logical action name, e.g. "permission"
	Value    string // Encoded payload, e.g. "perm:<sessionID>:<requestID>:once"
	Style    string // "primary" | "default" | "danger"
}

// Card is a platform-neutral interactive card rendered by CardSender adapters.
type Card struct {
	Title    string
	Header   string // "blue" | "orange" | "green" | "red" | "grey"
	Body     string // Markdown body
	Footer   string
	Buttons  []CardButton
	Disabled bool
}

// SessionSummary is a compact view of a PineCode session used by gateway commands.
type SessionSummary struct {
	ID        string
	Title     string
	Directory string
	Model     string
	UpdatedAt int64
}

// PromptAttachment is a file/image attachment forwarded to PineCode's session.prompt.
type PromptAttachment struct {
	Name     string
	MimeType string
	Data     []byte
}

// ModelOption represents one selectable provider/model pair.
type ModelOption struct {
	ProviderID string
	ModelID    string
	Label      string
}

// PermissionPrompt describes a pending PineCode permission request.
type PermissionPrompt struct {
	ID        string
	SessionID string
	Action    string
	Resources []string
	Message   string
}
