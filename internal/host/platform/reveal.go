package platform

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

var dirOpeners = []struct {
	name string
	args []string
}{
	{name: "xdg-open"},
	{name: "gio", args: []string{"open"}},
	{name: "wslview"},
}

// RevealPath opens a local directory in the OS file manager, or reveals a file
// inside its containing folder (selecting it on Windows and macOS).
//
// It returns (false, nil) when target does not exist on disk so callers can
// show a friendly "missing path" message rather than a generic failure.
func RevealPath(target string) (bool, error) {
	cleaned := strings.TrimSpace(target)
	if cleaned == "" {
		return false, errors.New("path is required")
	}
	cleaned = filepath.Clean(cleaned)

	info, err := os.Stat(cleaned) // #nosec G703 -- local loopback reveal of an operator-selected workspace or file path
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}

	argv := revealArgv(runtime.GOOS, exec.LookPath, cleaned, info.IsDir())
	if len(argv) == 0 {
		return false, errors.New("no file manager opener found in PATH")
	}

	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- opener binary is fixed per OS and target is passed as a single argument
	if err := cmd.Start(); err != nil {
		return false, err
	}
	go func() { _ = cmd.Wait() }()
	return true, nil
}

// OpenPath opens an existing local file or directory in an external application
// (when app is specified) or the OS default handler.
func OpenPath(target, app string) error {
	cleaned := strings.TrimSpace(target)
	if cleaned == "" {
		return errors.New("path is required")
	}
	cleaned = filepath.Clean(cleaned)

	if _, err := os.Stat(cleaned); err != nil { // #nosec G703 -- local loopback open of an operator-selected path
		return err
	}

	argv := openPathArgv(runtime.GOOS, exec.LookPath, cleaned, strings.TrimSpace(app))
	if len(argv) == 0 {
		return errors.New("no application opener found in PATH")
	}

	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- local loopback open requested by operator
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func openPathArgv(goos string, lookPath func(string) (string, error), path, app string) []string {
	if app != "" {
		if goos == "darwin" {
			return []string{"open", "-a", app, path}
		}
		return []string{app, path}
	}
	switch goos {
	case "windows":
		return []string{"explorer.exe", path}
	case "darwin":
		return []string{"open", path}
	default:
		for _, opener := range dirOpeners {
			if _, err := lookPath(opener.name); err == nil {
				return append(append([]string{opener.name}, opener.args...), path)
			}
		}
		return nil
	}
}

func revealArgv(goos string, lookPath func(string) (string, error), path string, isDir bool) []string {
	switch goos {
	case "windows":
		if isDir {
			return []string{"explorer.exe", path}
		}
		return []string{"explorer.exe", "/select," + path}
	case "darwin":
		if isDir {
			return []string{"open", path}
		}
		return []string{"open", "-R", path}
	default:
		dir := path
		if !isDir {
			dir = filepath.Dir(path)
		}
		for _, opener := range dirOpeners {
			if _, err := lookPath(opener.name); err == nil {
				return append(append([]string{opener.name}, opener.args...), dir)
			}
		}
		return nil
	}
}
