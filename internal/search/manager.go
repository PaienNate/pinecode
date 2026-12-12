package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fy0/bluge"
	"github.com/fy0/bluge/analysis/lang/cjk"
	"github.com/fy0/bluge/index"
	"gorm.io/gorm"
)

const (
	settingsFileName = "search-settings.json"
	searchDirName    = "search"
	indexSubDirName  = "index"
	metaFileName     = "meta.json"

	backfillBatchSize   = 200
	backfillBatchPause  = 5 * time.Millisecond
	maxLatencySamples   = 512
	maxCandidateDocs    = 250
	defaultResultLimit  = 30
	maxResultLimit      = 100
	defaultSnippetRunes = 180
	titleQueryBoost     = 3.0
	userRoleScoreBoost  = 1.2
	exactAndMatchBoost  = 2.5
	metaVersion         = 1
)

// persistedMeta is saved inside data/search/meta.json so removing data/search/
// resets both the bluge segments and all index/query metadata atomically.
type persistedMeta struct {
	Version          int       `json:"version"`
	WatermarkRowID   int64     `json:"watermarkRowID"`
	IndexedDocs      int64     `json:"indexedDocs"`
	UserDocs         int64     `json:"userDocs"`
	AssistantDocs    int64     `json:"assistantDocs"`
	SessionTitleDocs int64     `json:"sessionTitleDocs"`
	SkippedDocs      int64     `json:"skippedDocs"`
	LastBuildMs      int64     `json:"lastBuildMs"`
	LastSyncAt       int64     `json:"lastSyncAt"`
	LastSyncMs       int64     `json:"lastSyncMs"`
	SyncBatches      int64     `json:"syncBatches"`
	TotalQueries     int64     `json:"totalQueries"`
	HitQueries       int64     `json:"hitQueries"`
	ZeroHitQueries   int64     `json:"zeroHitQueries"`
	LastLatencyMs    float64   `json:"lastLatencyMs"`
	LatencySamples   []float64 `json:"latencySamples,omitempty"`
}

// Manager coordinates the optional fy0/bluge conversation index, background
// watermark backfill, incremental updates, statistics and search queries.
type Manager struct {
	dataDir     string
	rdbProvider func() (*gorm.DB, error)

	// mu protects writer, enabled, state, lastError, and worker lifecycle.
	// Searches acquire RLock so Close()/Clear()/Rebuild() wait cleanly for
	// in-flight readers before unmapping/deleting files (required on Windows).
	mu           sync.RWMutex
	writer       *bluge.Writer
	enabled      bool
	state        string
	lastError    string
	parentCtx    context.Context
	workerCancel context.CancelFunc
	workerDone   chan struct{}

	// Async worker notification channels.
	wakeCh   chan struct{}
	deleteCh chan string
	titleCh  chan string
	pruneCh  chan string

	// statsMu guards meta and live backfill progress.
	statsMu          sync.Mutex
	meta             persistedMeta
	backfillStart    time.Time
	backfillTarget   int64
	backfillTotal    int64
	backfillDone     int64
	indexedSessions  map[string]struct{}
	metaDirtyCount   int
	dbOverviewAt     time.Time
	cachedDBMessages int64
	cachedDBSessions int64
	cachedMaxRowID   int64
}

// NewManager creates a Manager rooted at dataDir (e.g. "./data").
// By default global search is disabled until enabled in settings.
func NewManager(dataDir string, rdbProvider func() (*gorm.DB, error)) *Manager {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "./data"
	}
	m := &Manager{
		dataDir:         dataDir,
		rdbProvider:     rdbProvider,
		state:           StateDisabled,
		wakeCh:          make(chan struct{}, 1),
		deleteCh:        make(chan string, 128),
		titleCh:         make(chan string, 128),
		pruneCh:         make(chan string, 256),
		indexedSessions: make(map[string]struct{}),
	}
	m.loadSettings()
	m.loadMeta()
	return m
}

func (m *Manager) settingsPath() string { return filepath.Join(m.dataDir, settingsFileName) }
func (m *Manager) searchDir() string    { return filepath.Join(m.dataDir, searchDirName) }
func (m *Manager) indexDir() string     { return filepath.Join(m.searchDir(), indexSubDirName) }
func (m *Manager) metaPath() string     { return filepath.Join(m.searchDir(), metaFileName) }

// Start attaches the server lifetime context and starts indexing if already enabled.
func (m *Manager) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	m.parentCtx = ctx
	shouldStart := m.enabled
	m.mu.Unlock()

	if shouldStart {
		if err := m.startLockedExternal(); err != nil {
			log.Printf("global search startup failed: %v", err)
		}
	}
}

// Serve binds the manager to ctx for use under a suture.Supervisor, starting
// background indexing when enabled and closing handles cleanly on cancellation.
func (m *Manager) Serve(ctx context.Context) error {
	m.Start(ctx)
	<-ctx.Done()
	_ = m.Close()
	return ctx.Err()
}

// Close stops background indexing and closes the bluge writer cleanly.
func (m *Manager) Close() error {
	m.stopWorker()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writer != nil {
		err := m.writer.Close()
		m.writer = nil
		return err
	}
	return nil
}

// SetEnabled turns global search on or off.
// Disabling closes handles and stops background work while preserving index
// files on disk so re-enabling only catches up new rows.
func (m *Manager) SetEnabled(enabled bool) (Status, error) {
	if err := m.saveSettings(Settings{Enabled: enabled}); err != nil {
		return m.Status(), err
	}

	if !enabled {
		m.stopWorker()
		m.mu.Lock()
		m.enabled = false
		m.state = StateDisabled
		m.lastError = ""
		if m.writer != nil {
			_ = m.writer.Close()
			m.writer = nil
		}
		m.mu.Unlock()
		return m.Status(), nil
	}

	m.mu.Lock()
	alreadyRunning := m.enabled && m.writer != nil && m.workerDone != nil
	m.enabled = true
	m.mu.Unlock()

	if alreadyRunning {
		m.NotifyEntryAppended()
		return m.Status(), nil
	}
	if err := m.startLockedExternal(); err != nil {
		return m.Status(), err
	}
	return m.Status(), nil
}

// Rebuild wipes the index directory and re-indexes all sessions and messages
// asynchronously from watermark 0.
func (m *Manager) Rebuild() (Status, error) {
	m.stopWorker()

	m.mu.Lock()
	if m.writer != nil {
		_ = m.writer.Close()
		m.writer = nil
	}
	if err := os.RemoveAll(m.searchDir()); err != nil {
		m.mu.Unlock()
		return m.Status(), fmt.Errorf("remove search dir: %w", err)
	}
	m.resetMetaLocked()
	m.enabled = true
	m.lastError = ""
	m.mu.Unlock()

	if err := m.saveSettings(Settings{Enabled: true}); err != nil {
		return m.Status(), err
	}
	if err := m.startLockedExternal(); err != nil {
		return m.Status(), err
	}
	return m.Status(), nil
}

// Clear disables search, closes all bluge handles, deletes the index directory
// from disk and resets all statistics.
func (m *Manager) Clear() (Status, error) {
	m.stopWorker()

	m.mu.Lock()
	m.enabled = false
	m.state = StateDisabled
	m.lastError = ""
	if m.writer != nil {
		_ = m.writer.Close()
		m.writer = nil
	}
	err := os.RemoveAll(m.searchDir())
	m.resetMetaLocked()
	m.mu.Unlock()

	if saveErr := m.saveSettings(Settings{Enabled: false}); saveErr != nil && err == nil {
		err = saveErr
	}
	return m.Status(), err
}

// NotifyEntryAppended wakes the background indexer if search is enabled.
func (m *Manager) NotifyEntryAppended() {
	m.statsMu.Lock()
	m.dbOverviewAt = time.Time{}
	m.statsMu.Unlock()
	m.mu.RLock()
	on := m.enabled && m.writer != nil
	m.mu.RUnlock()
	if !on {
		return
	}
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

// NotifySessionTitleChanged queues a single session title document refresh.
func (m *Manager) NotifySessionTitleChanged(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	m.mu.RLock()
	on := m.enabled && m.writer != nil
	m.mu.RUnlock()
	if !on {
		return
	}
	select {
	case m.titleCh <- sessionID:
	default:
		// If channel is full, fall back to a wake signal.
		m.NotifyEntryAppended()
	}
}

// NotifySessionDeleted queues removal of all indexed documents for a session.
func (m *Manager) NotifySessionDeleted(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	m.statsMu.Lock()
	m.dbOverviewAt = time.Time{}
	m.statsMu.Unlock()
	m.mu.RLock()
	on := m.enabled && m.writer != nil
	m.mu.RUnlock()
	if !on {
		return
	}
	select {
	case m.deleteCh <- sessionID:
	default:
	}
}

func (m *Manager) queuePruneDoc(docID string) {
	if docID == "" {
		return
	}
	select {
	case m.pruneCh <- docID:
	default:
	}
}

func (m *Manager) startLockedExternal() error {
	// Ensure no stale worker is running before reopening.
	m.stopWorker()

	if err := os.MkdirAll(m.indexDir(), 0o755); err != nil {
		m.setError(fmt.Errorf("create index dir: %w", err))
		return err
	}

	m.loadMeta()

	// Check if DB was vacuumed/replaced so watermark exceeds current max rowid.
	dbTotal, _, maxRowID := m.queryDBOverview()
	m.statsMu.Lock()
	staleWatermark := m.meta.WatermarkRowID > maxRowID || (m.meta.Version != 0 && m.meta.Version != metaVersion)
	m.statsMu.Unlock()
	if staleWatermark {
		_ = os.RemoveAll(m.searchDir())
		if err := os.MkdirAll(m.indexDir(), 0o755); err != nil {
			m.setError(fmt.Errorf("recreate index dir: %w", err))
			return err
		}
		m.resetMetaLocked()
	}

	cfg := bluge.DefaultConfig(m.indexDir())
	cfg.DefaultSearchAnalyzer = cjk.Analyzer()
	writer, err := bluge.OpenWriter(cfg)
	if err != nil {
		// Corrupted or incompatible index directory: wipe and recreate automatically.
		log.Printf("global search index open failed (%v), recreating directory", err)
		_ = os.RemoveAll(m.searchDir())
		if mkErr := os.MkdirAll(m.indexDir(), 0o755); mkErr != nil {
			m.setError(mkErr)
			return mkErr
		}
		m.resetMetaLocked()
		writer, err = bluge.OpenWriter(cfg)
		if err != nil {
			m.setError(err)
			return err
		}
	}

	m.mu.Lock()
	parent := m.parentCtx
	if parent == nil {
		parent = context.Background()
	}
	workerCtx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	m.writer = writer
	m.workerCancel = cancel
	m.workerDone = done
	m.lastError = ""
	m.statsMu.Lock()
	needsBackfill := m.meta.WatermarkRowID < maxRowID || m.meta.LastSyncAt == 0
	if needsBackfill {
		m.state = StateIndexing
		m.backfillStart = time.Now()
		m.backfillTarget = maxRowID
		m.backfillTotal = m.countRowsAfter(m.meta.WatermarkRowID)
		if m.backfillTotal == 0 && dbTotal > 0 && m.meta.WatermarkRowID == 0 {
			m.backfillTotal = dbTotal
		}
		m.backfillDone = 0
	} else {
		m.state = StateReady
	}
	m.statsMu.Unlock()
	m.mu.Unlock()

	go m.runWorker(workerCtx, done)
	return nil
}

func (m *Manager) stopWorker() {
	m.mu.Lock()
	cancel := m.workerCancel
	done := m.workerDone
	m.workerCancel = nil
	m.workerDone = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (m *Manager) setError(err error) {
	m.mu.Lock()
	m.state = StateError
	if err != nil {
		m.lastError = err.Error()
	}
	m.mu.Unlock()
}

func (m *Manager) runWorker(ctx context.Context, done chan struct{}) {
	defer close(done)

	// Step 1: initial sync of session titles + historical entries catch-up.
	if err := m.syncAllSessionTitles(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("global search title sync error: %v", err)
	}
	if err := m.catchUp(ctx, true); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("global search backfill error: %v", err)
		m.setError(err)
	}

	// Step 2: event-driven incremental loop with a 30s safety sweep.
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			m.saveMeta()
			return
		case <-m.wakeCh:
			if err := m.catchUp(ctx, false); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("global search incremental sync error: %v", err)
			}
		case sid := <-m.titleCh:
			if err := m.upsertSessionTitle(ctx, sid); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("global search title update error (%s): %v", sid, err)
			}
		case sid := <-m.deleteCh:
			if err := m.deleteSessionDocs(ctx, sid); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("global search delete session error (%s): %v", sid, err)
			}
		case docID := <-m.pruneCh:
			m.pruneSingleDoc(docID)
		case <-ticker.C:
			if err := m.catchUp(ctx, false); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("global search sweep error: %v", err)
			}
		}
	}
}

type entryRow struct {
	RowID     int64  `gorm:"column:rowid"`
	ID        string `gorm:"column:id"`
	SessionID string `gorm:"column:session_id"`
	Seq       int64  `gorm:"column:seq"`
	Created   int64  `gorm:"column:created"`
	Data      string `gorm:"column:data"`
}

type sessionMetaRow struct {
	ID          string `gorm:"column:id"`
	ProjectID   string `gorm:"column:project_id"`
	Directory   string `gorm:"column:directory"`
	Title       string `gorm:"column:title"`
	TimeUpdated int64  `gorm:"column:time_updated"`
}

func (m *Manager) syncAllSessionTitles(ctx context.Context) error {
	rdb, err := m.rdb()
	if err != nil {
		return err
	}
	var sessions []sessionMetaRow
	if err := rdb.WithContext(ctx).
		Table("session").
		Select("id, project_id, directory, title, time_updated").
		Find(&sessions).Error; err != nil {
		return err
	}
	if len(sessions) == 0 {
		return nil
	}

	m.mu.RLock()
	w := m.writer
	m.mu.RUnlock()
	if w == nil {
		return nil
	}

	batch := index.NewBatch()
	count := int64(0)
	for _, s := range sessions {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if strings.TrimSpace(s.Title) == "" {
			continue
		}
		doc := buildSessionTitleDoc(s)
		batch.Update(doc.ID(), doc)
		count++
	}
	if count == 0 {
		return nil
	}
	if err := w.Batch(batch); err != nil {
		return err
	}
	m.statsMu.Lock()
	m.meta.SessionTitleDocs = count
	for _, s := range sessions {
		m.indexedSessions[s.ID] = struct{}{}
	}
	m.statsMu.Unlock()
	return nil
}

func (m *Manager) upsertSessionTitle(ctx context.Context, sessionID string) error {
	rdb, err := m.rdb()
	if err != nil {
		return err
	}
	var s sessionMetaRow
	err = rdb.WithContext(ctx).
		Table("session").
		Select("id, project_id, directory, title, time_updated").
		Where("id = ?", sessionID).
		Take(&s).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return m.deleteSessionDocs(ctx, sessionID)
		}
		return err
	}

	m.mu.RLock()
	w := m.writer
	m.mu.RUnlock()
	if w == nil {
		return nil
	}

	docID := bluge.Identifier("ses:" + s.ID)
	if strings.TrimSpace(s.Title) == "" {
		return w.Delete(docID)
	}
	doc := buildSessionTitleDoc(s)
	if err := w.Update(doc.ID(), doc); err != nil {
		return err
	}
	m.statsMu.Lock()
	m.indexedSessions[s.ID] = struct{}{}
	m.meta.LastSyncAt = time.Now().UnixMilli()
	m.statsMu.Unlock()
	m.saveMeta()
	return nil
}

func (m *Manager) catchUp(ctx context.Context, isInitial bool) error {
	rdb, err := m.rdb()
	if err != nil {
		return err
	}

	startTime := time.Now()
	sessionProjects := make(map[string]string)
	loadProjectID := func(sessionID string) string {
		if pid, ok := sessionProjects[sessionID]; ok {
			return pid
		}
		var s sessionMetaRow
		if err := rdb.WithContext(ctx).
			Table("session").
			Select("id, project_id, title, time_updated").
			Where("id = ?", sessionID).
			Take(&s).Error; err == nil {
			sessionProjects[sessionID] = s.ProjectID
			// Also ensure session title is indexed for newly created sessions.
			if strings.TrimSpace(s.Title) != "" {
				m.mu.RLock()
				w := m.writer
				m.mu.RUnlock()
				if w != nil {
					doc := buildSessionTitleDoc(s)
					_ = w.Update(doc.ID(), doc)
				}
			}
			return s.ProjectID
		}
		sessionProjects[sessionID] = ""
		return ""
	}

	m.statsMu.Lock()
	watermark := m.meta.WatermarkRowID
	if isInitial {
		m.backfillStart = startTime
		m.backfillDone = 0
		m.backfillTotal = m.countRowsAfter(watermark)
	}
	m.statsMu.Unlock()

	totalProcessed := int64(0)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		var rows []entryRow
		err := rdb.WithContext(ctx).
			Raw(`SELECT rowid, id, session_id, seq, created, data
			     FROM session_entry
			     WHERE rowid > ? AND type = 'message'
			     ORDER BY rowid ASC
			     LIMIT ?`, watermark, backfillBatchSize).
			Scan(&rows).Error
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}

		m.mu.RLock()
		w := m.writer
		m.mu.RUnlock()
		if w == nil {
			return nil
		}

		batchStart := time.Now()
		batch := index.NewBatch()
		var batchIndexed, batchUser, batchAssistant, batchSkipped int64
		var batchSessions []string

		for _, row := range rows {
			if row.RowID > watermark {
				watermark = row.RowID
			}
			role, text, ok := ExtractMessageText(row.Data)
			if !ok {
				batchSkipped++
				continue
			}
			projectID := loadProjectID(row.SessionID)
			doc := buildMessageDoc(row, projectID, role, text)
			batch.Update(doc.ID(), doc)
			batchIndexed++
			if role == "user" {
				batchUser++
			} else {
				batchAssistant++
			}
			batchSessions = append(batchSessions, row.SessionID)
		}

		if batchIndexed > 0 {
			if err := w.Batch(batch); err != nil {
				return err
			}
		}

		batchMs := time.Since(batchStart).Milliseconds()
		totalProcessed += int64(len(rows))

		m.statsMu.Lock()
		m.meta.Version = metaVersion
		m.meta.WatermarkRowID = watermark
		m.meta.IndexedDocs += batchIndexed
		m.meta.UserDocs += batchUser
		m.meta.AssistantDocs += batchAssistant
		m.meta.SkippedDocs += batchSkipped
		m.meta.SyncBatches++
		m.meta.LastSyncAt = time.Now().UnixMilli()
		m.meta.LastSyncMs = batchMs
		m.backfillDone += int64(len(rows))
		for _, sid := range batchSessions {
			m.indexedSessions[sid] = struct{}{}
		}
		m.statsMu.Unlock()

		m.saveMeta()

		if len(rows) < backfillBatchSize {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backfillBatchPause):
		}
	}

	elapsedMs := time.Since(startTime).Milliseconds()
	m.mu.Lock()
	if m.enabled && m.writer != nil {
		m.state = StateReady
		m.lastError = ""
	}
	m.mu.Unlock()

	m.statsMu.Lock()
	m.meta.Version = metaVersion
	if isInitial {
		m.meta.LastBuildMs = elapsedMs
		m.backfillDone = m.backfillTotal
	}
	if totalProcessed > 0 || m.meta.LastSyncAt == 0 {
		m.meta.LastSyncAt = time.Now().UnixMilli()
		m.meta.LastSyncMs = elapsedMs
	}
	m.statsMu.Unlock()
	m.saveMeta()
	return nil
}

func (m *Manager) deleteSessionDocs(ctx context.Context, sessionID string) error {
	m.mu.RLock()
	w := m.writer
	if w == nil {
		m.mu.RUnlock()
		return nil
	}
	reader, err := w.Reader()
	if err != nil {
		m.mu.RUnlock()
		return err
	}

	q := bluge.NewTermQuery(sessionID).SetField("session_id")
	dmi, err := reader.Search(ctx, bluge.NewAllMatches(q))
	if err != nil {
		_ = reader.Close()
		m.mu.RUnlock()
		return err
	}

	var docIDs []string
	var removedUser, removedAssistant, removedTitles int64
	for {
		next, nextErr := dmi.Next()
		if nextErr != nil || next == nil {
			break
		}
		var id, docType, role string
		_ = next.VisitStoredFields(func(field string, value []byte) bool {
			switch field {
			case "_id":
				id = string(value)
			case "doc_type":
				docType = string(value)
			case "role":
				role = string(value)
			}
			return true
		})
		if id != "" {
			docIDs = append(docIDs, id)
			switch docType {
			case "session":
				removedTitles++
			case "message":
				switch role {
				case "user":
					removedUser++
				case "assistant":
					removedAssistant++
				}
			}
		}
	}
	_ = reader.Close()

	if len(docIDs) == 0 {
		m.mu.RUnlock()
		return nil
	}
	batch := index.NewBatch()
	for _, id := range docIDs {
		batch.Delete(bluge.Identifier(id))
	}
	err = w.Batch(batch)
	m.mu.RUnlock()
	if err != nil {
		return err
	}

	m.statsMu.Lock()
	m.meta.UserDocs = max(0, m.meta.UserDocs-removedUser)
	m.meta.AssistantDocs = max(0, m.meta.AssistantDocs-removedAssistant)
	m.meta.IndexedDocs = max(0, m.meta.IndexedDocs-(removedUser+removedAssistant))
	m.meta.SessionTitleDocs = max(0, m.meta.SessionTitleDocs-removedTitles)
	delete(m.indexedSessions, sessionID)
	m.meta.LastSyncAt = time.Now().UnixMilli()
	m.statsMu.Unlock()
	m.saveMeta()
	return nil
}

func (m *Manager) pruneSingleDoc(docID string) {
	m.mu.RLock()
	w := m.writer
	if w != nil {
		_ = w.Delete(bluge.Identifier(docID))
	}
	m.mu.RUnlock()
}

func buildSessionTitleDoc(s sessionMetaRow) *bluge.Document {
	doc := bluge.NewDocument("ses:" + s.ID)
	doc.AddField(bluge.NewKeywordField("doc_type", "session").StoreValue())
	doc.AddField(bluge.NewKeywordField("session_id", s.ID).StoreValue())
	doc.AddField(bluge.NewKeywordField("project_id", s.ProjectID).StoreValue())
	doc.AddField(bluge.NewKeywordField("role", "title").StoreValue())
	doc.AddField(bluge.NewNumericField("created_at", float64(s.TimeUpdated)).StoreValue())
	// Do NOT store raw title text in bluge; hydrate from SQLite on hit.
	doc.AddField(bluge.NewTextField("title", s.Title).WithAnalyzer(cjk.Analyzer()))
	return doc
}

func buildMessageDoc(row entryRow, projectID, role, text string) *bluge.Document {
	doc := bluge.NewDocument("msg:" + row.ID)
	doc.AddField(bluge.NewKeywordField("doc_type", "message").StoreValue())
	doc.AddField(bluge.NewKeywordField("entry_id", row.ID).StoreValue())
	doc.AddField(bluge.NewKeywordField("session_id", row.SessionID).StoreValue())
	doc.AddField(bluge.NewKeywordField("project_id", projectID).StoreValue())
	doc.AddField(bluge.NewKeywordField("role", role).StoreValue())
	doc.AddField(bluge.NewNumericField("created_at", float64(row.Created)).StoreValue())
	// Intentionally NOT calling StoreValue() on body to keep index footprint small.
	doc.AddField(bluge.NewTextField("body", text).WithAnalyzer(cjk.Analyzer()))
	return doc
}

// Search queries the bluge index, hydrates top candidates from SQLite,
// highlights snippets/titles, applies relevance/recency ranking, and records
// query statistics.
func (m *Manager) Search(ctx context.Context, req QueryRequest) (QueryResponse, error) {
	started := time.Now()
	qText := strings.TrimSpace(req.Query)
	sortBy := normalizeSort(req.Sort)
	groupBy := normalizeGroupBy(req.GroupBy)
	limit := req.Limit
	if limit <= 0 {
		limit = defaultResultLimit
	}
	if limit > maxResultLimit {
		limit = maxResultLimit
	}
	offset := max(0, req.Offset)

	resp := QueryResponse{
		Query:    qText,
		GroupBy:  groupBy,
		Sort:     sortBy,
		Sessions: []SessionGroup{},
		Messages: []MessageMatch{},
	}

	m.mu.RLock()
	resp.Enabled = m.enabled
	resp.State = m.state
	w := m.writer
	if !m.enabled || w == nil {
		m.mu.RUnlock()
		return resp, nil
	}
	if m.state == StateIndexing {
		resp.Partial = true
		resp.ProgressPct = m.currentProgressLocked().Percent
	}
	if qText == "" {
		m.mu.RUnlock()
		return resp, nil
	}

	reader, err := w.Reader()
	if err != nil {
		m.mu.RUnlock()
		return resp, err
	}

	blugeQuery := buildBlugeQuery(qText, req)
	searchReq := bluge.NewTopNSearch(maxCandidateDocs, blugeQuery)
	dmi, err := reader.Search(ctx, searchReq)
	if err != nil {
		_ = reader.Close()
		m.mu.RUnlock()
		return resp, err
	}

	type rawHit struct {
		docID     string
		docType   string
		entryID   string
		sessionID string
		projectID string
		role      string
		score     float64
	}
	candidates := make([]rawHit, 0, 64)
	for {
		next, nextErr := dmi.Next()
		if nextErr != nil || next == nil {
			break
		}
		var h rawHit
		h.score = next.Score
		_ = next.VisitStoredFields(func(field string, value []byte) bool {
			switch field {
			case "_id":
				h.docID = string(value)
			case "doc_type":
				h.docType = string(value)
			case "entry_id":
				h.entryID = string(value)
			case "session_id":
				h.sessionID = string(value)
			case "project_id":
				h.projectID = string(value)
			case "role":
				h.role = string(value)
			}
			return true
		})
		if h.sessionID != "" {
			candidates = append(candidates, h)
		}
	}
	_ = reader.Close()
	m.mu.RUnlock()

	if len(candidates) == 0 {
		took := elapsedMs(started)
		resp.TookMs = took
		m.recordQueryStats(took, false)
		return resp, nil
	}

	// Hydrate raw text and metadata from SQLite read handle.
	rdb, err := m.rdb()
	if err != nil {
		return resp, err
	}

	entryIDSet := make(map[string]struct{}, len(candidates))
	sessionIDSet := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		sessionIDSet[c.sessionID] = struct{}{}
		if c.docType == "message" && c.entryID != "" {
			entryIDSet[c.entryID] = struct{}{}
		}
	}

	entryMap := m.loadEntriesByID(ctx, rdb, keysOf(entryIDSet))
	sessionMap := m.loadSessionsByID(ctx, rdb, keysOf(sessionIDSet))

	projectIDSet := make(map[string]struct{}, len(sessionMap))
	for _, s := range sessionMap {
		if s.ProjectID != "" {
			projectIDSet[s.ProjectID] = struct{}{}
		}
	}
	projectNameMap := m.loadProjectNames(ctx, rdb, keysOf(projectIDSet))

	// Resolve timeline turn anchor (userMessageID) for assistant hits.
	turnAnchorCache := make(map[string]string)
	resolveTurnMessageID := func(row entryRow, role string) string {
		if role == "user" {
			return row.ID
		}
		if cached, ok := turnAnchorCache[row.ID]; ok {
			return cached
		}
		anchor := m.findTurnUserMessageID(ctx, rdb, row.SessionID, row.Seq)
		if anchor == "" {
			anchor = row.ID
		}
		turnAnchorCache[row.ID] = anchor
		return anchor
	}

	nowMs := float64(time.Now().UnixMilli())
	recencyFactor := func(ts int64) float64 {
		if ts <= 0 {
			return 1.0
		}
		ageDays := math.Max(0, (nowMs-float64(ts))/(86400*1000))
		// Gentle freshness tie-breaker: up to +10% for brand-new messages, decaying over ~30 days.
		return 1.0 + 0.10/(1.0+ageDays/14.0)
	}

	// Build hydrated matches & session groups, pruning ghost docs whose rows no longer exist.
	type sessionAcc struct {
		group       SessionGroup
		titleScore  float64
		bodyScores  []float64
		seenEntries map[string]struct{}
	}
	groups := make(map[string]*sessionAcc, len(sessionMap))
	flatMessages := make([]MessageMatch, 0, len(candidates))

	getGroup := func(s sessionMetaRow) *sessionAcc {
		acc, ok := groups[s.ID]
		if !ok {
			pName := projectNameMap[s.ProjectID]
			if pName == "" && s.Directory != "" {
				pName = filepath.Base(s.Directory)
			}
			acc = &sessionAcc{
				group: SessionGroup{
					SessionID:       s.ID,
					SessionTitle:    s.Title,
					TitleHighlights: HighlightText(s.Title, qText),
					ProjectID:       s.ProjectID,
					ProjectName:     pName,
					Directory:       s.Directory,
					UpdatedAt:       s.TimeUpdated,
					Matches:         []MessageMatch{},
				},
				seenEntries: make(map[string]struct{}),
			}
			groups[s.ID] = acc
		}
		return acc
	}

	for _, c := range candidates {
		sess, ok := sessionMap[c.sessionID]
		if !ok {
			m.queuePruneDoc(c.docID)
			continue
		}
		// Double-check project filter against live DB value.
		if req.ProjectID != "" && sess.ProjectID != req.ProjectID {
			continue
		}

		acc := getGroup(sess)
		pName := acc.group.ProjectName

		if c.docType == "session" {
			if req.Role == "user" || req.Role == "assistant" {
				continue
			}
			score := c.score * recencyFactor(sess.TimeUpdated)
			acc.group.TitleMatched = true
			if score > acc.titleScore {
				acc.titleScore = score
			}
			if groupBy == "message" {
				flatMessages = append(flatMessages, MessageMatch{
					MessageID:     "",
					TurnMessageID: "",
					SessionID:     sess.ID,
					SessionTitle:  sess.Title,
					ProjectID:     sess.ProjectID,
					ProjectName:   pName,
					Directory:     sess.Directory,
					Role:          "title",
					Created:       sess.TimeUpdated,
					Score:         roundScore(score),
					Snippet:       HighlightText(sess.Title, qText),
				})
			}
			continue
		}

		row, ok := entryMap[c.entryID]
		if !ok {
			m.queuePruneDoc(c.docID)
			continue
		}
		if _, dup := acc.seenEntries[row.ID]; dup {
			continue
		}

		role, plainText, valid := ExtractMessageText(row.Data)
		if !valid {
			continue
		}
		if req.Role != "" && req.Role != "all" && role != req.Role {
			continue
		}
		if req.From > 0 && row.Created < req.From {
			continue
		}
		if req.To > 0 && row.Created > req.To {
			continue
		}

		score := c.score
		if role == "user" {
			score *= userRoleScoreBoost
		}
		score *= recencyFactor(row.Created)

		msg := MessageMatch{
			MessageID:     row.ID,
			TurnMessageID: resolveTurnMessageID(row, role),
			SessionID:     sess.ID,
			SessionTitle:  sess.Title,
			ProjectID:     sess.ProjectID,
			ProjectName:   pName,
			Directory:     sess.Directory,
			Role:          role,
			Created:       row.Created,
			Score:         roundScore(score),
			Snippet:       BuildSnippet(plainText, qText, defaultSnippetRunes),
		}
		acc.seenEntries[row.ID] = struct{}{}
		acc.group.Matches = append(acc.group.Matches, msg)
		acc.bodyScores = append(acc.bodyScores, score)
		flatMessages = append(flatMessages, msg)
	}

	// Compute session-level scores and sort matches inside each session.
	sessionList := make([]SessionGroup, 0, len(groups))
	for _, acc := range groups {
		if len(acc.group.Matches) == 0 && !acc.group.TitleMatched {
			continue
		}
		sort.Slice(acc.group.Matches, func(i, j int) bool {
			if sortBy == "newest" {
				if acc.group.Matches[i].Created != acc.group.Matches[j].Created {
					return acc.group.Matches[i].Created > acc.group.Matches[j].Created
				}
			}
			if acc.group.Matches[i].Score != acc.group.Matches[j].Score {
				return acc.group.Matches[i].Score > acc.group.Matches[j].Score
			}
			return acc.group.Matches[i].Created > acc.group.Matches[j].Created
		})

		sort.Slice(acc.bodyScores, func(i, j int) bool { return acc.bodyScores[i] > acc.bodyScores[j] })
		topBody := 0.0
		extraBody := 0.0
		if len(acc.bodyScores) > 0 {
			topBody = acc.bodyScores[0]
			for k := 1; k < len(acc.bodyScores) && k < 5; k++ {
				extraBody += acc.bodyScores[k] * (0.15 / float64(k))
			}
		}
		combined := math.Max(topBody, acc.titleScore) + extraBody
		// Synergy bonus when both title and body match the query.
		if acc.titleScore > 0 && topBody > 0 {
			combined += 0.25 * math.Min(acc.titleScore, topBody)
		}

		acc.group.Score = roundScore(combined)
		acc.group.HitCount = len(acc.group.Matches)
		if acc.group.TitleMatched && acc.group.HitCount == 0 {
			acc.group.HitCount = 1
		}
		sessionList = append(sessionList, acc.group)
	}

	sort.Slice(sessionList, func(i, j int) bool {
		if sortBy == "newest" {
			if sessionList[i].UpdatedAt != sessionList[j].UpdatedAt {
				return sessionList[i].UpdatedAt > sessionList[j].UpdatedAt
			}
		}
		if sessionList[i].Score != sessionList[j].Score {
			return sessionList[i].Score > sessionList[j].Score
		}
		return sessionList[i].UpdatedAt > sessionList[j].UpdatedAt
	})

	sort.Slice(flatMessages, func(i, j int) bool {
		if sortBy == "newest" {
			if flatMessages[i].Created != flatMessages[j].Created {
				return flatMessages[i].Created > flatMessages[j].Created
			}
		}
		if flatMessages[i].Score != flatMessages[j].Score {
			return flatMessages[i].Score > flatMessages[j].Score
		}
		return flatMessages[i].Created > flatMessages[j].Created
	})

	resp.TotalSessions = len(sessionList)
	totalHits := 0
	for _, s := range sessionList {
		totalHits += s.HitCount
	}
	resp.TotalHits = totalHits

	if groupBy == "message" {
		if offset < len(flatMessages) {
			end := min(len(flatMessages), offset+limit)
			resp.Messages = flatMessages[offset:end]
		}
	} else {
		if offset < len(sessionList) {
			end := min(len(sessionList), offset+limit)
			resp.Sessions = sessionList[offset:end]
		}
	}

	took := elapsedMs(started)
	resp.TookMs = took
	m.recordQueryStats(took, resp.TotalHits > 0)
	return resp, nil
}

func buildBlugeQuery(qText string, req QueryRequest) bluge.Query {
	analyzer := cjk.Analyzer()
	textClause := bluge.NewBooleanQuery()
	textClause.SetMinShould(1)

	includeTitles := req.Role == "" || req.Role == "all"
	if includeTitles {
		titleAnd := bluge.NewMatchQuery(qText).
			SetField("title").
			SetAnalyzer(analyzer).
			SetOperator(bluge.MatchQueryOperatorAnd).
			SetBoost(titleQueryBoost * exactAndMatchBoost)
		titleOr := bluge.NewMatchQuery(qText).
			SetField("title").
			SetAnalyzer(analyzer).
			SetOperator(bluge.MatchQueryOperatorOr).
			SetBoost(titleQueryBoost)
		textClause.AddShould(titleAnd, titleOr)
	}

	bodyAnd := bluge.NewMatchQuery(qText).
		SetField("body").
		SetAnalyzer(analyzer).
		SetOperator(bluge.MatchQueryOperatorAnd).
		SetBoost(exactAndMatchBoost)
	bodyOr := bluge.NewMatchQuery(qText).
		SetField("body").
		SetAnalyzer(analyzer).
		SetOperator(bluge.MatchQueryOperatorOr).
		SetBoost(1.0)
	textClause.AddShould(bodyAnd, bodyOr)

	root := bluge.NewBooleanQuery()
	root.AddMust(textClause)

	if req.Role == "user" || req.Role == "assistant" {
		root.AddFilter(bluge.NewTermQuery("message").SetField("doc_type"))
		root.AddFilter(bluge.NewTermQuery(req.Role).SetField("role"))
	}
	if strings.TrimSpace(req.ProjectID) != "" {
		root.AddFilter(bluge.NewTermQuery(strings.TrimSpace(req.ProjectID)).SetField("project_id"))
	}
	if req.From > 0 || req.To > 0 {
		minVal := bluge.MinNumeric
		maxVal := bluge.MaxNumeric
		if req.From > 0 {
			minVal = float64(req.From)
		}
		if req.To > 0 {
			maxVal = float64(req.To)
		}
		root.AddFilter(bluge.NewNumericRangeInclusiveQuery(minVal, maxVal, true, true).SetField("created_at"))
	}
	return root
}

// Status returns a complete snapshot of search configuration, live indexing
// progress, disk usage, document coverage, and query hit/latency metrics.
func (m *Manager) Status() Status {
	m.mu.RLock()
	enabled := m.enabled
	state := m.state
	lastError := m.lastError
	m.mu.RUnlock()

	totalDBMsgs, totalDBSessions, maxRowID := m.queryDBOverview()
	diskBytes, indexFiles, indexExists := m.measureDiskUsage()

	m.statsMu.Lock()
	meta := m.meta
	indexedSessCount := int64(len(m.indexedSessions))
	progress := m.currentProgressLocked()
	m.statsMu.Unlock()

	if indexedSessCount == 0 && meta.SessionTitleDocs > 0 {
		indexedSessCount = meta.SessionTitleDocs
	}
	if state == StateReady && progress.TotalRows > 0 {
		progress.ProcessedRows = progress.TotalRows
		progress.Percent = 100
	}

	avgMs, p95Ms := computeLatencyStats(meta.LatencySamples)
	hitRate := 0.0
	if meta.TotalQueries > 0 {
		hitRate = math.Round((float64(meta.HitQueries)/float64(meta.TotalQueries))*1000) / 10
	}

	return Status{
		Enabled:   enabled,
		State:     state,
		LastError: lastError,
		Progress:  progress,
		Index: IndexStats{
			IndexedDocs:      meta.IndexedDocs,
			UserDocs:         meta.UserDocs,
			AssistantDocs:    meta.AssistantDocs,
			SessionTitleDocs: meta.SessionTitleDocs,
			IndexedSessions:  indexedSessCount,
			SkippedDocs:      meta.SkippedDocs,
			TotalDBMessages:  totalDBMsgs,
			TotalDBSessions:  totalDBSessions,
			LastIndexedRowID: meta.WatermarkRowID,
			MaxDBRowID:       maxRowID,
			DiskBytes:        diskBytes,
			IndexFiles:       indexFiles,
			IndexExists:      indexExists,
			LastBuildMs:      meta.LastBuildMs,
			LastSyncAt:       meta.LastSyncAt,
			LastSyncMs:       meta.LastSyncMs,
			SyncBatches:      meta.SyncBatches,
		},
		Query: QueryStats{
			TotalQueries:   meta.TotalQueries,
			HitQueries:     meta.HitQueries,
			ZeroHitQueries: meta.ZeroHitQueries,
			HitRate:        hitRate,
			AvgLatencyMs:   avgMs,
			P95LatencyMs:   p95Ms,
			LastLatencyMs:  meta.LastLatencyMs,
		},
	}
}

func (m *Manager) currentProgressLocked() Progress {
	p := Progress{
		ProcessedRows: m.backfillDone,
		TotalRows:     m.backfillTotal,
		TargetRowID:   m.backfillTarget,
	}
	if p.TotalRows > 0 {
		if p.ProcessedRows > p.TotalRows {
			p.ProcessedRows = p.TotalRows
		}
		p.Percent = math.Round((float64(p.ProcessedRows)/float64(p.TotalRows))*1000) / 10
	}
	if !m.backfillStart.IsZero() && p.ProcessedRows > 0 {
		secs := time.Since(m.backfillStart).Seconds()
		if secs > 0.05 {
			p.DocsPerSecond = math.Round((float64(p.ProcessedRows)/secs)*10) / 10
		}
	}
	return p
}

func (m *Manager) recordQueryStats(tookMs float64, hit bool) {
	m.statsMu.Lock()
	m.meta.TotalQueries++
	if hit {
		m.meta.HitQueries++
	} else {
		m.meta.ZeroHitQueries++
	}
	m.meta.LastLatencyMs = tookMs
	m.meta.LatencySamples = append(m.meta.LatencySamples, tookMs)
	if len(m.meta.LatencySamples) > maxLatencySamples {
		m.meta.LatencySamples = m.meta.LatencySamples[len(m.meta.LatencySamples)-maxLatencySamples:]
	}
	m.metaDirtyCount++
	shouldFlush := m.metaDirtyCount >= 5 || m.meta.TotalQueries <= 3
	if shouldFlush {
		m.metaDirtyCount = 0
	}
	m.statsMu.Unlock()

	if shouldFlush {
		m.saveMeta()
	}
}

func computeLatencyStats(samples []float64) (avgMs, p95Ms float64) {
	if len(samples) == 0 {
		return 0, 0
	}
	var sum float64
	cp := make([]float64, len(samples))
	for i, v := range samples {
		sum += v
		cp[i] = v
	}
	sort.Float64s(cp)
	avgMs = math.Round((sum/float64(len(cp)))*100) / 100
	idx := int(math.Ceil(0.95*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	p95Ms = math.Round(cp[idx]*100) / 100
	return avgMs, p95Ms
}

func (m *Manager) measureDiskUsage() (bytes int64, files int64, exists bool) {
	root := m.searchDir()
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return 0, 0, false
	}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil //nolint:nilerr // skip unreadable entries while measuring disk usage
		}
		if fi, statErr := d.Info(); statErr == nil {
			bytes += fi.Size()
			files++
		}
		return nil
	})
	return bytes, files, true
}

func (m *Manager) rdb() (*gorm.DB, error) {
	if m.rdbProvider == nil {
		return nil, errors.New("search: database provider not configured")
	}
	return m.rdbProvider()
}

func (m *Manager) queryDBOverview() (totalMessages, totalSessions, maxRowID int64) {
	m.statsMu.Lock()
	if !m.dbOverviewAt.IsZero() && time.Since(m.dbOverviewAt) < 5*time.Second {
		msgs, sess, maxID := m.cachedDBMessages, m.cachedDBSessions, m.cachedMaxRowID
		m.statsMu.Unlock()
		return msgs, sess, maxID
	}
	m.statsMu.Unlock()

	rdb, err := m.rdb()
	if err != nil || rdb == nil {
		return 0, 0, 0
	}
	_ = rdb.Raw(`SELECT COUNT(*), COALESCE(MAX(rowid), 0) FROM session_entry WHERE type = 'message'`).
		Row().Scan(&totalMessages, &maxRowID)
	_ = rdb.Raw(`SELECT COUNT(*) FROM session`).Row().Scan(&totalSessions)

	m.statsMu.Lock()
	m.cachedDBMessages = totalMessages
	m.cachedDBSessions = totalSessions
	m.cachedMaxRowID = maxRowID
	m.dbOverviewAt = time.Now()
	m.statsMu.Unlock()
	return totalMessages, totalSessions, maxRowID
}

func (m *Manager) countRowsAfter(watermark int64) int64 {
	rdb, err := m.rdb()
	if err != nil || rdb == nil {
		return 0
	}
	var count int64
	_ = rdb.Raw(`SELECT COUNT(*) FROM session_entry WHERE rowid > ? AND type = 'message'`, watermark).
		Row().Scan(&count)
	return count
}

func (m *Manager) loadEntriesByID(ctx context.Context, rdb *gorm.DB, ids []string) map[string]entryRow {
	out := make(map[string]entryRow, len(ids))
	if len(ids) == 0 {
		return out
	}
	var rows []entryRow
	if err := rdb.WithContext(ctx).
		Table("session_entry").
		Select("rowid, id, session_id, seq, created, data").
		Where("id IN ?", ids).
		Find(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

func (m *Manager) loadSessionsByID(ctx context.Context, rdb *gorm.DB, ids []string) map[string]sessionMetaRow {
	out := make(map[string]sessionMetaRow, len(ids))
	if len(ids) == 0 {
		return out
	}
	var rows []sessionMetaRow
	if err := rdb.WithContext(ctx).
		Table("session").
		Select("id, project_id, directory, title, time_updated").
		Where("id IN ?", ids).
		Find(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

func (m *Manager) loadProjectNames(ctx context.Context, rdb *gorm.DB, ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out
	}
	type projectRow struct {
		ID       string `gorm:"column:id"`
		Name     string `gorm:"column:name"`
		Worktree string `gorm:"column:worktree"`
	}
	var rows []projectRow
	if err := rdb.WithContext(ctx).
		Table("project").
		Select("id, name, worktree").
		Where("id IN ?", ids).
		Find(&rows).Error; err != nil {
		return out
	}
	for _, p := range rows {
		name := strings.TrimSpace(p.Name)
		if name == "" && p.Worktree != "" {
			name = filepath.Base(p.Worktree)
		}
		out[p.ID] = name
	}
	return out
}

func (m *Manager) findTurnUserMessageID(ctx context.Context, rdb *gorm.DB, sessionID string, seq int64) string {
	var rows []entryRow
	if err := rdb.WithContext(ctx).
		Table("session_entry").
		Select("id, data").
		Where("session_id = ? AND seq <= ? AND type = 'message'", sessionID, seq).
		Order("seq DESC").
		Limit(24).
		Find(&rows).Error; err != nil {
		return ""
	}
	for _, r := range rows {
		role, _, ok := ExtractMessageText(r.Data)
		if ok && role == "user" {
			return r.ID
		}
	}
	return ""
}

func (m *Manager) loadSettings() {
	raw, err := os.ReadFile(m.settingsPath())
	if err != nil {
		return
	}
	var s Settings
	if json.Unmarshal(raw, &s) == nil {
		m.mu.Lock()
		m.enabled = s.Enabled
		m.mu.Unlock()
	}
}

func (m *Manager) saveSettings(s Settings) error {
	if err := os.MkdirAll(m.dataDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.settingsPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.settingsPath())
}

func (m *Manager) loadMeta() {
	raw, err := os.ReadFile(m.metaPath())
	if err != nil {
		return
	}
	var pm persistedMeta
	if json.Unmarshal(raw, &pm) == nil {
		m.statsMu.Lock()
		m.meta = pm
		m.statsMu.Unlock()
	}
}

func (m *Manager) saveMeta() {
	m.statsMu.Lock()
	snapshot := m.meta
	m.statsMu.Unlock()

	if _, err := os.Stat(m.searchDir()); err != nil {
		return
	}
	raw, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return
	}
	tmp := m.metaPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, m.metaPath())
}

func (m *Manager) resetMetaLocked() {
	m.statsMu.Lock()
	m.meta = persistedMeta{Version: metaVersion}
	m.backfillStart = time.Time{}
	m.backfillTarget = 0
	m.backfillTotal = 0
	m.backfillDone = 0
	m.indexedSessions = make(map[string]struct{})
	m.metaDirtyCount = 0
	m.dbOverviewAt = time.Time{}
	m.statsMu.Unlock()
}

func normalizeSort(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "newest") {
		return "newest"
	}
	return "relevance"
}

func normalizeGroupBy(g string) string {
	if strings.EqualFold(strings.TrimSpace(g), "message") {
		return "message"
	}
	return "session"
}

func elapsedMs(start time.Time) float64 {
	return math.Round(float64(time.Since(start).Microseconds())/10.0) / 100.0
}

func roundScore(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func keysOf(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// ParseOptionalInt64 parses a decimal int64 query string or returns 0.
func ParseOptionalInt64(raw string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}
