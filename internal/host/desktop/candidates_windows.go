//go:build windows

package desktop

import (
	"os"
	"path/filepath"
)

func platformCandidates() []browserCandidate {
	type relEntry struct {
		name string
		rel  string
	}
	relative := []relEntry{
		{name: "Google Chrome", rel: `Google\Chrome\Application\chrome.exe`},
		{name: "Microsoft Edge", rel: `Microsoft\Edge\Application\msedge.exe`},
		{name: "Brave Browser", rel: `BraveSoftware\Brave-Browser\Application\brave.exe`},
		{name: "Chromium", rel: `Chromium\Application\chrome.exe`},
		{name: "Vivaldi", rel: `Vivaldi\Application\vivaldi.exe`},
		{name: "Yandex Browser", rel: `Yandex\YandexBrowser\Application\browser.exe`},
	}

	var roots []string
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
		if dir := os.Getenv(env); dir != "" {
			roots = append(roots, dir)
		}
	}

	out := make([]browserCandidate, 0, len(roots)*len(relative)+4)
	for _, entry := range relative {
		for _, root := range roots {
			out = append(out, browserCandidate{
				name: entry.name,
				path: filepath.Join(root, entry.rel),
			})
		}
	}
	// Fallback to PATH for portable or non-standard installations.
	return append(out,
		browserCandidate{name: "Google Chrome", path: "chrome.exe"},
		browserCandidate{name: "Microsoft Edge", path: "msedge.exe"},
		browserCandidate{name: "Brave Browser", path: "brave.exe"},
		browserCandidate{name: "Vivaldi", path: "vivaldi.exe"},
	)
}
