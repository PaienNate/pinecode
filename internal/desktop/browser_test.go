package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestBrowserHelpers(t *testing.T) {
	if got := profileSlug(`/usr/bin/google-chrome-stable`); got != "google-chrome-stable" {
		t.Fatalf("profileSlug linux = %q", got)
	}
	if got := profileSlug(`C:\Program Files\Microsoft\Edge\Application\msedge.exe`); got != "msedge" {
		t.Fatalf("profileSlug windows = %q", got)
	}
	if got := windowOrigin("http://127.0.0.1:4007/server/abc"); got != "http://127.0.0.1:4007" {
		t.Fatalf("windowOrigin = %q", got)
	}
	if got := friendlyBrowserName("/opt/google/chrome/google-chrome"); got != "Google Chrome" {
		t.Fatalf("friendlyBrowserName = %q", got)
	}

	args := browserArgs("http://127.0.0.1:4007", "/tmp/profile", true)
	for _, want := range []string{
		"--app=http://127.0.0.1:4007",
		"--user-data-dir=/tmp/profile",
		"--no-first-run",
		"--no-default-browser-check",
		"--class=" + WindowClass,
		"--window-size=" + firstWindowSize,
	} {
		if !slices.Contains(args, want) {
			t.Fatalf("browserArgs(fresh=true) missing %q: %v", want, args)
		}
	}

	existingArgs := browserArgs("http://127.0.0.1:4007", "/tmp/profile", false)
	if slices.Contains(existingArgs, "--window-size="+firstWindowSize) {
		t.Fatalf("browserArgs(fresh=false) should not pass --window-size: %v", existingArgs)
	}
}

func TestSeedProfileAndResolveBrowser(t *testing.T) {
	dir := t.TempDir()
	profileDir := filepath.Join(dir, "profiles", "chrome")

	fresh, err := seedProfile(profileDir, "http://127.0.0.1:4007")
	if err != nil {
		t.Fatalf("seedProfile first call: %v", err)
	}
	if !fresh {
		t.Fatal("expected fresh=true on first seed")
	}

	raw, err := os.ReadFile(filepath.Join(profileDir, "Default", "Preferences"))
	if err != nil {
		t.Fatalf("read seeded Preferences: %v", err)
	}
	var prefs map[string]any
	if err := json.Unmarshal(raw, &prefs); err != nil {
		t.Fatalf("unmarshal Preferences: %v", err)
	}
	if _, ok := prefs["translate"]; !ok {
		t.Fatalf("expected translate preference in %v", prefs)
	}

	// Second call must recognize existing profile and never overwrite it.
	fresh2, err := seedProfile(profileDir, "http://127.0.0.1:4007")
	if err != nil {
		t.Fatalf("seedProfile second call: %v", err)
	}
	if fresh2 {
		t.Fatal("expected fresh=false on existing profile")
	}

	// ResolveBrowser validates explicit executable paths and rejects directories/missing paths.
	fakeBin := filepath.Join(dir, "custom-chromium")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	opt, err := ResolveBrowser(fakeBin)
	if err != nil {
		t.Fatalf("ResolveBrowser(%q): %v", fakeBin, err)
	}
	if opt.Path != fakeBin {
		t.Fatalf("ResolveBrowser path = %q, want %q", opt.Path, fakeBin)
	}
	if _, err := ResolveBrowser(dir); err == nil {
		t.Fatal("expected error when path is a directory")
	}
	if _, err := ResolveBrowser(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Fatal("expected error when path does not exist")
	}
}
