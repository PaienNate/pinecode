package version

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTokenMatchesShortWithoutWhitespace(t *testing.T) {
	t.Parallel()
	short := Short()
	if short == "" {
		t.Fatal("Short() returned empty string")
	}
	want := strings.ReplaceAll(short, " ", "-")
	if got := Token(); got != want {
		t.Fatalf("Token() = %q, want %q", got, want)
	}
	if got := Token(); strings.ContainsAny(got, " \t") {
		t.Fatalf("Token() = %q contains whitespace", got)
	}
}

func TestResolveSemVerShapes(t *testing.T) {
	t.Parallel()
	ts := time.Date(2026, 12, 14, 9, 2, 0, 0, time.UTC)

	tests := []struct {
		name        string
		buildVer    string
		buildTime   string
		infoVer     string
		rev         string
		lastCommit  time.Time
		dirty       bool
		wantVersion string
		wantCore    string
		wantChannel string
	}{
		{
			name:        "exact stable tag from git describe",
			buildVer:    "v0.1.0-0-g0c03e7f",
			rev:         "0c03e7f123456",
			lastCommit:  ts,
			wantVersion: "v0.1.0+20261214",
			wantCore:    "v0.1.0",
			wantChannel: ChannelStable,
		},
		{
			name:        "exact prerelease tag",
			buildVer:    "v0.2.0-rc.1-0-g0c03e7f",
			lastCommit:  ts,
			wantVersion: "v0.2.0-rc.1+20261214",
			wantCore:    "v0.2.0-rc.1",
			wantChannel: ChannelPrerelease,
		},
		{
			name:        "commits after stable tag bump patch to next dev",
			buildVer:    "v0.1.0-3-g0c03e7f",
			lastCommit:  ts,
			wantVersion: "v0.1.1-dev.3+20261214.0c03e7f",
			wantCore:    "v0.1.1-dev.3",
			wantChannel: ChannelDev,
		},
		{
			name:        "dirty tree on exact tag becomes dev",
			buildVer:    "v0.1.0-0-g0c03e7f-dirty",
			lastCommit:  ts,
			wantVersion: "v0.1.1-dev.0+20261214.0c03e7f.dirty",
			wantCore:    "v0.1.1-dev.0",
			wantChannel: ChannelDev,
		},
		{
			name:        "direct tag with buildTime fallback when no git commit time",
			buildVer:    "v1.2.3",
			buildTime:   "2026-12-14T09:05:00Z",
			wantVersion: "v1.2.3+20261214",
			wantCore:    "v1.2.3",
			wantChannel: ChannelStable,
		},
		{
			name:        "untagged checkout fallback",
			infoVer:     "(devel)",
			rev:         "abcdef1234567890",
			lastCommit:  ts,
			dirty:       true,
			wantVersion: "v0.0.0-dev+20261214.abcdef1.dirty",
			wantCore:    "v0.0.0-dev",
			wantChannel: ChannelDev,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := resolve(tc.buildVer, tc.buildTime, tc.infoVer, tc.rev, tc.lastCommit, tc.dirty)
			if got.Version != tc.wantVersion {
				t.Errorf("Version = %q, want %q", got.Version, tc.wantVersion)
			}
			if got.Core != tc.wantCore {
				t.Errorf("Core = %q, want %q", got.Core, tc.wantCore)
			}
			if got.Channel != tc.wantChannel {
				t.Errorf("Channel = %q, want %q", got.Channel, tc.wantChannel)
			}
		})
	}
}

func TestCompareIgnoresDateMetadataAndOrdersDevAfterBaseTag(t *testing.T) {
	t.Parallel()
	cmp, err := Compare("v0.1.0+20261214", "v0.1.0")
	if err != nil || cmp != 0 {
		t.Fatalf("Compare(v0.1.0+20261214, v0.1.0) = (%d, %v), want (0, nil)", cmp, err)
	}
	// v0.1.0 < v0.1.1-dev.3 < v0.1.1
	if !isNewer("v0.1.0+20261214", "v0.1.1-dev.3+20261214.0c03e7f") {
		t.Fatal("expected v0.1.1-dev.3 to be newer than v0.1.0")
	}
	if !isNewer("v0.1.1-dev.3+20261214.0c03e7f", "v0.1.1") {
		t.Fatal("expected v0.1.1 to be newer than v0.1.1-dev.3")
	}
	if isNewer("v0.1.1-dev.3+20261214.0c03e7f", "v0.1.0") {
		t.Fatal("expected v0.1.0 NOT to be newer than v0.1.1-dev.3")
	}
}

func TestCheckerFetchesAndCachesRelease(t *testing.T) {
	t.Parallel()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/repos/PaienNate/pinecode/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(githubLatestRelease{
			TagName:     "v0.2.0",
			HTMLURL:     "https://github.com/PaienNate/pinecode/releases/tag/v0.2.0",
			PublishedAt: "2026-12-14T10:00:00Z",
		})
	}))
	defer srv.Close()

	c := NewChecker("PaienNate/pinecode")
	c.apiBase = srv.URL
	c.mirrors = nil
	c.jsdelivrBase = ""
	c.httpClient = srv.Client()
	c.store = nil
	c.currentFunc = func() Info {
		return Info{Version: "v0.1.0+20261214", Core: "v0.1.0", Channel: ChannelStable}
	}

	if st := c.Cached(); st.Checked {
		t.Fatalf("expected uncached status before first Check, got %+v", st)
	}

	st := c.Check(context.Background(), false)
	if !st.Checked || st.Error != "" || !st.HasUpdate || st.LatestVersion != "v0.2.0" {
		t.Fatalf("unexpected Check result: %+v", st)
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}

	// Second non-forced Check should use cache.
	st2 := c.Check(context.Background(), false)
	if !st2.HasUpdate || hits != 1 {
		t.Fatalf("expected cached hit, got hits=%d status=%+v", hits, st2)
	}

	// Forced Check hits upstream again.
	_ = c.Check(context.Background(), true)
	if hits != 2 {
		t.Fatalf("expected forced check to hit server, hits = %d", hits)
	}
}

func TestCheckerFallsBackToGitHubMirrorAndJSDelivr(t *testing.T) {
	t.Parallel()

	// 1. Direct fails with 403 rate limit -> GitHub mirror succeeds.
	directFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "rate limit exceeded", http.StatusForbidden)
	}))
	defer directFail.Close()

	mirrorOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/repos/PaienNate/pinecode/releases/latest") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(githubLatestRelease{
			TagName:     "v0.3.0",
			HTMLURL:     "https://github.com/PaienNate/pinecode/releases/tag/v0.3.0",
			PublishedAt: "2026-12-14T10:00:00Z",
		})
	}))
	defer mirrorOK.Close()

	c := NewChecker("PaienNate/pinecode")
	c.apiBase = directFail.URL
	c.mirrors = []string{mirrorOK.URL}
	c.jsdelivrBase = ""
	c.hedgeDelay = 50 * time.Millisecond
	c.httpClient = mirrorOK.Client()
	c.store = nil
	c.currentFunc = func() Info {
		return Info{Version: "v0.1.0+20261214", Core: "v0.1.0", Channel: ChannelStable}
	}

	st := c.Check(context.Background(), true)
	if st.Error != "" || !st.HasUpdate || st.LatestVersion != "v0.3.0" {
		t.Fatalf("mirror fallback failed: %+v", st)
	}

	// 2. Direct + GitHub mirror both fail -> jsDelivr CDN succeeds and skips prereleases.
	jsdOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/packages/gh/PaienNate/pinecode" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"versions":[{"version":"0.4.0-rc.1"},{"version":"0.2.5"},{"version":"0.3.1"}]}`))
	}))
	defer jsdOK.Close()

	c2 := NewChecker("PaienNate/pinecode")
	c2.apiBase = directFail.URL
	c2.mirrors = []string{directFail.URL}
	c2.jsdelivrBase = jsdOK.URL
	c2.hedgeDelay = 50 * time.Millisecond
	c2.httpClient = jsdOK.Client()
	c2.store = nil
	c2.currentFunc = func() Info {
		return Info{Version: "v0.1.0+20261214", Core: "v0.1.0", Channel: ChannelStable}
	}

	st2 := c2.Check(context.Background(), true)
	if st2.Error != "" || !st2.HasUpdate || st2.LatestVersion != "v0.3.1" {
		t.Fatalf("jsDelivr fallback failed: %+v", st2)
	}
	if st2.ReleaseURL != "https://github.com/PaienNate/pinecode/releases/tag/v0.3.1" {
		t.Fatalf("unexpected ReleaseURL = %q", st2.ReleaseURL)
	}
}
