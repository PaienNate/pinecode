//go:build windows

package platform

import "context"

// ShellSnapshotManager is a no-op stub on Windows hosts where POSIX login shell
// snapshot scripts are not applicable.
type ShellSnapshotManager struct{}

// NewShellSnapshotManager creates a no-op snapshot manager on Windows.
func NewShellSnapshotManager() *ShellSnapshotManager { return &ShellSnapshotManager{} }

// Warm is a no-op on Windows.
func (*ShellSnapshotManager) Warm(context.Context, string, string, string) {}

// Path always returns empty on Windows.
func (*ShellSnapshotManager) Path(string) string { return "" }

// Cleanup is a no-op on Windows.
func (*ShellSnapshotManager) Cleanup(string) {}

// Close is a no-op on Windows.
func (*ShellSnapshotManager) Close() {}
