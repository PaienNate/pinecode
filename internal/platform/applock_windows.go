//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// ErrAlreadyLocked indicates another PineCode process holds the instance lock.
var ErrAlreadyLocked = errors.New("another PineCode instance is already running for this data directory")

// AppLock holds an OS-level exclusive file lock on Windows.
type AppLock struct {
	file *os.File
}

// AcquireAppLock obtains an exclusive non-blocking Windows file lock on lockPath.
func AcquireAppLock(lockPath string) (*AppLock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o750); err != nil {
		return nil, fmt.Errorf("create lock dir: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- controlled application lock path
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	var ol windows.Overlapped
	err = windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0,
		1,
		0,
		&ol,
	)
	if err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, ErrAlreadyLocked
		}
		return nil, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return &AppLock{file: f}, nil
}

// Release unlocks and closes the lock file.
func (l *AppLock) Release() {
	if l == nil || l.file == nil {
		return
	}
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(l.file.Fd()), 0, 1, 0, &ol)
	_ = l.file.Close()
	l.file = nil
}
