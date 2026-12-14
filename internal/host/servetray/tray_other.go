//go:build !windows

package servetray

import "context"

func platformAvailable() bool { return false }

// runPlatformTray is a no-op where PineCode has no notification area to put an
// icon in. Linux keeps its dedicated desktop tray in external/desktop; macOS
// and the BSDs have no serve tray yet.
func runPlatformTray(ctx context.Context, _ Options, serve func(context.Context) error) error {
	return serve(ctx)
}

func ShowOpenError(error) {}

func syncPlatformDesktopMode(bool) {}

func syncPlatformToolbox(ToolboxState) {}
