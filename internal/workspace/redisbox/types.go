// Package redisbox wraps github.com/PaienNate/embed-redis-manager/redisui with
// dynamic connection CRUD, hot-swapped HTTP routing, and passwordless command
// execution for PineCode AI tools.
package redisbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
)

// AIPolicy controls what AI tools and MCP agents may execute on a Redis connection.
type AIPolicy string

const (
	AIPolicyReadOnly AIPolicy = "readonly"
	AIPolicyAskWrite AIPolicy = "ask-write"
	AIPolicyAllowAll AIPolicy = "allow-all"
	AIPolicyDeny     AIPolicy = "deny"
)

// Sentinel errors returned by redisbox operations.
var (
	ErrNotFound      = errors.New("redis connection not found")
	ErrInvalidInput  = errors.New("invalid redis connection input")
	ErrStoreNotReady = errors.New("redis store is not configured")
)

// Connection holds one managed Redis connection, including server-side
// credentials. Never serialize Password across external boundaries.
type Connection struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Addr               string   `json:"addr"`
	Username           string   `json:"username"`
	Password           string   `json:"-"`
	DB                 int      `json:"db"`
	UseTLS             bool     `json:"useTls"`
	InsecureSkipVerify bool     `json:"insecureSkipVerify"`
	AIPolicy           AIPolicy `json:"aiPolicy"`
	Note               string   `json:"note"`
	CreatedAt          int64    `json:"createdAt"`
	UpdatedAt          int64    `json:"updatedAt"`
}

// ConnectionView is the credential-safe projection exposed to UI and AI tools.
type ConnectionView struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Addr               string   `json:"addr"`
	Username           string   `json:"username"`
	HasPassword        bool     `json:"hasPassword"`
	DB                 int      `json:"db"`
	UseTLS             bool     `json:"useTls"`
	InsecureSkipVerify bool     `json:"insecureSkipVerify"`
	AIPolicy           AIPolicy `json:"aiPolicy"`
	Note               string   `json:"note"`
	CreatedAt          int64    `json:"createdAt"`
	UpdatedAt          int64    `json:"updatedAt"`
}

// UpdatePatch carries partial updates for an existing Redis connection.
type UpdatePatch struct {
	Name               *string
	Addr               *string
	Username           *string
	Password           *string
	ClearPassword      bool
	DB                 *int
	UseTLS             *bool
	InsecureSkipVerify *bool
	AIPolicy           *AIPolicy
	Note               *string
}

// View returns a credential-free projection of c.
func (c Connection) View() ConnectionView {
	return ConnectionView{
		ID:                 c.ID,
		Name:               c.Name,
		Addr:               c.Addr,
		Username:           c.Username,
		HasPassword:        c.Password != "",
		DB:                 c.EffectiveDB(),
		UseTLS:             c.UseTLS,
		InsecureSkipVerify: c.InsecureSkipVerify,
		AIPolicy:           c.EffectiveAIPolicy(),
		Note:               c.Note,
		CreatedAt:          c.CreatedAt,
		UpdatedAt:          c.UpdatedAt,
	}
}

// EffectiveDB clamps DB to >= 0.
func (c Connection) EffectiveDB() int {
	if c.DB < 0 {
		return 0
	}
	return c.DB
}

// EffectiveAIPolicy normalizes AIPolicy, defaulting to AIPolicyAskWrite.
func (c Connection) EffectiveAIPolicy() AIPolicy {
	return NormalizeAIPolicy(string(c.AIPolicy))
}

// NormalizeAIPolicy parses a policy string with safe default.
func NormalizeAIPolicy(raw string) AIPolicy {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(AIPolicyReadOnly):
		return AIPolicyReadOnly
	case string(AIPolicyAllowAll):
		return AIPolicyAllowAll
	case string(AIPolicyDeny):
		return AIPolicyDeny
	default:
		return AIPolicyAskWrite
	}
}

// Store persists managed Redis connections.
type Store interface {
	ListConnections(ctx context.Context) ([]Connection, error)
	GetConnection(ctx context.Context, id string) (Connection, error)
	SaveConnection(ctx context.Context, c Connection) error
	DeleteConnection(ctx context.Context, id string) error
}

// NewID generates a random connection identifier.
func NewID() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "redis-fallback"
	}
	return "redis-" + hex.EncodeToString(buf[:])
}
