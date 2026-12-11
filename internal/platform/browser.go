package platform

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Openers a desktop Linux/BSD session may carry, with the arguments each one
// needs before the URL. wslview is the one that works inside WSL, where DISPLAY
// is set by WSLg but no Linux browser is installed; gio is the odd one out in
// wanting a subcommand, and calling it without one only prints its usage.
var browserOpeners = []struct {
	name string
	args []string
}{
	{name: "xdg-open"},
	{name: "x-www-browser"},
	{name: "www-browser"},
	{name: "gio", args: []string{"open"}},
	{name: "wslview"},
}

// termuxURLOpener is how Termux opens a URL on Android: it hands the URL to
// the system, which shows it in the phone's browser. There is no display to
// look for.
const termuxURLOpener = "termux-open-url"

// BrowserOpenArgv returns the command that opens url in this machine's
// browser, or nil when there is nothing to open it with.
func BrowserOpenArgv(url string) []string {
	return browserOpenArgv(runtime.GOOS, os.Getenv, exec.LookPath, url)
}

// OpenBrowser opens url in this machine's browser, best effort: the caller
// prints the URL as well, and that printed URL is the contract. The opener is
// started and reaped in the background, so a sign-in that waits for minutes
// leaves no zombie behind it.
func OpenBrowser(url string) error {
	argv := BrowserOpenArgv(url)
	if len(argv) == 0 {
		return errors.New("no browser opener found in PATH")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func browserOpenArgv(goos string, getenv func(string) string, lookPath func(string) (string, error), url string) []string {
	switch goos {
	case "darwin":
		return []string{"open", url}
	case "windows":
		return []string{"rundll32", "url.dll,FileProtocolHandler", url}
	}
	if b := browserFromEnv(getenv); b != "" {
		return []string{b, url}
	}
	if goos == "android" {
		if _, err := lookPath(termuxURLOpener); err == nil {
			return []string{termuxURLOpener, url}
		}
		return nil
	}
	for _, opener := range browserOpeners {
		if _, err := lookPath(opener.name); err == nil {
			return append(append([]string{opener.name}, opener.args...), url)
		}
	}
	return nil
}

// browserFromEnv reads $BROWSER as a command to run, or "" when it names none
// this code can use. "none" is the opt-out; a %s template or a colon-separated
// list is more convention than practice, and running either verbatim would
// open nothing - so the probe and the opener both fall back to PATH instead.
func browserFromEnv(getenv func(string) string) string {
	b := strings.TrimSpace(getenv("BROWSER"))
	if b == "" || b == "none" || strings.Contains(b, ":") || strings.Contains(b, "%") {
		return ""
	}
	return b
}
