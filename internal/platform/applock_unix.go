//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrAlreadyLocked indicates another PineCode process holds the instance lock.
var ErrAlreadyLocked = errors.New("another PineCode instance is already running for this data directory")

// AppLock holds an OS-level exclusive advisory lock on a lock file. The kernel
// releases it automatically even if the process is killed with SIGKILL.
type AppLock struct {
	file *os.File
}

// AcquireAppLock obtains an exclusive non-blocking file lock on lockPath.
func AcquireAppLock(lockPath string) (*AppLock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o750); err != nil {
		return nil, fmt.Errorf("create lock dir: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- controlled application lock path
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrAlreadyLocked
		}
		return nil, fmt.Errorf("flock %s: %w", lockPath, err)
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
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	l.file = nil
}
