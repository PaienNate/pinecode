// Package serveui is the notification-area control of `PineCode`.
//
// It is deliberately small: the server keeps running whether or not a tray can
// be shown, so this package owns only the icon, the folder chooser and the
// three rows that open the page, open a project and stop the process. A
// platform without a tray, or a session without an interactive desktop, gets a
// no-op Start.
package servetray

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net"
	"net/url"
	"strings"
)

// ToolboxState reports which built-in workspace tools should appear in the
// system tray's Toolbox submenu.
type ToolboxState struct {
	SSH   bool
	Redis bool
	MQTT  bool
}

// Options is what the tray needs from the process that serves.
type Options struct {
	// URL is the web UI's root, for example http://127.0.0.1:12345/.
	URL string
	// Version is shown in the tray tooltip when non-empty.
	Version string
	// AutoOpenUI opens URL automatically once the server starts listening
	// (suppressed when launched with --hide-ui, such as at Windows login).
	AutoOpenUI bool
	// Home is the agent home the context-menu command must carry when the
	// server was started with --home. Empty means the default home.
	Home string
	// RecentFolders are the workspaces of this home's recent chats, newest
	// first. The tray lists the first few under Open project.
	RecentFolders []string
	// OpenURL hands an address to the machine's browser.
	OpenURL func(string) error
	// DesktopMode reports whether tray launches should open PineCode in
	// standalone Chromium app-window mode. Nil hides the tray toggle.
	DesktopMode func() bool
	// SetDesktopMode persists a tray toggle of DesktopMode.
	SetDesktopMode func(bool) error
	// Toolbox reports the initial enabled state of built-in toolbox apps
	// (SSH / Redis / MQTT) shown under the tray's Toolbox submenu.
	Toolbox func() ToolboxState
	// NewSession creates a chat in a folder and answers its session id. The
	// tray opens that session's page, which is the workspace the operator
	// picked.
	NewSession func(folder string) (string, error)
	// Quit ends the serve run. The tray calls it for Exit; the process stops
	// through its ordinary supervisor shutdown.
	Quit func()
	// Log receives tray failures; nil discards them.
	Log *slog.Logger
}

// sessionURL is the page of one chat under the web UI root.
func sessionURL(baseURL, sessionID string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	sessionID = strings.TrimSpace(sessionID)
	if baseURL == "" || sessionID == "" {
		return baseURL
	}
	return baseURL + "/server/" + base64.RawURLEncoding.EncodeToString([]byte(baseURL)) + "/session/" + url.PathEscape(sessionID)
}

// SessionURL is the page of one chat under the web UI root, for the command
// the Explorer entry runs.
func SessionURL(baseURL, sessionID string) string { return sessionURL(baseURL, sessionID) }

// ToolboxURL returns the standalone page URL for a built-in toolbox app
// (e.g. "ssh", "redis", "mqtt") under the web UI root.
func ToolboxURL(baseURL, slug string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	slug = strings.Trim(strings.TrimSpace(slug), "/")
	if baseURL == "" || slug == "" {
		return baseURL
	}
	return baseURL + "/" + slug
}

// Available reports whether this build has a serve tray. The caller checks it
// before reading the session store for recent workspaces, so a Linux server
// does not pay for a menu it can never draw.
func Available() bool { return platformAvailable() }

// Run shows the tray and runs serve beside it. On Windows the systray message
// loop must own the calling goroutine, so the caller must be main and serve
// runs in a goroutine. Platforms without a tray simply run serve on the calling
// goroutine. The server is the product, the icon is a convenience: a tray that
// cannot be shown leaves serve running.
func Run(ctx context.Context, opts Options, serve func(context.Context) error) error {
	if opts.URL == "" || !Available() {
		return serve(ctx)
	}
	return runPlatformTray(ctx, opts, serve)
}

// SyncDesktopMode updates the live tray checkbox when Desktop Mode is toggled
// from outside the tray (for example, the Web Settings page). No-op when no
// tray is active.
func SyncDesktopMode(enabled bool) { syncPlatformDesktopMode(enabled) }

// SyncToolbox updates the live tray Toolbox submenu items when built-in skills
// are toggled from the Web Settings page. No-op when no tray is active.
func SyncToolbox(state ToolboxState) { syncPlatformToolbox(state) }

// BrowserURL returns the HTTP origin for a bound server, using loopback for wildcard listeners.
func BrowserURL(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); host == "" || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(host, port)}
	return u.String()
}
