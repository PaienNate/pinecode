// Package sshbox provides a standalone, pure-Go SSH workspace engine with
// folder/host management, connection pooling, proxy/jump-host dialing, SFTP
// browsing and streaming transfer, interactive PTY shell sessions, and
// lightweight agentless remote monitoring.
//
// It deliberately imports zero PineCode-specific application packages so it can
// be extracted into an independent product without refactoring.
package sshbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
)

// AuthType selects how an SSH host authenticates.
type AuthType string

const (
	AuthPassword AuthType = "password"
	AuthKey      AuthType = "key"
)

// ProxyType selects how the TCP connection to an SSH host is established.
type ProxyType string

const (
	ProxyNone   ProxyType = "none"
	ProxySOCKS5 ProxyType = "socks5"
	ProxyHTTP   ProxyType = "http"
	ProxyJump   ProxyType = "jump"
)

// AIPolicy controls what AI tools and MCP agents may execute on a host.
type AIPolicy string

const (
	AIPolicyReadOnly AIPolicy = "readonly"
	AIPolicyAskWrite AIPolicy = "ask-write"
	AIPolicyAllowAll AIPolicy = "allow-all"
	AIPolicyDeny     AIPolicy = "deny"
)

// ShellStatus reports the lifecycle state of an interactive SSH shell tab.
type ShellStatus string

const (
	ShellRunning ShellStatus = "running"
	ShellExited  ShellStatus = "exited"
	ShellClosed  ShellStatus = "closed"
)

// ShellEventKind discriminates events streamed from a ShellSession.
type ShellEventKind int

const (
	EventData ShellEventKind = iota + 1
	EventCWD
	EventExit
)

// Sentinel errors returned by sshbox operations.
var (
	ErrNotFound        = errors.New("ssh resource not found")
	ErrInvalidInput    = errors.New("invalid ssh input")
	ErrHostKeyMismatch = errors.New("ssh host key fingerprint mismatch")
	ErrProxyCycle      = errors.New("ssh jump host proxy cycle detected")
	ErrShellClosed     = errors.New("ssh shell session closed")
	ErrStoreNotReady   = errors.New("ssh store is not configured")
)

// Folder organizes SSH hosts into a multi-level tree.
type Folder struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ParentID  string `json:"parentId"`
	SortOrder int    `json:"sortOrder"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// Host holds one SSH host configuration, including server-side credentials.
// Call Redacted() before returning host records across any external boundary.
type Host struct {
	ID              string    `json:"id"`
	FolderID        string    `json:"folderId"`
	Name            string    `json:"name"`
	Host            string    `json:"host"`
	Port            int       `json:"port"`
	Username        string    `json:"username"`
	AuthType        AuthType  `json:"authType"`
	Password        string    `json:"-"`
	PrivateKey      string    `json:"-"`
	Passphrase      string    `json:"-"`
	ProxyType       ProxyType `json:"proxyType"`
	ProxyHost       string    `json:"proxyHost"`
	ProxyPort       int       `json:"proxyPort"`
	ProxyUser       string    `json:"proxyUser"`
	ProxyPass       string    `json:"-"`
	JumpHostID      string    `json:"jumpHostId"`
	Note            string    `json:"note"`
	AIPolicy        AIPolicy  `json:"aiPolicy"`
	HostFingerprint string    `json:"hostFingerprint"`
	LastConnectedAt int64     `json:"lastConnectedAt"`
	CreatedAt       int64     `json:"createdAt"`
	UpdatedAt       int64     `json:"updatedAt"`
}

// HostView is the credential-safe representation exposed to UI clients and AI tools.
type HostView struct {
	ID              string    `json:"id"`
	FolderID        string    `json:"folderId"`
	Name            string    `json:"name"`
	Host            string    `json:"host"`
	Port            int       `json:"port"`
	Username        string    `json:"username"`
	AuthType        AuthType  `json:"authType"`
	HasPassword     bool      `json:"hasPassword"`
	HasPrivateKey   bool      `json:"hasPrivateKey"`
	HasPassphrase   bool      `json:"hasPassphrase"`
	ProxyType       ProxyType `json:"proxyType"`
	ProxyHost       string    `json:"proxyHost"`
	ProxyPort       int       `json:"proxyPort"`
	ProxyUser       string    `json:"proxyUser"`
	HasProxyPass    bool      `json:"hasProxyPass"`
	JumpHostID      string    `json:"jumpHostId"`
	Note            string    `json:"note"`
	AIPolicy        AIPolicy  `json:"aiPolicy"`
	HostFingerprint string    `json:"hostFingerprint"`
	LastConnectedAt int64     `json:"lastConnectedAt"`
	CreatedAt       int64     `json:"createdAt"`
	UpdatedAt       int64     `json:"updatedAt"`
	Connected       bool      `json:"connected"`
}

// View produces a credential-free projection of h.
func (h Host) View(connected bool) HostView {
	return HostView{
		ID:              h.ID,
		FolderID:        h.FolderID,
		Name:            h.Name,
		Host:            h.Host,
		Port:            h.EffectivePort(),
		Username:        h.Username,
		AuthType:        h.EffectiveAuthType(),
		HasPassword:     h.Password != "",
		HasPrivateKey:   h.PrivateKey != "",
		HasPassphrase:   h.Passphrase != "",
		ProxyType:       h.EffectiveProxyType(),
		ProxyHost:       h.ProxyHost,
		ProxyPort:       h.ProxyPort,
		ProxyUser:       h.ProxyUser,
		HasProxyPass:    h.ProxyPass != "",
		JumpHostID:      h.JumpHostID,
		Note:            h.Note,
		AIPolicy:        h.EffectiveAIPolicy(),
		HostFingerprint: h.HostFingerprint,
		LastConnectedAt: h.LastConnectedAt,
		CreatedAt:       h.CreatedAt,
		UpdatedAt:       h.UpdatedAt,
		Connected:       connected,
	}
}

// EffectivePort returns the TCP port, defaulting to 22.
func (h Host) EffectivePort() int {
	if h.Port <= 0 || h.Port > 65535 {
		return 22
	}
	return h.Port
}

// EffectiveAuthType normalizes the authentication mode.
func (h Host) EffectiveAuthType() AuthType {
	switch strings.ToLower(strings.TrimSpace(string(h.AuthType))) {
	case string(AuthKey):
		return AuthKey
	default:
		return AuthPassword
	}
}

// EffectiveProxyType normalizes the proxy mode.
func (h Host) EffectiveProxyType() ProxyType {
	switch strings.ToLower(strings.TrimSpace(string(h.ProxyType))) {
	case string(ProxySOCKS5):
		return ProxySOCKS5
	case string(ProxyHTTP):
		return ProxyHTTP
	case string(ProxyJump):
		return ProxyJump
	default:
		return ProxyNone
	}
}

// EffectiveAIPolicy normalizes the AI execution policy, defaulting to ask-write.
func (h Host) EffectiveAIPolicy() AIPolicy {
	switch strings.ToLower(strings.TrimSpace(string(h.AIPolicy))) {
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

// HostInput carries create/update fields for an SSH host. Blank secret fields on
// update preserve existing stored secrets unless the corresponding Clear* flag
// is true.
type HostInput struct {
	FolderID        string
	Name            string
	Host            string
	Port            int
	Username        string
	AuthType        AuthType
	Password        string
	ClearPassword   bool
	PrivateKey      string
	ClearPrivateKey bool
	Passphrase      string
	ClearPassphrase bool
	ProxyType       ProxyType
	ProxyHost       string
	ProxyPort       int
	ProxyUser       string
	ProxyPass       string
	ClearProxyPass  bool
	JumpHostID      string
	Note            string
	AIPolicy        AIPolicy
	ResetHostKey    bool
}

// Store persists SSH folders and hosts. Any backend (SQLite, Postgres, JSON
// file) can implement this interface to host sshbox standalone.
type Store interface {
	ListFolders(ctx context.Context) ([]Folder, error)
	GetFolder(ctx context.Context, id string) (Folder, error)
	SaveFolder(ctx context.Context, folder Folder) error
	DeleteFolder(ctx context.Context, id string) error

	ListHosts(ctx context.Context) ([]Host, error)
	GetHost(ctx context.Context, id string) (Host, error)
	SaveHost(ctx context.Context, host Host) error
	DeleteHost(ctx context.Context, id string) error
	UpdateHostFingerprint(ctx context.Context, id, fingerprint string) error
	UpdateHostLastConnected(ctx context.Context, id string, ts int64) error
}

// FileEntry represents one remote SFTP directory entry with full MobaXterm
// metadata (mode string, size, mtime, owner, group).
type FileEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDir       bool   `json:"isDir"`
	IsSymlink   bool   `json:"isSymlink"`
	Size        int64  `json:"size"`
	ModTime     int64  `json:"modTime"`
	Mode        string `json:"mode"`
	Permissions uint32 `json:"permissions"`
	Owner       string `json:"owner"`
	Group       string `json:"group"`
	UID         uint32 `json:"uid"`
	GID         uint32 `json:"gid"`
}

// DirListing is the resolved SFTP directory response.
type DirListing struct {
	Path    string      `json:"path"`
	Parent  string      `json:"parent"`
	Home    string      `json:"home"`
	Entries []FileEntry `json:"entries"`
}

// ProcessInfo describes one top remote process (CPU, memory, command) sampled
// alongside host metrics.
type ProcessInfo struct {
	PID        int     `json:"pid"`
	User       string  `json:"user"`
	CPUPercent float64 `json:"cpuPercent"`
	MemPercent float64 `json:"memPercent"`
	RSSBytes   int64   `json:"rssBytes"`
	Command    string  `json:"command"`
}

// Metrics is one remote monitoring snapshot sampled over the existing SSH
// connection without installing a remote agent.
type Metrics struct {
	Timestamp        int64         `json:"timestamp"`
	LatencyMS        int64         `json:"latencyMs"`
	Hostname         string        `json:"hostname"`
	OS               string        `json:"os"`
	UptimeSec        int64         `json:"uptimeSec"`
	Load1            float64       `json:"load1"`
	Load5            float64       `json:"load5"`
	Load15           float64       `json:"load15"`
	CPUPercent       float64       `json:"cpuPercent"`
	CPUCores         int           `json:"cpuCores"`
	MemTotalBytes    int64         `json:"memTotalBytes"`
	MemUsedBytes     int64         `json:"memUsedBytes"`
	SwapTotalBytes   int64         `json:"swapTotalBytes"`
	SwapUsedBytes    int64         `json:"swapUsedBytes"`
	DiskMount        string        `json:"diskMount"`
	DiskTotalBytes   int64         `json:"diskTotalBytes"`
	DiskUsedBytes    int64         `json:"diskUsedBytes"`
	NetRxBytesPerSec float64       `json:"netRxBytesPerSec"`
	NetTxBytesPerSec float64       `json:"netTxBytesPerSec"`
	Processes        []ProcessInfo `json:"processes"`
}

// RawMetricsSample carries raw monotonic counters from the previous sample so
// CPU% and network throughput bytes/sec can be computed accurately across ticks.
type RawMetricsSample struct {
	SampledAt int64
	CPUTotal  uint64
	CPUIdle   uint64
	NetRx     uint64
	NetTx     uint64
	Valid     bool
}

// ExecResult holds the result of a single non-interactive SSH command.
type ExecResult struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exitCode"`
	DurationMS int64  `json:"durationMs"`
	Truncated  bool   `json:"truncated"`
}

// TestResult describes an SSH connectivity probe.
type TestResult struct {
	OK            bool   `json:"ok"`
	LatencyMS     int64  `json:"latencyMs"`
	ServerVersion string `json:"serverVersion,omitempty"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	Error         string `json:"error,omitempty"`
}

// ShellSnapshot captures the observable state of an interactive SSH shell tab.
type ShellSnapshot struct {
	ID        string      `json:"id"`
	HostID    string      `json:"hostId"`
	HostName  string      `json:"hostName"`
	Title     string      `json:"title"`
	Cols      int         `json:"cols"`
	Rows      int         `json:"rows"`
	CWD       string      `json:"cwd"`
	Status    ShellStatus `json:"status"`
	ExitCode  int         `json:"exitCode"`
	CreatedAt int64       `json:"createdAt"`
}

// ShellEvent is broadcast to connected WebSocket subscribers of a shell tab.
type ShellEvent struct {
	Kind     ShellEventKind
	Data     []byte
	CWD      string
	ExitCode int
}

// newID generates a prefixed random identifier without external dependencies.
func newID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}
