package platform

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestAcquireAppLockPreventsDoubleLockAndReleasesCleanly(t *testing.T) {
	t.Parallel()

	lockPath := filepath.Join(t.TempDir(), "app.lock")
	first, err := AcquireAppLock(lockPath)
	if err != nil {
		t.Fatalf("first AcquireAppLock: %v", err)
	}

	if second, err := AcquireAppLock(lockPath); !errors.Is(err, ErrAlreadyLocked) {
		if second != nil {
			second.Release()
		}
		t.Fatalf("expected ErrAlreadyLocked on second acquire, got %v", err)
	}

	first.Release()

	third, err := AcquireAppLock(lockPath)
	if err != nil {
		t.Fatalf("re-acquire after release failed: %v", err)
	}
	third.Release()
}
