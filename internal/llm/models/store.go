package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// CatalogFormatVersion is the schema version written to exported and
	// cached catalog JSON files.
	CatalogFormatVersion = 1

	// syncRefreshInterval is how old a models.dev cache must be before
	// background auto-sync fetches a fresh copy.
	syncRefreshInterval = 24 * time.Hour

	// syncPollInterval is how often the background loop checks whether
	// auto-sync is due.
	syncPollInterval = 6 * time.Hour

	// syncHTTPTimeout bounds a single models.dev HTTP fetch.
	syncHTTPTimeout = 60 * time.Second

	// maxCatalogBodyBytes guards against unexpectedly huge downloads/imports.
	maxCatalogBodyBytes = 32 << 20
)

// CatalogModel is the portable representation of one model's full capabilities
// and optional pricing used in cached and exported JSON documents.
type CatalogModel = ModelSpec

// CatalogDocument is the portable import/export and disk cache envelope.
type CatalogDocument struct {
	Version   int                     `json:"version"`
	Source    string                  `json:"source"`
	UpdatedAt int64                   `json:"updated_at,omitempty"`
	Models    map[string]CatalogModel `json:"models"`
}

// CatalogStatus summarizes the live state of the model specification catalog.
type CatalogStatus struct {
	Source        string
	ModelCount    int
	EmbeddedCount int
	OverrideCount int
	UpdatedAt     int64
	Syncing       bool
	LastError     string
}

type runtimeStore struct {
	mu        sync.RWMutex
	cachePath string
	overlay   map[string]ModelSpec
	source    string
	updatedAt int64
	syncing   bool
	lastError string
}

var store = &runtimeStore{
	source: "embedded",
}

func ensureEmbeddedLoaded() {
	loadOnce.Do(func() {
		table = decodeEmbeddedCatalog()
	})
}

func lookupMergedSpec(id string) (ModelSpec, bool) {
	store.mu.RLock()
	if store.overlay != nil {
		if v, ok := store.overlay[id]; ok {
			store.mu.RUnlock()
			return v, true
		}
	}
	store.mu.RUnlock()
	ensureEmbeddedLoaded()
	v, ok := table[id]
	return v, ok
}

// ConfigureStore sets the disk path for the cached/imported catalog and loads
// any existing cache file. A missing or unreadable cache file is ignored so
// offline startup always succeeds with the embedded models.dev snapshot.
// The embedded snapshot is decoded lazily on first fallback lookup/status/export
// to keep startup memory lean when a disk cache already covers lookups.
func ConfigureStore(cachePath string) error {
	cachePath = strings.TrimSpace(cachePath)

	store.mu.Lock()
	store.cachePath = cachePath
	store.overlay = nil
	store.source = "embedded"
	store.updatedAt = 0
	store.lastError = ""
	store.mu.Unlock()

	if cachePath == "" {
		return nil
	}
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	doc, err := parseCatalogDocument(raw)
	if err != nil {
		return err
	}
	applyOverlay(doc, false)
	return nil
}

// Status returns a snapshot of the current model catalog state.
func Status() CatalogStatus {
	ensureEmbeddedLoaded()
	store.mu.RLock()
	defer store.mu.RUnlock()

	mergedCount := len(table)
	if len(store.overlay) > 0 {
		seen := make(map[string]struct{}, len(table)+len(store.overlay))
		for k := range table {
			seen[k] = struct{}{}
		}
		for k := range store.overlay {
			seen[k] = struct{}{}
		}
		mergedCount = len(seen)
	}

	return CatalogStatus{
		Source:        store.source,
		ModelCount:    mergedCount,
		EmbeddedCount: len(table),
		OverrideCount: len(store.overlay),
		UpdatedAt:     store.updatedAt,
		Syncing:       store.syncing,
		LastError:     store.lastError,
	}
}

// Export returns a portable CatalogDocument containing the complete effective
// model catalog (embedded models.dev baseline merged with any active overlay).
func Export() CatalogDocument {
	ensureEmbeddedLoaded()
	store.mu.RLock()
	defer store.mu.RUnlock()

	merged := make(map[string]CatalogModel, len(table)+len(store.overlay))
	for id, spec := range table {
		merged[id] = cloneSpec(spec)
	}
	for id, spec := range store.overlay {
		merged[id] = cloneSpec(spec)
	}

	return CatalogDocument{
		Version:   CatalogFormatVersion,
		Source:    store.source,
		UpdatedAt: store.updatedAt,
		Models:    merged,
	}
}

func cloneSpec(spec ModelSpec) ModelSpec {
	out := spec
	if len(spec.InputModalities) > 0 {
		out.InputModalities = append([]string(nil), spec.InputModalities...)
	}
	if len(spec.OutputModalities) > 0 {
		out.OutputModalities = append([]string(nil), spec.OutputModalities...)
	}
	if len(spec.ReasoningEfforts) > 0 {
		out.ReasoningEfforts = append([]string(nil), spec.ReasoningEfforts...)
	}
	if spec.ToolCall != nil {
		v := *spec.ToolCall
		out.ToolCall = &v
	}
	if spec.Temperature != nil {
		v := *spec.Temperature
		out.Temperature = &v
	}
	if spec.Price != nil {
		cp := *spec.Price
		if spec.Price.Reasoning != nil {
			v := *spec.Price.Reasoning
			cp.Reasoning = &v
		}
		if spec.Price.Cached != nil {
			v := *spec.Price.Cached
			cp.Cached = &v
		}
		if spec.Price.CacheWrite != nil {
			v := *spec.Price.CacheWrite
			cp.CacheWrite = &v
		}
		out.Price = &cp
	}
	return out
}

// Import loads model specs from JSON bytes into the runtime overlay and writes
// the updated overlay to disk (when a cache path is configured).
//
// Supported input formats:
//   - PineCode exported CatalogDocument ({"version":1,"models":{...}})
//   - Raw models.dev/api.json (provider -> models -> limit/modalities/cost)
//   - Legacy compact JSON ({"id": [context_window, max_tokens, multimodal]})
//
// mode is "merge" (default, merges onto current overlay) or "replace" (replaces
// the runtime overlay while keeping the embedded models.dev snapshot as base fallback).
func Import(raw []byte, mode string) (CatalogStatus, error) {
	ensureEmbeddedLoaded()
	if len(raw) == 0 {
		return Status(), errors.New("catalog import payload is empty")
	}
	if len(raw) > maxCatalogBodyBytes {
		return Status(), fmt.Errorf("catalog import payload exceeds %d MiB limit", maxCatalogBodyBytes>>20)
	}

	parsed, err := parseAnyImportFormat(raw)
	if err != nil {
		return Status(), err
	}
	if len(parsed.Models) == 0 {
		return Status(), errors.New("imported catalog contains no models with a valid context window")
	}

	merge := strings.ToLower(strings.TrimSpace(mode)) != "replace"
	now := time.Now().UnixMilli()
	doc := CatalogDocument{
		Version:   CatalogFormatVersion,
		Source:    "imported",
		UpdatedAt: now,
		Models:    parsed.Models,
	}

	mergedDoc := applyOverlay(doc, merge)
	if err := saveOverlayToDisk(mergedDoc); err != nil {
		return Status(), err
	}
	return Status(), nil
}

// ResetCache clears any synced or imported overlay and removes the disk cache
// file, reverting cleanly to the embedded models.dev catalog.
func ResetCache() (CatalogStatus, error) {
	ensureEmbeddedLoaded()
	store.mu.Lock()
	path := store.cachePath
	store.overlay = nil
	store.source = "embedded"
	store.updatedAt = 0
	store.lastError = ""
	store.mu.Unlock()

	if path != "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return Status(), err
		}
	}
	return Status(), nil
}

// SyncNow fetches the remote models.dev API JSON (or custom sourceURL), parses
// all providers' full model specs, persists the cache to disk, and hot-swaps
// the runtime overlay. On failure, existing cached/embedded data is preserved
// untouched (offline fallback).
func SyncNow(ctx context.Context, sourceURL string) (CatalogStatus, error) {
	ensureEmbeddedLoaded()
	target := strings.TrimSpace(sourceURL)
	if target == "" {
		target = SourceURL
	}

	store.mu.Lock()
	if store.syncing {
		store.mu.Unlock()
		return Status(), errors.New("model catalog sync is already in progress")
	}
	store.syncing = true
	store.mu.Unlock()

	defer func() {
		store.mu.Lock()
		store.syncing = false
		store.mu.Unlock()
	}()

	reqCtx, cancel := context.WithTimeout(ctx, syncHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		recordSyncError(err)
		return Status(), err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PineCode/models-catalog")

	client := &http.Client{Timeout: syncHTTPTimeout}
	resp, err := client.Do(req)
	if err != nil {
		recordSyncError(err)
		return Status(), err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err = fmt.Errorf("fetch %s: HTTP %d", target, resp.StatusCode)
		recordSyncError(err)
		return Status(), err
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBodyBytes+1))
	if err != nil {
		recordSyncError(err)
		return Status(), err
	}
	if len(body) > maxCatalogBodyBytes {
		err = fmt.Errorf("fetch %s: response exceeds %d MiB", target, maxCatalogBodyBytes>>20)
		recordSyncError(err)
		return Status(), err
	}

	specs, err := extractModelsDev(body)
	if err != nil {
		recordSyncError(err)
		return Status(), err
	}

	doc := CatalogDocument{
		Version:   CatalogFormatVersion,
		Source:    "models.dev",
		UpdatedAt: time.Now().UnixMilli(),
		Models:    specs,
	}

	saved := applyOverlay(doc, false)
	if err := saveOverlayToDisk(saved); err != nil {
		recordSyncError(err)
		return Status(), err
	}
	return Status(), nil
}

// RunBackgroundSync runs the periodic models.dev catalog sync loop until ctx
// ends. Offline startups and fetch failures are silently absorbed while the
// embedded models.dev snapshot continues serving every lookup.
func RunBackgroundSync(ctx context.Context, cfgFn func() (enabled bool, sourceURL string), onUpdated func()) error {
	if ctx == nil || cfgFn == nil {
		return nil
	}
	trySync := func() {
		enabled, sourceURL := cfgFn()
		if !enabled {
			return
		}
		st := Status()
		if st.Syncing {
			return
		}
		if st.Source == "models.dev" && st.UpdatedAt > 0 && time.Since(time.UnixMilli(st.UpdatedAt)) < syncRefreshInterval {
			return
		}
		if _, err := SyncNow(ctx, sourceURL); err == nil && onUpdated != nil {
			onUpdated()
		}
	}

	// Delay slightly after boot so initial UI loads and DB startup are never
	// contended by the background catalog sync.
	initTimer := time.NewTimer(3 * time.Second)
	select {
	case <-ctx.Done():
		initTimer.Stop()
		return ctx.Err()
	case <-initTimer.C:
	}
	trySync()

	ticker := time.NewTicker(syncPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			trySync()
		}
	}
}

// StartBackgroundSync spawns RunBackgroundSync in a background goroutine.
func StartBackgroundSync(ctx context.Context, cfgFn func() (enabled bool, sourceURL string), onUpdated func()) {
	if ctx == nil || cfgFn == nil {
		return
	}
	go func() { _ = RunBackgroundSync(ctx, cfgFn, onUpdated) }()
}

// TriggerAsyncSyncIfNeeded kicks off a single non-blocking sync when the user
// flips AutoSync from off to on and the cache is missing or stale.
func TriggerAsyncSyncIfNeeded(ctx context.Context, sourceURL string, onUpdated func()) {
	st := Status()
	if st.Syncing {
		return
	}
	if st.Source == "models.dev" && st.UpdatedAt > 0 && time.Since(time.UnixMilli(st.UpdatedAt)) < syncRefreshInterval {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		if _, err := SyncNow(ctx, sourceURL); err == nil && onUpdated != nil {
			onUpdated()
		}
	}()
}

func recordSyncError(err error) {
	if err == nil {
		return
	}
	store.mu.Lock()
	store.lastError = err.Error()
	store.mu.Unlock()
}

func normalizeImportedSpec(id string, m ModelSpec) (ModelSpec, bool) {
	id = strings.TrimSpace(id)
	if id == "" || m.ContextWindow <= 0 {
		return ModelSpec{}, false
	}
	out := cloneSpec(m)
	out.ID = id
	out.MaxTokens = max(out.MaxTokens, 0)
	out.InputLimit = max(out.InputLimit, 0)
	out.InputModalities = cleanModalities(out.InputModalities)
	out.OutputModalities = cleanModalities(out.OutputModalities)
	if out.Multimodal && len(out.InputModalities) == 0 {
		out.InputModalities = []string{"text", "image"}
	} else if slices.Contains(out.InputModalities, "image") {
		out.Multimodal = true
	}
	if out.Price != nil && (out.Price.Input < 0 || out.Price.Output < 0) {
		out.Price = nil
	}
	return out, true
}

func applyOverlay(doc CatalogDocument, merge bool) CatalogDocument {
	store.mu.Lock()
	defer store.mu.Unlock()

	next := make(map[string]ModelSpec, len(doc.Models))
	if merge {
		for k, v := range store.overlay {
			next[k] = cloneSpec(v)
		}
	}
	for id, m := range doc.Models {
		if normalized, ok := normalizeImportedSpec(id, m); ok {
			next[normalized.ID] = normalized
		}
	}

	store.overlay = next
	if doc.Source != "" {
		store.source = doc.Source
	}
	store.updatedAt = doc.UpdatedAt
	store.lastError = ""

	savedModels := make(map[string]CatalogModel, len(next))
	for id, spec := range next {
		savedModels[id] = cloneSpec(spec)
	}
	return CatalogDocument{
		Version:   CatalogFormatVersion,
		Source:    store.source,
		UpdatedAt: store.updatedAt,
		Models:    savedModels,
	}
}

func saveOverlayToDisk(doc CatalogDocument) error {
	store.mu.RLock()
	path := store.cachePath
	store.mu.RUnlock()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create catalog cache dir: %w", err)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("encode catalog cache: %w", err)
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return fmt.Errorf("write catalog cache: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit catalog cache: %w", err)
	}
	return nil
}

func parseCatalogDocument(raw []byte) (CatalogDocument, error) {
	var doc CatalogDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return CatalogDocument{}, err
	}
	if len(doc.Models) == 0 {
		return CatalogDocument{}, errors.New("catalog document has no models")
	}
	return doc, nil
}

// parseAnyImportFormat auto-detects and normalizes three JSON schemas:
//  1. CatalogDocument ({"version":1,"models":{...}})
//  2. Legacy compact JSON ({"id": [contextWindow, maxTokens, multimodal]})
//  3. Raw models.dev/api.json (provider -> models -> limit/modalities/cost)
func parseAnyImportFormat(raw []byte) (CatalogDocument, error) {
	// Format 1: CatalogDocument
	var envelope struct {
		Version int                     `json:"version"`
		Models  map[string]CatalogModel `json:"models"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil && len(envelope.Models) > 0 {
		out := make(map[string]CatalogModel, len(envelope.Models))
		for id, m := range envelope.Models {
			if normalized, ok := normalizeImportedSpec(id, m); ok {
				out[normalized.ID] = normalized
			}
		}
		if len(out) > 0 {
			return CatalogDocument{Version: CatalogFormatVersion, Models: out}, nil
		}
	}

	// Format 2: Legacy compact JSON ({"id": [window, maxTokens, multimodal]})
	var compact map[string][3]int
	if err := json.Unmarshal(raw, &compact); err == nil && len(compact) > 0 {
		out := make(map[string]CatalogModel, len(compact))
		for id, e := range compact {
			if strings.TrimSpace(id) == "" || e[0] <= 0 {
				continue
			}
			inMods := []string{"text"}
			if e[2] == 1 {
				inMods = append(inMods, "image")
			}
			out[strings.TrimSpace(id)] = CatalogModel{
				ID:               strings.TrimSpace(id),
				ContextWindow:    e[0],
				MaxTokens:        max(e[1], 0),
				InputModalities:  inMods,
				OutputModalities: []string{"text"},
				Multimodal:       e[2] == 1,
			}
		}
		if len(out) > 0 {
			return CatalogDocument{Version: CatalogFormatVersion, Models: out}, nil
		}
	}

	// Format 3: Raw models.dev/api.json
	specs, err := extractModelsDev(raw)
	if err == nil && len(specs) > 0 {
		return CatalogDocument{Version: CatalogFormatVersion, Models: specs}, nil
	}

	return CatalogDocument{}, errors.New("unrecognized model catalog JSON (expected PineCode export or models.dev api.json)")
}
