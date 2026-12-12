//go:build linux && !android

package desktop

func platformCandidates() []browserCandidate {
	return []browserCandidate{
		{name: "Google Chrome", path: "google-chrome"},
		{name: "Google Chrome", path: "google-chrome-stable"},
		{name: "Microsoft Edge", path: "microsoft-edge"},
		{name: "Microsoft Edge", path: "microsoft-edge-stable"},
		{name: "Chromium", path: "chromium"},
		{name: "Chromium", path: "chromium-browser"},
		{name: "Brave Browser", path: "brave-browser"},
		{name: "Vivaldi", path: "vivaldi-stable"},
		{name: "Vivaldi", path: "vivaldi"},
		{name: "Yandex Browser", path: "yandex-browser"},
		{name: "Yandex Browser", path: "yandex-browser-stable"},
	}
}
