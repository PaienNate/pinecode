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
	syncHTTPTimeout = 25 * time.Second

	// maxCatalogBodyBytes guards against unexpectedly huge downloads/imports.
	maxCatalogBodyBytes = 32 << 20
)

// CatalogModel is the portable representation of one model's limits and
// optional pricing used in cached and exported JSON documents.
type CatalogModel struct {
	ContextWindow int    `json:"context_window"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
	Multimodal    bool   `json:"multimodal,omitempty"`
	Price         *Price `json:"price,omitempty"`
}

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
	mu            sync.RWMutex
	cachePath     string
	overlayLimits map[string]entry
	overlayPrices map[string]Price
	source        string
	updatedAt     int64
	syncing       bool
	lastError     string
}

var store = &runtimeStore{
	source: "embedded",
}

func ensureEmbeddedLoaded() {
	loadOnce.Do(func() {
		if err := json.Unmarshal(snapshot, &table); err != nil {
			panic("models: embedded models.json: " + err.Error())
		}
	})
	priceOnce.Do(func() {
		if err := json.Unmarshal(priceSnapshot, &priceTable); err != nil {
			panic("models: embedded prices.json: " + err.Error())
		}
	})
}

func lookupMergedEntry(id string) (entry, bool) {
	ensureEmbeddedLoaded()
	store.mu.RLock()
	if store.overlayLimits != nil {
		if v, ok := store.overlayLimits[id]; ok {
			store.mu.RUnlock()
			return v, true
		}
	}
	store.mu.RUnlock()
	v, ok := table[id]
	return v, ok
}

func lookupMergedPrice(id string) (Price, bool) {
	ensureEmbeddedLoaded()
	store.mu.RLock()
	if store.overlayPrices != nil {
		if p, ok := store.overlayPrices[id]; ok {
			store.mu.RUnlock()
			return p, true
		}
	}
	store.mu.RUnlock()
	p, ok := priceTable[id]
	return p, ok
}

// ConfigureStore sets the disk path for the cached/imported catalog and loads
// any existing cache file. A missing or unreadable cache file is ignored so
// offline startup always succeeds with the embedded snapshot.
func ConfigureStore(cachePath string) error {
	ensureEmbeddedLoaded()
	cachePath = strings.TrimSpace(cachePath)

	store.mu.Lock()
	store.cachePath = cachePath
	store.overlayLimits = nil
	store.overlayPrices = nil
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

	total := len(table)
	for id := range store.overlayLimits {
		if _, exists := table[id]; !exists {
			total++
		}
	}
	src := store.source
	if src == "" {
		src = "embedded"
	}
	return CatalogStatus{
		Source:        src,
		ModelCount:    total,
		EmbeddedCount: len(table),
		OverrideCount: len(store.overlayLimits),
		UpdatedAt:     store.updatedAt,
		Syncing:       store.syncing,
		LastError:     store.lastError,
	}
}

// Export returns the full merged catalog (embedded baseline overlaid with
// synced/imported entries) in the portable JSON format.
func Export() CatalogDocument {
	ensureEmbeddedLoaded()
	store.mu.RLock()
	defer store.mu.RUnlock()

	out := make(map[string]CatalogModel, len(table)+len(store.overlayLimits))
	for id, v := range table {
		cm := CatalogModel{
			ContextWindow: v[0],
			MaxTokens:     v[1],
			Multimodal:    v[2] == 1,
		}
		if p, ok := priceTable[id]; ok {
			cp := p
			cm.Price = &cp
		}
		out[id] = cm
	}
	for id, v := range store.overlayLimits {
		cm := CatalogModel{
			ContextWindow: v[0],
			MaxTokens:     v[1],
			Multimodal:    v[2] == 1,
		}
		if p, ok := store.overlayPrices[id]; ok {
			cp := p
			cm.Price = &cp
		} else if p, ok := priceTable[id]; ok {
			cp := p
			cm.Price = &cp
		}
		out[id] = cm
	}

	src := store.source
	if src == "" {
		src = "embedded"
	}
	return CatalogDocument{
		Version:   CatalogFormatVersion,
		Source:    src,
		UpdatedAt: store.updatedAt,
		Models:    out,
	}
}

// Import loads model specs from JSON bytes into the runtime overlay and writes
// the updated overlay to disk (when a cache path is configured).
//
// Supported input formats:
//   - PineCode exported CatalogDocument ({"version":1,"models":{...}})
//   - Raw models.dev/api.json (provider -> models -> limit/cost)
//   - Compact models.json ({"id": [context_window, max_tokens, multimodal]})
//
// mode is "merge" (default, merges onto current overlay) or "replace" (replaces
// the runtime overlay while keeping the embedded snapshot as base fallback).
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
// file, reverting cleanly to the embedded catalog.
func ResetCache() (CatalogStatus, error) {
	ensureEmbeddedLoaded()
	store.mu.Lock()
	path := store.cachePath
	store.overlayLimits = nil
	store.overlayPrices = nil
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
// all providers' model limits and prices, persists the cache to disk, and
// hot-swaps the runtime overlay. On failure, existing cached/embedded data is
// preserved untouched (offline fallback).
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

	parsed, err := parseAnyImportFormat(body)
	if err != nil {
		recordSyncError(err)
		return Status(), err
	}
	if len(parsed.Models) == 0 {
		err = errors.New("remote catalog returned no models with a context window")
		recordSyncError(err)
		return Status(), err
	}

	doc := CatalogDocument{
		Version:   CatalogFormatVersion,
		Source:    "models.dev",
		UpdatedAt: time.Now().UnixMilli(),
		Models:    parsed.Models,
	}
	applyOverlay(doc, false)
	if err := saveOverlayToDisk(doc); err != nil {
		recordSyncError(err)
		return Status(), err
	}
	return Status(), nil
}

// StartBackgroundSync launches a non-blocking goroutine that keeps the local
// models.dev cache fresh when cfgFn reports auto-sync is enabled. Offline
// errors are recorded in Status().LastError and never fail startup.
func StartBackgroundSync(ctx context.Context, cfgFn func() (enabled bool, sourceURL string), onUpdated func()) {
	if ctx == nil || cfgFn == nil {
		return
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
		// Never silently overwrite a fresh manual import on startup; only
		// auto-refresh when missing or stale (>24h) and not manually imported.
		if st.Source == "imported" {
			return
		}
		if st.Source == "models.dev" && st.UpdatedAt > 0 && time.Since(time.UnixMilli(st.UpdatedAt)) < syncRefreshInterval {
			return
		}
		if _, err := SyncNow(ctx, sourceURL); err == nil && onUpdated != nil {
			onUpdated()
		}
	}

	go func() {
		// Run shortly after startup so server listening is never delayed.
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			trySync()
		}

		ticker := time.NewTicker(syncPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				trySync()
			}
		}
	}()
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

func applyOverlay(doc CatalogDocument, merge bool) CatalogDocument {
	store.mu.Lock()
	defer store.mu.Unlock()

	limits := make(map[string]entry, len(doc.Models))
	prices := make(map[string]Price)
	if merge {
		for k, v := range store.overlayLimits {
			limits[k] = v
		}
		for k, p := range store.overlayPrices {
			prices[k] = p
		}
	}
	for id, m := range doc.Models {
		id = strings.TrimSpace(id)
		if id == "" || m.ContextWindow <= 0 {
			continue
		}
		mm := 0
		if m.Multimodal {
			mm = 1
		}
		limits[id] = entry{m.ContextWindow, max(m.MaxTokens, 0), mm}
		if m.Price != nil && m.Price.Input >= 0 && m.Price.Output >= 0 {
			prices[id] = *m.Price
		}
	}

	store.overlayLimits = limits
	store.overlayPrices = prices
	if doc.Source != "" {
		store.source = doc.Source
	}
	store.updatedAt = doc.UpdatedAt
	store.lastError = ""

	savedModels := make(map[string]CatalogModel, len(limits))
	for id, v := range limits {
		cm := CatalogModel{
			ContextWindow: v[0],
			MaxTokens:     v[1],
			Multimodal:    v[2] == 1,
		}
		if p, ok := prices[id]; ok {
			cp := p
			cm.Price = &cp
		}
		savedModels[id] = cm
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
	data, err := json.MarshalIndent(doc, "", "  ")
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

// parseAnyImportFormat detects and parses:
//  1. PineCode CatalogDocument ({"version":1,"models":{"id":{"context_window":...}}})
//  2. Compact models.json ({"id": [contextWindow, maxTokens, multimodal]})
//  3. Raw models.dev/api.json ({"provider": {"models": {"id": {"limit": ...}}}})
func parseAnyImportFormat(raw []byte) (CatalogDocument, error) {
	// Format 1: CatalogDocument
	var doc CatalogDocument
	if err := json.Unmarshal(raw, &doc); err == nil && len(doc.Models) > 0 {
		valid := make(map[string]CatalogModel, len(doc.Models))
		for id, m := range doc.Models {
			id = strings.TrimSpace(id)
			if id == "" || m.ContextWindow <= 0 {
				continue
			}
			valid[id] = m
		}
		if len(valid) > 0 {
			doc.Models = valid
			return doc, nil
		}
	}

	// Format 2: Compact models.json ({"id": [window, maxTokens, multimodal]})
	var compact map[string]entry
	if err := json.Unmarshal(raw, &compact); err == nil && len(compact) > 0 {
		out := make(map[string]CatalogModel, len(compact))
		for id, v := range compact {
			id = strings.TrimSpace(id)
			if id == "" || v[0] <= 0 {
				continue
			}
			out[id] = CatalogModel{
				ContextWindow: v[0],
				MaxTokens:     max(v[1], 0),
				Multimodal:    v[2] == 1,
			}
		}
		if len(out) > 0 {
			return CatalogDocument{Version: CatalogFormatVersion, Models: out}, nil
		}
	}

	// Format 3: Raw models.dev/api.json
	limits, prices, err := extractModelsDev(raw)
	if err != nil {
		return CatalogDocument{}, fmt.Errorf("unrecognized model catalog JSON format: %w", err)
	}
	out := make(map[string]CatalogModel, len(limits))
	for id, v := range limits {
		cm := CatalogModel{
			ContextWindow: v[0],
			MaxTokens:     v[1],
			Multimodal:    v[2] == 1,
		}
		if p, ok := prices[id]; ok {
			cp := p
			cm.Price = &cp
		}
		out[id] = cm
	}
	return CatalogDocument{Version: CatalogFormatVersion, Models: out}, nil
}
