//go:build !windows

package servetray

func showTempDirWarning() {}

func checkPlatformAlreadyRunning() bool { return false }

func promptPlatformPortConflict(string) bool { return false }
