//go:build !windows

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const loginShellsFile = "/etc/shells"

var unixTerminalShells = []string{"/bin/fish", "/usr/bin/fish", "/bin/nu", "/usr/bin/nu", "/usr/bin/pwsh"}

func detectHostShells(configured string) []ShellOption {
	seen := make(map[string]bool, 8)
	options := make([]ShellOption, 0, 8)

	add := func(path string, acceptable bool) {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			return
		}
		info, err := os.Stat(path) // #nosec G703 -- host shell discovery from /etc/shells or operator config
		if err != nil || info.IsDir() {
			return
		}
		seen[path] = true
		options = append(options, ShellOption{
			Name:       filepath.Base(path),
			Path:       path,
			Acceptable: acceptable,
		})
	}

	if raw, err := os.ReadFile(loginShellsFile); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			add(line, true)
		}
	} else {
		// Minimal containers without /etc/shells: fall back to PATH lookup.
		for _, name := range []string{"bash", "zsh", "sh"} {
			if p, lookErr := exec.LookPath(name); lookErr == nil {
				add(p, true)
			}
		}
	}
	for _, path := range unixTerminalShells {
		add(path, false)
	}
	if configured != "" {
		if p, err := exec.LookPath(configured); err == nil {
			add(p, false)
		} else {
			add(configured, false)
		}
	}

	sort.Slice(options, func(i, j int) bool {
		if options[i].Acceptable != options[j].Acceptable {
			return options[i].Acceptable
		}
		return options[i].Path < options[j].Path
	})
	return options
}
