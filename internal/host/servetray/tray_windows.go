//go:build windows

package servetray

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fy0/systray"
	"github.com/kardianos/service"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"auth/internal/host/platform"
)

// The mark of the serve tray: blue ground, white 派恩.
//
//go:embed assets/pine-tray.ico
var trayIcon []byte

const maxRecentFolders = 6

func recentFolders(folders []string) []string {
	out := make([]string, 0, maxRecentFolders)
	seen := make(map[string]bool, len(folders))
	for _, raw := range folders {
		folder := strings.TrimSpace(raw)
		if folder == "" || !filepath.IsAbs(folder) {
			continue
		}
		folder = filepath.Clean(folder)
		key := strings.ToLower(folder)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, folder)
		if len(out) == maxRecentFolders {
			break
		}
	}
	return out
}

func folderLabel(folder string) string {
	folder = filepath.Clean(folder)
	parent, name := filepath.Split(folder)
	if name == "" {
		name = folder
	}
	above := filepath.Base(filepath.Clean(parent))
	if above != "" && above != "." && above != string(filepath.Separator) {
		name = above + "/" + name
	}
	return strings.ReplaceAll(strings.ReplaceAll(name, "\n", " "), "\r", " ")
}

var (
	desktopModeMu   sync.Mutex
	desktopModeItem *systray.MenuItem

	toolboxMu    sync.Mutex
	toolboxGroup *systray.MenuItem
	toolboxSSH   *systray.MenuItem
	toolboxRedis *systray.MenuItem
	toolboxMQTT  *systray.MenuItem
)

func setDesktopModeMenuItem(item *systray.MenuItem) {
	desktopModeMu.Lock()
	desktopModeItem = item
	desktopModeMu.Unlock()
}

func setToolboxMenuItems(group, sshItem, redisItem, mqttItem *systray.MenuItem) {
	toolboxMu.Lock()
	toolboxGroup = group
	toolboxSSH = sshItem
	toolboxRedis = redisItem
	toolboxMQTT = mqttItem
	toolboxMu.Unlock()
}

func syncPlatformToolbox(state ToolboxState) {
	toolboxMu.Lock()
	group := toolboxGroup
	sshItem := toolboxSSH
	redisItem := toolboxRedis
	mqttItem := toolboxMQTT
	toolboxMu.Unlock()
	if group == nil {
		return
	}
	if sshItem != nil {
		if state.SSH {
			sshItem.Show()
		} else {
			sshItem.Hide()
		}
	}
	if redisItem != nil {
		if state.Redis {
			redisItem.Show()
		} else {
			redisItem.Hide()
		}
	}
	if mqttItem != nil {
		if state.MQTT {
			mqttItem.Show()
		} else {
			mqttItem.Hide()
		}
	}
	if state.SSH || state.Redis || state.MQTT {
		group.Show()
	} else {
		group.Hide()
	}
}

func syncPlatformDesktopMode(enabled bool) {
	desktopModeMu.Lock()
	item := desktopModeItem
	desktopModeMu.Unlock()
	if item == nil {
		return
	}
	if enabled {
		item.Check()
	} else {
		item.Uncheck()
	}
}

func platformAvailable() bool {
	var session uint32
	return service.Interactive() && windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) == nil && session != 0
}

type serveTray struct {
	opts Options
	log  *slog.Logger
	// opening serialises the folder chooser and the session it creates. Two
	// clicks on a recent row must not create two chats while one dialog is
	// still open.
	opening sync.Mutex
	// readyCh is closed once the notification icon and its menu exist. The
	// caller uses it to tell a tray that started from one that could not.
	readyCh   chan struct{}
	readyOnce sync.Once
}

// runPlatformTray starts the Windows notification-area icon on the calling
// goroutine. The systray message loop owns this OS thread: running it in a
// goroutine makes Shell_NotifyIcon fail silently on Windows, which is why the
// old Start implementation left the server up without an icon. The server runs
// beside the tray, and a tray that cannot be shown leaves it running.
func runPlatformTray(ctx context.Context, opts Options, serve func(context.Context) error) error {
	if strings.TrimSpace(opts.URL) == "" {
		return serve(ctx)
	}
	t := &serveTray{
		opts:    opts,
		log:     logger(opts.Log),
		readyCh: make(chan struct{}),
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- serve(runCtx)
		select {
		case <-t.readyCh:
			systray.Quit()
		case <-runCtx.Done():
		}
	}()
	go func() {
		<-runCtx.Done()
		systray.Quit()
	}()

	systray.Run(t.readyTray, func() {
		setDesktopModeMenuItem(nil)
		setToolboxMenuItems(nil, nil, nil, nil)
		releaseSingleInstanceMutex()
	})

	// A tray that never became ready failed to initialise. The server is
	// already running: leave it alone until its own context ends instead of
	// cancelling it just because the icon could not be shown.
	select {
	case <-t.readyCh:
		cancel()
	default:
	}
	return <-done
}

func (t *serveTray) readyTray() {
	t.ready()
	t.readyOnce.Do(func() { close(t.readyCh) })
}

func logger(l *slog.Logger) *slog.Logger {
	if l != nil {
		return l
	}
	return slog.New(slog.DiscardHandler)
}

func (t *serveTray) tooltipText() string {
	label := "PineCode"
	if v := strings.TrimSpace(t.opts.Version); v != "" {
		label += " " + v
	}
	if u, err := url.Parse(strings.TrimSpace(t.opts.URL)); err == nil && u.Port() != "" {
		return fmt.Sprintf("%s (端口 %s)", label, u.Port())
	}
	return label + " 后台服务"
}

func (t *serveTray) ready() {
	systray.SetIcon(trayIcon)
	systray.SetTooltip(t.tooltipText())

	openPage := systray.AddMenuItem("打开页面", "在浏览器或桌面窗口中打开 PineCode")
	openAppDir := systray.AddMenuItem("打开程序目录", "在资源管理器中打开 PineCode 所在目录")
	var desktopMode *systray.MenuItem
	if t.opts.DesktopMode != nil && t.opts.SetDesktopMode != nil {
		desktopMode = systray.AddMenuItemCheckbox(
			"桌面模式",
			"使用 Chromium 独立应用窗口打开 PineCode",
			t.opts.DesktopMode(),
		)
		setDesktopModeMenuItem(desktopMode)
	}
	openProject := systray.AddMenuItem("打开项目", "选择一个项目目录并打开工作区")
	chooseFolder := openProject.AddSubMenuItem("选择文件夹…", "浏览本机目录")
	recent := recentFolders(t.opts.RecentFolders)
	for _, folder := range recent {
		item := openProject.AddSubMenuItem(folderLabel(folder), folder)
		go t.loopProject(item, folder)
	}
	toolboxMenu := systray.AddMenuItem("工具箱", "快速打开内置工具工作区")
	sshToolItem := toolboxMenu.AddSubMenuItem("SSH 终端", "在新窗口打开内置 SSH 终端与 SFTP 工作区")
	redisToolItem := toolboxMenu.AddSubMenuItem("Redis 客户端", "在新窗口打开内置 Redis 客户端")
	mqttToolItem := toolboxMenu.AddSubMenuItem("MQTT 客户端", "在新窗口打开内置 MQTT 客户端")
	setToolboxMenuItems(toolboxMenu, sshToolItem, redisToolItem, mqttToolItem)
	if t.opts.Toolbox != nil {
		syncPlatformToolbox(t.opts.Toolbox())
	} else {
		syncPlatformToolbox(ToolboxState{SSH: true})
	}
	var contextMenu *systray.MenuItem
	if t.opts.Home != "" {
		contextMenu = systray.AddMenuItemCheckbox(
			"注册右键菜单",
			"在资源管理器中显示“用 PineCode 打开”",
			contextMenuEnabled(t.opts.Home),
		)
	}
	autoStart := systray.AddMenuItemCheckbox("开机自启动", "登录 Windows 时自动在后台启动 PineCode", autostartEnabled())
	var showConsole *systray.MenuItem
	if setConsoleVisible(false) {
		showConsole = systray.AddMenuItemCheckbox("显示终端窗口", "显示或隐藏终端窗口", false)
	}
	systray.AddSeparator()
	quit := systray.AddMenuItem("退出", "停止 PineCode 后台服务")

	go func() {
		for range openPage.ClickedCh {
			t.open(t.opts.URL)
		}
	}()
	go func() {
		for range openAppDir.ClickedCh {
			if exe, err := os.Executable(); err == nil {
				if _, revErr := platform.RevealPath(filepath.Dir(exe)); revErr != nil {
					t.fail("无法打开程序目录", revErr)
				}
			}
		}
	}()
	if desktopMode != nil {
		go func() {
			for range desktopMode.ClickedCh {
				enable := !desktopMode.Checked()
				if err := t.opts.SetDesktopMode(enable); err != nil {
					t.fail("桌面模式设置失败", err)
					continue
				}
				if enable {
					desktopMode.Check()
				} else {
					desktopMode.Uncheck()
				}
			}
		}()
	}
	go t.loopProject(chooseFolder, "")
	go func() {
		for range sshToolItem.ClickedCh {
			t.open(ToolboxURL(t.opts.URL, "ssh"))
		}
	}()
	go func() {
		for range redisToolItem.ClickedCh {
			t.open(ToolboxURL(t.opts.URL, "redis"))
		}
	}()
	go func() {
		for range mqttToolItem.ClickedCh {
			t.open(ToolboxURL(t.opts.URL, "mqtt"))
		}
	}()
	if contextMenu != nil {
		go func() {
			for range contextMenu.ClickedCh {
				enable := !contextMenu.Checked()
				if err := setContextMenu(enable, t.opts.Home); err != nil {
					t.fail("资源管理器右键菜单设置失败", err)
					continue
				}
				if enable {
					contextMenu.Check()
				} else {
					contextMenu.Uncheck()
				}
			}
		}()
	}
	go func() {
		for range autoStart.ClickedCh {
			enable := !autoStart.Checked()
			if err := setAutostart(enable); err != nil {
				t.fail("开机自启动设置失败", err)
				continue
			}
			if enable {
				autoStart.Check()
			} else {
				autoStart.Uncheck()
			}
		}
	}()
	if showConsole != nil {
		go func() {
			for range showConsole.ClickedCh {
				if showConsole.Checked() {
					setConsoleVisible(false)
					showConsole.Uncheck()
				} else {
					setConsoleVisible(true)
					showConsole.Check()
				}
			}
		}()
	}
	go func() {
		for range quit.ClickedCh {
			t.quit()
			return
		}
	}()
	if t.opts.AutoOpenUI {
		go t.autoOpenWhenReady()
	}
	t.log.Info("serve tray ready", "recent_workspaces", len(recent))
}

func (t *serveTray) autoOpenWhenReady() {
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, t.opts.URL, nil)
		if err != nil {
			return
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < http.StatusInternalServerError {
				t.open(t.opts.URL)
				return
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (t *serveTray) loopProject(item *systray.MenuItem, folder string) {
	for range item.ClickedCh {
		t.openProject(folder)
	}
}

func (t *serveTray) openProject(folder string) {
	t.opening.Lock()
	defer t.opening.Unlock()

	folder = strings.TrimSpace(folder)
	if folder == "" {
		var err error
		folder, err = platform.PickDirectory("选择项目目录")
		if err != nil {
			t.fail("选择项目目录失败", err)
			return
		}
		if folder == "" {
			return // the operator cancelled
		}
	}
	if t.opts.NewSession == nil {
		t.open(t.opts.URL)
		return
	}
	id, err := t.opts.NewSession(folder)
	if err != nil {
		t.fail("创建工作区失败", err)
		return
	}
	t.open(sessionURL(t.opts.URL, id))
}

func (t *serveTray) open(target string) {
	if t.opts.OpenURL == nil {
		t.log.Warn("the server has no browser opener")
		return
	}
	if err := t.opts.OpenURL(target); err != nil {
		t.fail("无法打开页面", err)
	}
}

func (t *serveTray) quit() {
	t.log.Info("serve tray requested shutdown")
	if t.opts.Quit != nil {
		t.opts.Quit()
	}
	systray.Quit()
}

func (t *serveTray) fail(title string, err error) {
	t.log.Error(title, "error", err)
	text, textErr := windows.UTF16PtrFromString(title + "\n\n" + err.Error())
	caption, captionErr := windows.UTF16PtrFromString("PineCode")
	if textErr != nil || captionErr != nil {
		return
	}
	win.MessageBox(0, text, caption, win.MB_OK|win.MB_ICONERROR)
}

// contextMenuEntry is one Explorer verb: a folder, the background of a folder,
// or a drive root. The argument is the one Explorer substitutes for the chosen
// path in each place.
type contextMenuEntry struct {
	key string
	arg string
}

var contextMenuEntries = []contextMenuEntry{
	{key: `Software\Classes\Directory\shell\PineCode`, arg: "%1"},
	{key: `Software\Classes\Directory\Background\shell\PineCode`, arg: "%V"},
	{key: `Software\Classes\Drive\shell\PineCode`, arg: "%1"},
}

const contextMenuLabel = "用 PineCode 打开"

// contextMenuCommand is what Explorer runs: this binary, the open verb, the
// agent home, and the path Explorer substitutes.
func contextMenuCommand(home, arg string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	exe = filepath.Clean(exe)
	command := quoteWindowsArg(exe) + " open"
	if home = strings.TrimSpace(home); home != "" {
		command += " --instance " + quoteWindowsArg(filepath.Clean(home))
	}
	return command + " " + quoteWindowsArg(arg), nil
}

func quoteWindowsArg(s string) string {
	if s == "%1" || s == "%V" {
		// Explorer substitutes a directory path that may contain spaces or end
		// in a trailing backslash (e.g. drive root "C:\"). Appending "\." keeps
		// the closing quote from being escaped by "\" while filepath.Clean
		// resolves both "C:\\." -> "C:\" and "C:\foo\." -> "C:\foo".
		return `"` + s + `\."`
	}
	return windows.EscapeArg(s)
}

// contextMenuEnabled reports whether all three verbs are registered for this
// binary and home. A stale entry from a moved binary reads as off, which is
// what the checkbox should say.
func contextMenuEnabled(home string) bool {
	for _, entry := range contextMenuEntries {
		want, err := contextMenuCommand(home, entry.arg)
		if err != nil {
			return false
		}
		key, err := registry.OpenKey(registry.CURRENT_USER, entry.key+`\command`, registry.QUERY_VALUE)
		if err != nil {
			return false
		}
		got, _, err := key.GetStringValue("")
		_ = key.Close()
		if err != nil || !strings.EqualFold(got, want) {
			return false
		}
	}
	return true
}

// setContextMenu writes or removes the per-user Explorer verbs. HKCU needs no
// administrator rights, and Windows 11 shows the classic verbs under Show more
// options.
func setContextMenu(enable bool, home string) error {
	for _, entry := range contextMenuEntries {
		if !enable {
			_ = registry.DeleteKey(registry.CURRENT_USER, entry.key+`\command`)
			if err := registry.DeleteKey(registry.CURRENT_USER, entry.key); err != nil && !errors.Is(err, registry.ErrNotExist) {
				return err
			}
			continue
		}
		command, err := contextMenuCommand(home, entry.arg)
		if err != nil {
			return err
		}
		exe, _ := os.Executable()
		key, _, err := registry.CreateKey(registry.CURRENT_USER, entry.key, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("create %s: %w", entry.key, err)
		}
		if err := key.SetStringValue("", contextMenuLabel); err != nil {
			_ = key.Close()
			return err
		}
		if exe != "" {
			if err := key.SetStringValue("Icon", exe); err != nil {
				_ = key.Close()
				return err
			}
		}
		_ = key.Close()

		commandKey, _, err := registry.CreateKey(registry.CURRENT_USER, entry.key+`\command`, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("create %s\\command: %w", entry.key, err)
		}
		err = commandKey.SetStringValue("", command)
		_ = commandKey.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func setConsoleVisible(visible bool) bool {
	hwnd := win.GetConsoleWindow()
	if hwnd == 0 {
		return false
	}
	if visible {
		win.ShowWindow(hwnd, win.SW_SHOW)
		win.SetForegroundWindow(hwnd)
	} else {
		win.ShowWindow(hwnd, win.SW_HIDE)
	}
	return true
}

func ShowOpenError(err error) {
	if !platformAvailable() {
		return
	}
	text, textErr := windows.UTF16PtrFromString(err.Error())
	caption, captionErr := windows.UTF16PtrFromString("PineCode")
	if textErr == nil && captionErr == nil {
		win.MessageBox(0, text, caption, win.MB_OK|win.MB_ICONERROR)
	}
}
