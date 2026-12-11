//go:build darwin || (linux && !android)

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// PickDirectory opens the host desktop's native folder chooser (AppleScript
// choose folder on macOS, or zenity/kdialog on graphical Linux sessions).
// Returns ("", nil) when the operator cancels, or ErrPickerUnavailable when no
// graphical picker is available.
func PickDirectory(title string) (string, error) {
	label := strings.TrimSpace(title)
	if label == "" {
		label = "Select folder"
	}

	if runtime.GOOS == "darwin" {
		escaped := strings.ReplaceAll(strings.ReplaceAll(label, `\`, `\\`), `"`, `\"`)
		script := fmt.Sprintf(`POSIX path of (choose folder with prompt "%s")`, escaped)
		out, err := exec.Command("osascript", "-e", script).CombinedOutput() // #nosec G204 -- fixed osascript invocation with escaped prompt string
		if err != nil {
			// User cancelled returns error -128 in AppleScript.
			if strings.Contains(string(out), "-128") || strings.Contains(strings.ToLower(string(out)), "canceled") {
				return "", nil
			}
			return "", fmt.Errorf("osascript folder picker: %w", err)
		}
		return strings.TrimRight(strings.TrimSpace(string(out)), "/"), nil
	}

	// Graphical Linux session check.
	if strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		return "", ErrPickerUnavailable
	}

	if path, err := exec.LookPath("zenity"); err == nil {
		out, runErr := exec.Command(path, "--file-selection", "--directory", "--title="+label).Output() // #nosec G204 -- fixed zenity binary from PATH
		if runErr != nil {
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 {
				return "", nil // cancelled
			}
			return "", fmt.Errorf("zenity folder picker: %w", runErr)
		}
		return strings.TrimSpace(string(out)), nil
	}

	if path, err := exec.LookPath("kdialog"); err == nil {
		out, runErr := exec.Command(path, "--getexistingdirectory", ".", "--title", label).Output() // #nosec G204 -- fixed kdialog binary from PATH
		if runErr != nil {
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 {
				return "", nil // cancelled
			}
			return "", fmt.Errorf("kdialog folder picker: %w", runErr)
		}
		return strings.TrimSpace(string(out)), nil
	}

	return "", ErrPickerUnavailable
}
