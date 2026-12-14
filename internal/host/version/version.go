// Package version resolves and formats PineCode's SemVer 2.0 release metadata.
//
// Builds stamped by Makefile, CI, or Docker inject git-describe output into
// buildVersion (and an optional fallback RFC3339 buildTime) via -ldflags; bare
// `go run` / `go build` checkouts fall back cleanly to Go's built-in VCS
// metadata read by versioninfo/v2. Build metadata carries the release/commit
// date (+YYYYMMDD, plus short commit on dev builds) so humans can tell when a
// build was published while SemVer comparison ignores build metadata per spec.
package version

import (
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/earthboundkid/versioninfo/v2"
)

const (
	// ChannelStable marks an exact, clean SemVer tag without a prerelease suffix.
	ChannelStable = "stable"
	// ChannelPrerelease marks an exact, clean SemVer tag with a prerelease suffix.
	ChannelPrerelease = "prerelease"
	// ChannelDev marks commits after a tag, untagged checkouts, or dirty trees.
	ChannelDev = "dev"
)

var (
	// buildVersion is optionally injected via:
	//   -ldflags "-X auth/internal/host/version.buildVersion=..."
	// Accepts an exact SemVer tag (v0.1.0, v0.2.0-rc.1) or `git describe --tags
	// --long --match "v*"` output (v0.1.0-3-g0c03e7f[-dirty]).
	buildVersion string

	// buildTime is optionally injected as an RFC3339 timestamp when VCS commit
	// time is unavailable (for example, container builds without .git).
	buildTime string

	describeRe = regexp.MustCompile(`^(v.+)-(\d+)-g([0-9a-fA-F]{7,})(-dirty)?$`)

	currentOnce sync.Once
	currentInfo Info
)

// Info describes the running PineCode binary's SemVer version and build facts.
type Info struct {
	// Version is the full SemVer 2.0 string with leading "v" and date metadata
	// (e.g. "v0.1.0+20261214" or "v0.1.1-dev.3+20261214.0c03e7f").
	Version string `json:"version"`
	// Core is the SemVer string without build metadata (e.g. "v0.1.0" or "v0.1.1-dev.3").
	Core string `json:"core"`
	// Channel is one of "stable", "prerelease", or "dev".
	Channel string `json:"channel"`
	// Commit is the short 7-char Git revision when known.
	Commit string `json:"commit,omitempty"`
	// Dirty reports whether the working tree had uncommitted changes at build time.
	Dirty bool `json:"dirty,omitempty"`
	// PublishedAt is the commit/release timestamp in UTC (zero when unknown).
	PublishedAt time.Time `json:"publishedAt,omitempty"`
	// GoVersion is runtime.Version().
	GoVersion string `json:"goVersion"`
}

// Current returns the resolved version information for this binary.
func Current() Info {
	currentOnce.Do(func() {
		currentInfo = resolve(
			buildVersion,
			buildTime,
			versioninfo.Version,
			versioninfo.Revision,
			versioninfo.LastCommit,
			versioninfo.DirtyBuild,
		)
	})
	return currentInfo
}

// Short returns the primary SemVer string shown to users (with +YYYYMMDD date
// metadata so release date is immediately visible).
func Short() string {
	return Current().Version
}

// Token returns Short formatted for HTTP User-Agent and protocol fields.
func Token() string {
	return strings.ReplaceAll(Short(), " ", "-")
}

// FormatCLI returns a human-readable multi-field version line for `pinecode --version`.
func FormatCLI() string {
	info := Current()
	var parts []string
	parts = append(parts, fmt.Sprintf("pinecode %s (%s)", info.Version, info.Channel))
	if !info.PublishedAt.IsZero() {
		parts = append(parts, "published "+info.PublishedAt.Local().Format("2006-01-02 15:04"))
	}
	if info.Commit != "" {
		commit := info.Commit
		if info.Dirty {
			commit += "-dirty"
		}
		parts = append(parts, "commit "+commit)
	}
	parts = append(parts, info.GoVersion)
	return strings.Join(parts, " | ")
}

// Compare compares two SemVer strings using Masterminds/semver/v3.
// Build metadata (+...) is ignored per SemVer 2.0.
func Compare(a, b string) (int, error) {
	va, err := semver.NewVersion(strings.TrimSpace(a))
	if err != nil {
		return 0, fmt.Errorf("version: parse %q: %w", a, err)
	}
	vb, err := semver.NewVersion(strings.TrimSpace(b))
	if err != nil {
		return 0, fmt.Errorf("version: parse %q: %w", b, err)
	}
	return va.Compare(vb), nil
}

// resolve builds Info from injected ldflags and Go VCS buildinfo. Kept pure so
// every release, prerelease, dev, dirty, and fallback shape is unit-tested.
func resolve(rawBuildVersion, rawBuildTime, infoVersion, revision string, lastCommit time.Time, dirty bool) Info {
	publishedAt := resolvePublishedAt(lastCommit, rawBuildTime)
	dateToken := ""
	if !publishedAt.IsZero() {
		dateToken = publishedAt.UTC().Format("20060102")
	}

	shortRev := normalizeShortRev(revision)
	raw := strings.TrimSpace(rawBuildVersion)

	var (
		base    *semver.Version
		channel = ChannelDev
	)

	if m := describeRe.FindStringSubmatch(raw); m != nil {
		tag := m[1]
		dist, _ := strconv.Atoi(m[2])
		if rev := normalizeShortRev(m[3]); rev != "" {
			shortRev = rev
		}
		if m[4] != "" {
			dirty = true
		}
		if sv, err := semver.NewVersion(tag); err == nil {
			base, channel = shapeFromTag(sv, dist, dirty)
		}
	} else if raw != "" {
		if sv, err := semver.NewVersion(raw); err == nil {
			base, channel = shapeFromTag(sv, 0, dirty)
		}
	}

	if base == nil {
		iv := strings.TrimSpace(infoVersion)
		if iv != "" && iv != "(devel)" && !strings.HasPrefix(iv, "v0.0.0-") {
			if sv, err := semver.NewVersion(iv); err == nil {
				base, channel = shapeFromTag(sv, 0, dirty)
			}
		}
	}

	if base == nil {
		base = semver.MustParse("0.0.0-dev")
		channel = ChannelDev
	}

	core := "v" + stripMetadata(base).String()
	meta := buildMetadata(dateToken, shortRev, channel, dirty)
	full := core
	if meta != "" {
		if withMeta, err := base.SetMetadata(meta); err == nil {
			full = "v" + withMeta.String()
		}
	}

	return Info{
		Version:     full,
		Core:        core,
		Channel:     channel,
		Commit:      shortRev,
		Dirty:       dirty,
		PublishedAt: publishedAt,
		GoVersion:   runtime.Version(),
	}
}

func shapeFromTag(sv *semver.Version, distance int, dirty bool) (*semver.Version, string) {
	clean := stripMetadata(sv)
	if distance == 0 && !dirty {
		if clean.Prerelease() != "" {
			return &clean, ChannelPrerelease
		}
		return &clean, ChannelStable
	}

	var pre string
	var target semver.Version
	if clean.Prerelease() != "" {
		target = clean
		pre = fmt.Sprintf("%s.dev.%d", clean.Prerelease(), distance)
	} else {
		// Advance patch so commits after vX.Y.Z satisfy vX.Y.Z < vX.Y.(Z+1)-dev.N < vX.Y.(Z+1).
		target = clean.IncPatch()
		pre = fmt.Sprintf("dev.%d", distance)
	}
	next, err := target.SetPrerelease(pre)
	if err != nil {
		fallback := semver.MustParse("0.0.0-dev")
		return fallback, ChannelDev
	}
	return &next, ChannelDev
}

func stripMetadata(sv *semver.Version) semver.Version {
	if sv.Metadata() == "" {
		return *sv
	}
	stripped, err := sv.SetMetadata("")
	if err != nil {
		return *sv
	}
	return stripped
}

func buildMetadata(dateToken, shortRev, channel string, dirty bool) string {
	var parts []string
	if dateToken != "" {
		parts = append(parts, dateToken)
	}
	if channel == ChannelDev && shortRev != "" {
		parts = append(parts, shortRev)
	}
	if dirty {
		parts = append(parts, "dirty")
	}
	return strings.Join(parts, ".")
}

func resolvePublishedAt(lastCommit time.Time, rawBuildTime string) time.Time {
	if !lastCommit.IsZero() {
		return lastCommit.UTC()
	}
	raw := strings.TrimSpace(rawBuildTime)
	if raw == "" {
		return time.Time{}
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return parsed.UTC()
	}
	if parsed, err := time.Parse("20060102", raw); err == nil {
		return parsed.UTC()
	}
	return time.Time{}
}

func normalizeShortRev(rev string) string {
	rev = strings.TrimSpace(rev)
	if rev == "" || rev == "unknown" {
		return ""
	}
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}
