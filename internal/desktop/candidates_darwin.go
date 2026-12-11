//go:build darwin

package desktop

import (
	"os"
	"path/filepath"
)

func platformCandidates() []browserCandidate {
	type bundleEntry struct {
		name string
		rel  string
	}
	bundles := []bundleEntry{
		{name: "Google Chrome", rel: "Google Chrome.app/Contents/MacOS/Google Chrome"},
		{name: "Google Chrome Canary", rel: "Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary"},
		{name: "Microsoft Edge", rel: "Microsoft Edge.app/Contents/MacOS/Microsoft Edge"},
		{name: "Brave Browser", rel: "Brave Browser.app/Contents/MacOS/Brave Browser"},
		{name: "Chromium", rel: "Chromium.app/Contents/MacOS/Chromium"},
		{name: "Vivaldi", rel: "Vivaldi.app/Contents/MacOS/Vivaldi"},
		{name: "Yandex Browser", rel: "Yandex.app/Contents/MacOS/Yandex"},
	}

	roots := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, filepath.Join(home, "Applications"))
	}

	out := make([]browserCandidate, 0, len(bundles)*len(roots))
	for _, entry := range bundles {
		for _, root := range roots {
			out = append(out, browserCandidate{
				name: entry.name,
				path: filepath.Join(root, entry.rel),
			})
		}
	}
	return out
}
