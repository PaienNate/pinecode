package version

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"

	"auth/internal/host/kvstore"
)

const (
	defaultReleaseRepo   = "PaienNate/pinecode"
	defaultGitHubAPIBase = "https://api.github.com"
	defaultJSDelivrBase  = "https://data.jsdelivr.com"
	envGitHubMirror      = "PINECODE_GITHUB_MIRROR"
	updateCacheKey       = "version:github_release_latest:v1"
	updateCacheTTL       = 24 * time.Hour
	updateCheckTimeout   = 5 * time.Second
	directHedgeDelay     = 1500 * time.Millisecond
)

var (
	defaultGitHubMirrors = []string{
		"https://gh-proxy.com",
		"https://gh-proxy.org",
	}

	checkerMu    sync.RWMutex
	defaultStore kvstore.Store
	sharedCheck  = NewChecker(defaultReleaseRepo)
)

// UpdateStatus holds the latest GitHub Release check result.
type UpdateStatus struct {
	Checked           bool      `json:"checked"`
	CheckedAt         time.Time `json:"checkedAt,omitempty"`
	CurrentVersion    string    `json:"currentVersion"`
	LatestVersion     string    `json:"latestVersion,omitempty"`
	LatestPublishedAt time.Time `json:"latestPublishedAt,omitempty"`
	ReleaseURL        string    `json:"releaseUrl,omitempty"`
	HasUpdate         bool      `json:"hasUpdate"`
	Error             string    `json:"error,omitempty"`
}

// Checker queries GitHub Releases (with China-friendly mirrors and jsDelivr
// CDN fallback) and caches the result in kvstore.Store.
type Checker struct {
	mu           sync.Mutex
	repo         string
	apiBase      string
	mirrors      []string
	jsdelivrBase string
	hedgeDelay   time.Duration
	httpClient   *http.Client
	store        kvstore.Store
	cacheTTL     time.Duration
	currentFunc  func() Info
	memCached    *UpdateStatus
}

type githubLatestRelease struct {
	TagName     string `json:"tag_name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

type jsDelivrPackage struct {
	Versions []struct {
		Version string `json:"version"`
	} `json:"versions"`
}

type releaseSource struct {
	name     string
	url      string
	jsdelivr bool
}

// SetCacheStore wires the process-wide KV store (Redka) for 24h update caching.
func SetCacheStore(store kvstore.Store) {
	checkerMu.Lock()
	defaultStore = store
	sharedCheck.SetStore(store)
	checkerMu.Unlock()
}

// DefaultChecker returns the process-wide GitHub Releases update checker.
func DefaultChecker() *Checker {
	checkerMu.RLock()
	c := sharedCheck
	checkerMu.RUnlock()
	return c
}

// NewChecker constructs a Checker for the given "owner/repo" slug.
func NewChecker(repo string) *Checker {
	if strings.TrimSpace(repo) == "" {
		repo = defaultReleaseRepo
	}
	checkerMu.RLock()
	st := defaultStore
	checkerMu.RUnlock()

	mirrors := append([]string(nil), defaultGitHubMirrors...)
	if custom := strings.TrimSpace(os.Getenv(envGitHubMirror)); custom != "" {
		mirrors = append([]string{custom}, mirrors...)
	}

	return &Checker{
		repo:         repo,
		apiBase:      defaultGitHubAPIBase,
		mirrors:      mirrors,
		jsdelivrBase: defaultJSDelivrBase,
		hedgeDelay:   directHedgeDelay,
		httpClient: &http.Client{
			Timeout: updateCheckTimeout,
		},
		store:       st,
		cacheTTL:    updateCacheTTL,
		currentFunc: Current,
	}
}

// SetStore replaces the KV cache store used by this checker.
func (c *Checker) SetStore(store kvstore.Store) {
	c.mu.Lock()
	c.store = store
	c.mu.Unlock()
}

// Cached returns the most recent cached UpdateStatus without performing any
// network I/O. If no fresh cache exists (or the binary version changed),
// Checked is false.
func (c *Checker) Cached() UpdateStatus {
	cur := c.currentFunc()
	c.mu.Lock()
	defer c.mu.Unlock()
	if st, ok := c.loadCacheLocked(cur); ok {
		return st
	}
	return UpdateStatus{
		Checked:        false,
		CurrentVersion: cur.Version,
	}
}

// Check queries GitHub Releases (and mirrors on failure/slowness) for the
// latest version. When force is false and a fresh (<24h) cache exists for the
// current version, it returns the cached status immediately.
func (c *Checker) Check(ctx context.Context, force bool) UpdateStatus {
	cur := c.currentFunc()
	if !force {
		c.mu.Lock()
		if st, ok := c.loadCacheLocked(cur); ok {
			c.mu.Unlock()
			return st
		}
		c.mu.Unlock()
	}

	rel, err := c.fetchLatest(ctx)
	now := time.Now().UTC()
	status := UpdateStatus{
		Checked:        true,
		CheckedAt:      now,
		CurrentVersion: cur.Version,
	}
	if err != nil {
		status.Error = err.Error()
		return status
	}

	status.LatestVersion = strings.TrimSpace(rel.TagName)
	status.ReleaseURL = strings.TrimSpace(rel.HTMLURL)
	if status.ReleaseURL == "" && status.LatestVersion != "" {
		status.ReleaseURL = fmt.Sprintf("https://github.com/%s/releases/tag/%s", c.repo, status.LatestVersion)
	}
	if rel.PublishedAt != "" {
		if ts, parseErr := time.Parse(time.RFC3339, rel.PublishedAt); parseErr == nil {
			status.LatestPublishedAt = ts.UTC()
		}
	}
	if status.LatestVersion != "" {
		status.HasUpdate = isNewer(cur.Version, status.LatestVersion)
	}

	c.mu.Lock()
	c.saveCacheLocked(status)
	c.mu.Unlock()
	return status
}

func (c *Checker) buildSources() []releaseSource {
	directURL := strings.TrimRight(c.apiBase, "/") + "/repos/" + c.repo + "/releases/latest"
	sources := make([]releaseSource, 0, len(c.mirrors)+2)
	sources = append(sources, releaseSource{
		name: "github",
		url:  directURL,
	})

	seen := map[string]struct{}{directURL: {}}
	for _, raw := range c.mirrors {
		mirrorURL := formatMirrorURL(raw, directURL)
		if mirrorURL == "" {
			continue
		}
		if _, dup := seen[mirrorURL]; dup {
			continue
		}
		seen[mirrorURL] = struct{}{}
		sources = append(sources, releaseSource{
			name: raw,
			url:  mirrorURL,
		})
	}
	if jsd := strings.TrimRight(strings.TrimSpace(c.jsdelivrBase), "/"); jsd != "" {
		sources = append(sources, releaseSource{
			name:     "jsdelivr",
			url:      jsd + "/v1/packages/gh/" + c.repo,
			jsdelivr: true,
		})
	}
	return sources
}

func formatMirrorURL(mirror, targetURL string) string {
	m := strings.TrimSpace(mirror)
	if m == "" {
		return ""
	}
	if strings.Contains(m, "{url}") {
		return strings.ReplaceAll(m, "{url}", targetURL)
	}
	return strings.TrimRight(m, "/") + "/" + targetURL
}

// fetchLatest tries direct GitHub first and hedges into configured mirrors and
// jsDelivr CDN if direct fails or does not answer within hedgeDelay.
func (c *Checker) fetchLatest(ctx context.Context) (*githubLatestRelease, error) {
	sources := c.buildSources()
	if len(sources) == 0 {
		return nil, errors.New("未配置更新源")
	}
	if len(sources) == 1 {
		return c.fetchFromSource(ctx, sources[0])
	}

	type attempt struct {
		rel *githubLatestRelease
		err error
	}

	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan attempt, len(sources))
	var wg sync.WaitGroup
	launch := func(src releaseSource) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, err := c.fetchFromSource(reqCtx, src)
			ch <- attempt{rel: rel, err: err}
		}()
	}

	// Start with direct GitHub; if it answers quickly, mirrors are never hit.
	launch(sources[0])
	pending := 1
	mirrorsLaunched := false
	launchMirrors := func() {
		if mirrorsLaunched {
			return
		}
		mirrorsLaunched = true
		for _, src := range sources[1:] {
			launch(src)
			pending++
		}
	}

	var hedgeTimer *time.Timer
	var hedgeCh <-chan time.Time
	if c.hedgeDelay > 0 {
		hedgeTimer = time.NewTimer(c.hedgeDelay)
		defer hedgeTimer.Stop()
		hedgeCh = hedgeTimer.C
	} else {
		launchMirrors()
	}

	var lastErr error
	for pending > 0 {
		select {
		case res := <-ch:
			pending--
			if res.err == nil {
				cancel()
				go wg.Wait()
				return res.rel, nil
			}
			lastErr = res.err
			// Direct source failed quickly — immediately fan out to mirrors.
			launchMirrors()
		case <-hedgeCh:
			hedgeCh = nil
			launchMirrors()
		case <-ctx.Done():
			cancel()
			go wg.Wait()
			return nil, fmt.Errorf("检查更新已取消: %w", ctx.Err())
		}
	}

	if lastErr == nil {
		lastErr = errors.New("所有更新源均不可用")
	}
	return nil, lastErr
}

func (c *Checker) fetchFromSource(ctx context.Context, src releaseSource) (*githubLatestRelease, error) {
	if src.jsdelivr {
		return c.fetchJSDelivr(ctx, src.url)
	}
	return c.fetchGitHubAPI(ctx, src.url)
}

func (c *Checker) fetchGitHubAPI(ctx context.Context, url string) (*githubLatestRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("构建更新请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "pinecode/"+Token())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接到 GitHub Releases: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		// Repository has no published stable release yet; treat cleanly as no release.
		return &githubLatestRelease{}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("GitHub Releases 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	var rel githubLatestRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析版本信息失败: %w", err)
	}
	if rel.Draft {
		return &githubLatestRelease{}, nil
	}
	return &rel, nil
}

// fetchJSDelivr queries jsDelivr's GitHub package metadata CDN and picks the
// highest stable SemVer tag. This avoids GitHub's 60 req/hr IP rate limit and
// stays reachable in regions where api.github.com is blocked.
func (c *Checker) fetchJSDelivr(ctx context.Context, url string) (*githubLatestRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("构建 jsDelivr 请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "pinecode/"+Token())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接到 jsDelivr 镜像: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return &githubLatestRelease{}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("jsDelivr 镜像返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	var pkg jsDelivrPackage
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&pkg); err != nil {
		return nil, fmt.Errorf("解析 jsDelivr 版本列表失败: %w", err)
	}

	var best *semver.Version
	for _, entry := range pkg.Versions {
		sv, parseErr := semver.NewVersion(strings.TrimSpace(entry.Version))
		if parseErr != nil || sv.Prerelease() != "" {
			continue
		}
		if best == nil || sv.GreaterThan(best) {
			best = sv
		}
	}
	if best == nil {
		return &githubLatestRelease{}, nil
	}
	tag := "v" + best.String()
	return &githubLatestRelease{
		TagName: tag,
		HTMLURL: fmt.Sprintf("https://github.com/%s/releases/tag/%s", c.repo, tag),
	}, nil
}

func (c *Checker) loadCacheLocked(cur Info) (UpdateStatus, bool) {
	if c.memCached != nil && c.isFresh(*c.memCached, cur.Version) {
		return *c.memCached, true
	}
	if c.store == nil {
		return UpdateStatus{}, false
	}
	raw, ok, err := c.store.Get(updateCacheKey)
	if err != nil || !ok || len(raw) == 0 {
		return UpdateStatus{}, false
	}
	var st UpdateStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return UpdateStatus{}, false
	}
	if !c.isFresh(st, cur.Version) {
		return UpdateStatus{}, false
	}
	// Re-evaluate HasUpdate against current binary in case build metadata changed.
	if st.LatestVersion != "" {
		st.HasUpdate = isNewer(cur.Version, st.LatestVersion)
	}
	c.memCached = &st
	return st, true
}

func (c *Checker) saveCacheLocked(st UpdateStatus) {
	cp := st
	c.memCached = &cp
	if c.store == nil {
		return
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = c.store.Set(updateCacheKey, raw, c.cacheTTL)
}

func (c *Checker) isFresh(st UpdateStatus, currentVersion string) bool {
	if !st.Checked || st.Error != "" {
		return false
	}
	if st.CurrentVersion != currentVersion {
		return false
	}
	if st.CheckedAt.IsZero() {
		return false
	}
	return time.Since(st.CheckedAt) < c.cacheTTL
}

// isNewer reports whether latest is strictly greater than current per SemVer 2.0.
func isNewer(current, latest string) bool {
	cur, err1 := semver.NewVersion(strings.TrimSpace(current))
	lat, err2 := semver.NewVersion(strings.TrimSpace(latest))
	if err1 != nil || err2 != nil {
		return false
	}
	return lat.GreaterThan(cur)
}
