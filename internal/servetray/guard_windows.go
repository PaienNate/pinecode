//go:build windows

package servetray

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const autostartRegKey = `Software\Microsoft\Windows\CurrentVersion\Run`

var (
	singleInstanceMu     sync.Mutex
	singleInstanceHandle windows.Handle
)

func releaseSingleInstanceMutex() {
	singleInstanceMu.Lock()
	h := singleInstanceHandle
	singleInstanceHandle = 0
	singleInstanceMu.Unlock()
	if h != 0 {
		_ = windows.CloseHandle(h)
	}
}

func showTempDirWarning() {
	if !platformAvailable() {
		return
	}
	showErrorBox(
		"PineCode 临时目录错误",
		"你正在临时文件目录运行 PineCode，最可能的情况是没有解压而是直接双击运行！\n请先完整解压后再运行。\n点击“确定”后将自动退出。",
	)
}

func checkPlatformAlreadyRunning() bool {
	if !platformAvailable() {
		return false
	}
	name, err := windows.UTF16PtrFromString("Local\\PineCode")
	if err != nil {
		return false
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if err == nil {
		singleInstanceMu.Lock()
		singleInstanceHandle = handle
		singleInstanceMu.Unlock()
		return false
	}
	if handle != 0 {
		_ = windows.CloseHandle(handle)
	}
	if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return false
	}

	title, titleErr := windows.UTF16PtrFromString("PineCode 已经在运行")
	body, bodyErr := windows.UTF16PtrFromString(
		"检测到本机已有 PineCode 正在运行。\n\n" +
			"如果你想在 Windows 上同时运行多个 PineCode，请点击“是”（或加参数 --multi 启动）。\n" +
			"如果只是想打开界面，请在任务栏右下角系统托盘找到 PineCode 图标右键打开，并点击“否”退出。",
	)
	if titleErr != nil || bodyErr != nil {
		return false
	}
	ret := win.MessageBox(0, body, title, win.MB_YESNO|win.MB_ICONWARNING|win.MB_DEFBUTTON2)
	return ret != win.IDYES
}

func promptPlatformPortConflict(addr string) bool {
	if !platformAvailable() {
		return false
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		port = addr
	}
	title, titleErr := windows.UTF16PtrFromString("PineCode 端口冲突")
	body, bodyErr := windows.UTF16PtrFromString(fmt.Sprintf(
		"端口 %s 已被占用。\n\n点击“是”自动更换一个随机可用端口（并写入配置），点击“否”退出。",
		port,
	))
	if titleErr != nil || bodyErr != nil {
		return false
	}
	ret := win.MessageBox(0, body, title, win.MB_YESNO|win.MB_ICONWARNING|win.MB_DEFBUTTON2)
	return ret == win.IDYES
}

func showErrorBox(title, message string) {
	tPtr, tErr := windows.UTF16PtrFromString(title)
	mPtr, mErr := windows.UTF16PtrFromString(message)
	if tErr != nil || mErr != nil {
		return
	}
	win.MessageBox(0, mPtr, tPtr, win.MB_OK|win.MB_ICONERROR)
}

func autostartSpec() (name, command string, err error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	if resolved, evalErr := filepath.EvalSymlinks(exePath); evalErr == nil {
		exePath = resolved
	}
	exePath = filepath.Clean(exePath)
	dirName := filepath.Base(filepath.Dir(exePath))
	if dirName == "" || dirName == "." || dirName == string(filepath.Separator) {
		dirName = "default"
	}
	name = "PineCode_" + dirName
	command = windows.EscapeArg(exePath) + " --multi --hide-ui"
	return name, command, nil
}

func autostartEnabled() bool {
	name, wantCmd, err := autostartSpec()
	if err != nil {
		return false
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, autostartRegKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer func() { _ = key.Close() }()
	got, _, err := key.GetStringValue(name)
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(got), strings.TrimSpace(wantCmd))
}

func setAutostart(enable bool) error {
	name, cmd, err := autostartSpec()
	if err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, autostartRegKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = key.Close() }()

	if !enable {
		if delErr := key.DeleteValue(name); delErr != nil && !errors.Is(delErr, registry.ErrNotExist) {
			return delErr
		}
		return nil
	}
	return key.SetStringValue(name, cmd)
}
