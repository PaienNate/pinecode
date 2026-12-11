//go:build windows

package platform

import (
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/kardianos/service"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const (
	bifReturnOnlyFSDirs = 0x00000001
	bifEditBox          = 0x00000010
	bifNewDialogStyle   = 0x00000040
)

// PickDirectory opens the native Windows folder chooser dialog. Returns ("", nil)
// when the operator cancels, or ErrPickerUnavailable when running non-interactively
// (for example, inside a Windows Session 0 service).
func PickDirectory(title string) (string, error) {
	var session uint32
	if !service.Interactive() || windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) != nil || session == 0 {
		return "", ErrPickerUnavailable
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr := win.OleInitialize()
	if hr != 0 && hr != 1 { // S_OK or S_FALSE: already initialised on this thread
		//nolint:gosec // G115: an HRESULT is a 32-bit code, printed as unsigned hex on purpose.
		return "", fmt.Errorf("OleInitialize: %#x", uint32(hr))
	}
	defer win.OleUninitialize()

	label := strings.TrimSpace(title)
	if label == "" {
		label = "选择项目目录"
	}
	titlePtr, err := windows.UTF16PtrFromString(label)
	if err != nil {
		return "", err
	}

	display := make([]uint16, win.MAX_PATH)
	info := win.BROWSEINFO{
		PszDisplayName: &display[0],
		LpszTitle:      titlePtr,
		UlFlags:        bifReturnOnlyFSDirs | bifEditBox | bifNewDialogStyle,
	}
	pidl := win.SHBrowseForFolder(&info)
	if pidl == 0 {
		return "", nil // cancelled
	}
	defer win.CoTaskMemFree(pidl)

	path := make([]uint16, win.MAX_PATH)
	if !win.SHGetPathFromIDList(pidl, &path[0]) {
		return "", errors.New("the folder chooser returned no path")
	}
	return strings.TrimSpace(win.UTF16PtrToString(&path[0])), nil
}
