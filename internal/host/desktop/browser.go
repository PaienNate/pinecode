// Package desktop discovers installed Chromium-family browsers and launches
// PineCode in a dedicated application window (`--app=<url>`) with an isolated
// browser profile, without requiring Electron, Tauri, or CGO.
package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"auth/internal/host/platform"
)

const (
	// WindowClass is passed to Chromium via --class so Linux/desktop taskbars
	// group the app window under PineCode rather than the user's daily browser.
	WindowClass = "pinecode-desktop"

	// firstWindowSize sets a sensible landscape window size on the first launch
	// of a fresh profile; subsequent launches remember the user's window bounds.
	firstWindowSize = "1280,820"

	// contentSettingAllow is Chromium's CONTENT_SETTING_ALLOW preference value.
	contentSettingAllow = 1
)

// ErrNoBrowser is returned when no Chromium-family browser can be located.
var ErrNoBrowser = errors.New("desktop: no Chromium-family browser found")

// BrowserOption describes a detected or configured Chromium-family browser.
type BrowserOption struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type browserCandidate struct {
	name string
	path string
}

// DetectBrowsers scans the host for installed Chromium-family browsers and
// returns them in preference order, deduplicated by resolved path.
func DetectBrowsers() []BrowserOption {
	candidates := platformCandidates()
	out := make([]BrowserOption, 0, len(candidates))
	seen := make(map[string]bool, len(candidates))

	for _, cand := range candidates {
		resolved, err := resolveExecutable(cand.path)
		if err != nil {
			continue
		}
		key := dedupeKey(resolved)
		if seen[key] {
			continue
		}
		seen[key] = true
		name := strings.TrimSpace(cand.name)
		if name == "" {
			name = friendlyBrowserName(resolved)
		}
		out = append(out, BrowserOption{
			Name: name,
			Path: resolved,
		})
	}
	return out
}

// ResolveBrowser resolves an explicit browser path/command name when preferred
// is non-empty, or selects the first detected Chromium-family browser when
// preferred is empty.
func ResolveBrowser(preferred string) (BrowserOption, error) {
	preferred = strings.TrimSpace(preferred)
	if preferred != "" {
		resolved, err := resolveExecutable(preferred)
		if err != nil {
			return BrowserOption{}, fmt.Errorf("desktop: browser %q is not a valid executable: %w", preferred, err)
		}
		return BrowserOption{
			Name: friendlyBrowserName(resolved),
			Path: resolved,
		}, nil
	}

	detected := DetectBrowsers()
	if len(detected) == 0 {
		return BrowserOption{}, ErrNoBrowser
	}
	return detected[0], nil
}

// OpenApp launches targetURL in a standalone Chromium-family application window
// using an isolated user-data-dir under profileRoot.
func OpenApp(targetURL, preferredBrowser, profileRoot string) error {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return errors.New("desktop: target URL is required")
	}

	browser, err := ResolveBrowser(preferredBrowser)
	if err != nil {
		return err
	}

	root := strings.TrimSpace(profileRoot)
	if root == "" {
		if abs, absErr := filepath.Abs(filepath.Join("data", "desktop")); absErr == nil {
			root = abs
		} else {
			root = filepath.Join(os.TempDir(), "pinecode-desktop")
		}
	}
	profileDir := filepath.Join(root, "profiles", profileSlug(browser.Path))

	fresh, err := seedProfile(profileDir, windowOrigin(targetURL))
	if err != nil {
		slog.Default().Warn("desktop: failed to seed browser profile preferences", "dir", profileDir, "error", err)
	}

	args := browserArgs(targetURL, profileDir, fresh)
	cmd := exec.Command(browser.Path, args...) // #nosec G204 -- browser path is resolved from detected Chromium installations or user's own config
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("desktop: launch %s: %w", browser.Path, err)
	}
	// Release the child process so the tray does not keep zombie processes.
	go func() { _ = cmd.Wait() }()
	return nil
}

// OpenURL opens targetURL in Chromium app mode when desktopMode is enabled,
// falling back gracefully to the system default browser if launching app mode
// fails.
func OpenURL(targetURL string, desktopMode bool, preferredBrowser, profileRoot string) error {
	if !desktopMode {
		return platform.OpenBrowser(targetURL)
	}
	if err := OpenApp(targetURL, preferredBrowser, profileRoot); err != nil {
		slog.Default().Warn("desktop: app-mode launch failed, falling back to default browser", "browser", preferredBrowser, "error", err)
		return platform.OpenBrowser(targetURL)
	}
	return nil
}

func browserArgs(targetURL, profileDir string, fresh bool) []string {
	args := []string{
		"--app=" + targetURL,
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--class=" + WindowClass,
	}
	if fresh {
		args = append(args, "--window-size="+firstWindowSize)
	}
	return args
}

func resolveExecutable(candidate string) (string, error) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return "", errors.New("empty path")
	}
	if strings.ContainsRune(candidate, filepath.Separator) || strings.ContainsRune(candidate, '/') {
		info, err := os.Stat(candidate) // #nosec G703 -- operator-configured or detected local browser executable path
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			return "", fmt.Errorf("%s is a directory", candidate)
		}
		if abs, err := filepath.Abs(candidate); err == nil {
			return abs, nil
		}
		return candidate, nil
	}
	found, err := exec.LookPath(candidate)
	if err != nil {
		return "", err
	}
	if abs, err := filepath.Abs(found); err == nil {
		return abs, nil
	}
	return found, nil
}

func dedupeKey(path string) string {
	cleaned := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = resolved
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func profileSlug(browserPath string) string {
	base := browserPath
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, filepath.Ext(base))
	cleaned := make([]rune, 0, len(base))
	for _, r := range strings.ToLower(base) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			cleaned = append(cleaned, r)
		default:
			cleaned = append(cleaned, '-')
		}
	}
	out := strings.Trim(string(cleaned), "-")
	if out == "" {
		return "browser"
	}
	return out
}

func friendlyBrowserName(browserPath string) string {
	lower := strings.ToLower(browserPath)
	switch {
	case strings.Contains(lower, "chrome canary"):
		return "Google Chrome Canary"
	case strings.Contains(lower, "google-chrome") || strings.Contains(lower, "google\\chrome") || strings.Contains(lower, "google chrome"):
		return "Google Chrome"
	case strings.Contains(lower, "msedge") || strings.Contains(lower, "microsoft-edge") || strings.Contains(lower, "microsoft edge"):
		return "Microsoft Edge"
	case strings.Contains(lower, "brave"):
		return "Brave Browser"
	case strings.Contains(lower, "vivaldi"):
		return "Vivaldi"
	case strings.Contains(lower, "chromium"):
		return "Chromium"
	case strings.Contains(lower, "yandex"):
		return "Yandex Browser"
	case strings.Contains(lower, "opera"):
		return "Opera"
	default:
		return strings.TrimSuffix(filepath.Base(browserPath), filepath.Ext(browserPath))
	}
}

func windowOrigin(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

// seedProfile initializes a fresh Chromium profile with sensible preferences
// (disabling the automatic translate bubble and pre-allowing notifications for
// this origin). Existing profiles are never modified.
func seedProfile(profileDir, origin string) (fresh bool, err error) {
	dir := filepath.Join(profileDir, "Default")
	prefsPath := filepath.Join(dir, "Preferences")
	if _, statErr := os.Stat(prefsPath); statErr == nil {
		return false, nil
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return false, statErr
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return true, err
	}

	prefs := map[string]any{
		"translate": map[string]any{
			"enabled": false,
		},
	}
	if origin != "" {
		prefs["profile"] = map[string]any{
			"content_settings": map[string]any{
				"exceptions": map[string]any{
					"notifications": map[string]any{
						origin + ",*": map[string]any{
							"setting": contentSettingAllow,
						},
					},
				},
			},
		}
	}

	raw, err := json.Marshal(prefs)
	if err != nil {
		return true, err
	}
	if err := os.WriteFile(prefsPath, raw, 0o600); err != nil {
		return true, err
	}
	return true, nil
}
