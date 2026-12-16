package model

import (
	"context"
	"encoding/json"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"auth/internal/core/memory"
)

// MemoryStore implements `memory.Store` on top of PineCode's shared SQLite DB.
type MemoryStore struct {
	writeDB func() *gorm.DB
	readDB  func() *gorm.DB
}

// NewMemoryStore creates a SQLite-backed store using the active global handles.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		writeDB: GetDB,
		readDB:  GetReadDB,
	}
}

// NewMemoryStoreWithDB constructs a store bound to an explicit GORM handle (for tests).
func NewMemoryStoreWithDB(handle *gorm.DB) *MemoryStore {
	return &MemoryStore{
		writeDB: func() *gorm.DB { return handle },
		readDB:  func() *gorm.DB { return handle },
	}
}

func (s *MemoryStore) rdb() (*gorm.DB, error) {
	h := s.readDB()
	if h == nil {
		return nil, errors.New("database is not initialized")
	}
	return h, nil
}

func (s *MemoryStore) wdb() (*gorm.DB, error) {
	h := s.writeDB()
	if h == nil {
		return nil, errors.New("database is not initialized")
	}
	return h, nil
}

// ListItems fetches memory rows matching optional SQL-level filters.
func (s *MemoryStore) ListItems(ctx context.Context, filter memory.ListFilter) ([]memory.Item, error) {
	h, err := s.rdb()
	if err != nil {
		return nil, err
	}
	q := h.WithContext(ctx).Model(&MemoryItemModel{})
	if filter.Scope != "" {
		q = q.Where("scope = ?", string(filter.Scope))
	}
	if filter.ProjectID != "" && filter.Scope == memory.ScopeProject {
		q = q.Where("project_id = ?", filter.ProjectID)
	}
	if filter.Tier != "" {
		q = q.Where("tier = ?", string(filter.Tier))
	}
	if filter.Kind != "" {
		q = q.Where("kind = ?", string(filter.Kind))
	}
	if filter.Status != "" {
		q = q.Where("status = ?", string(filter.Status))
	}

	var rows []MemoryItemModel
	if err := q.Order("updated_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]memory.Item, 0, len(rows))
	for _, r := range rows {
		out = append(out, modelToMemoryItem(r))
	}
	return out, nil
}

// GetItem fetches one memory item by ID, returning (nil, nil) if absent.
func (s *MemoryStore) GetItem(ctx context.Context, id string) (*memory.Item, error) {
	h, err := s.rdb()
	if err != nil {
		return nil, err
	}
	var row MemoryItemModel
	err = h.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	item := modelToMemoryItem(row)
	return &item, nil
}

// UpsertItem inserts or updates one memory record.
func (s *MemoryStore) UpsertItem(ctx context.Context, item memory.Item) error {
	h, err := s.wdb()
	if err != nil {
		return err
	}
	row := memoryItemToModel(item)
	return h.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}

// DeleteItem hard-deletes one memory record.
func (s *MemoryStore) DeleteItem(ctx context.Context, id string) error {
	h, err := s.wdb()
	if err != nil {
		return err
	}
	return h.WithContext(ctx).Where("id = ?", id).Delete(&MemoryItemModel{}).Error
}

// RecordHit increments recall_count and refreshes last_recalled_at & strength.
func (s *MemoryStore) RecordHit(ctx context.Context, id string, recalledAt int64, strength float64) error {
	h, err := s.wdb()
	if err != nil {
		return err
	}
	return h.WithContext(ctx).Model(&MemoryItemModel{}).Where("id = ?", id).Updates(map[string]any{
		"recall_count":     gorm.Expr("recall_count + 1"),
		"last_recalled_at": recalledAt,
		"strength":         strength,
	}).Error
}

// ListProposals lists Dream proposals filtered by optional status.
func (s *MemoryStore) ListProposals(ctx context.Context, status string, limit int) ([]memory.Proposal, error) {
	h, err := s.rdb()
	if err != nil {
		return nil, err
	}
	q := h.WithContext(ctx).Model(&MemoryProposalModel{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	if limit > 0 {
		q = q.Limit(limit)
	}
	var rows []MemoryProposalModel
	if err := q.Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]memory.Proposal, 0, len(rows))
	for _, r := range rows {
		out = append(out, modelToProposal(r))
	}
	return out, nil
}

// GetProposal returns one proposal by ID or (nil, nil) if absent.
func (s *MemoryStore) GetProposal(ctx context.Context, id string) (*memory.Proposal, error) {
	h, err := s.rdb()
	if err != nil {
		return nil, err
	}
	var row MemoryProposalModel
	err = h.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prop := modelToProposal(row)
	return &prop, nil
}

// UpsertProposal persists a Dream proposal.
func (s *MemoryStore) UpsertProposal(ctx context.Context, prop memory.Proposal) error {
	h, err := s.wdb()
	if err != nil {
		return err
	}
	tagsBytes, _ := json.Marshal(prop.Tags)
	row := MemoryProposalModel{
		ID:              prop.ID,
		RunID:           prop.RunID,
		Action:          string(prop.Action),
		TargetID:        prop.TargetID,
		SecondaryID:     prop.SecondaryID,
		Scope:           string(prop.Scope),
		ProjectID:       prop.ProjectID,
		Kind:            string(prop.Kind),
		Title:           prop.Title,
		Content:         prop.Content,
		TagsJSON:        string(tagsBytes),
		Importance:      prop.Importance,
		Reason:          prop.Reason,
		SourceSessionID: prop.SourceSessionID,
		Status:          prop.Status,
		CreatedAt:       prop.CreatedAt,
		ResolvedAt:      prop.ResolvedAt,
	}
	return h.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}

// ListRuns returns recent Dream run logs newest-first.
func (s *MemoryStore) ListRuns(ctx context.Context, limit int) ([]memory.Run, error) {
	h, err := s.rdb()
	if err != nil {
		return nil, err
	}
	q := h.WithContext(ctx).Model(&MemoryRunModel{}).Order("started_at DESC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	var rows []MemoryRunModel
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]memory.Run, 0, len(rows))
	for _, r := range rows {
		out = append(out, modelToRun(r))
	}
	return out, nil
}

// UpsertRun persists a Dream run log entry.
func (s *MemoryStore) UpsertRun(ctx context.Context, run memory.Run) error {
	h, err := s.wdb()
	if err != nil {
		return err
	}
	row := MemoryRunModel{
		ID:              run.ID,
		Trigger:         run.Trigger,
		Status:          run.Status,
		Phase:           run.Phase,
		SessionsScanned: run.SessionsScanned,
		CreatedCount:    run.CreatedCount,
		PromotedCount:   run.PromotedCount,
		DegradedCount:   run.DegradedCount,
		ShadowedCount:   run.ShadowedCount,
		ProposalsCount:  run.ProposalsCount,
		Summary:         run.Summary,
		Error:           run.Error,
		StartedAt:       run.StartedAt,
		FinishedAt:      run.FinishedAt,
		DurationMs:      run.DurationMs,
		CursorAt:        run.CursorAt,
	}
	return h.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}

// LastSuccessfulRun returns the newest succeeded Dream run, or (nil, nil).
func (s *MemoryStore) LastSuccessfulRun(ctx context.Context) (*memory.Run, error) {
	h, err := s.rdb()
	if err != nil {
		return nil, err
	}
	var row MemoryRunModel
	err = h.WithContext(ctx).Where("status = ?", "succeeded").Order("finished_at DESC").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	run := modelToRun(row)
	return &run, nil
}

// LastCursorAt returns the highest persisted session scan watermark across all
// Dream runs (including partially extracted runs that made forward progress).
func (s *MemoryStore) LastCursorAt(ctx context.Context) (int64, error) {
	h, err := s.rdb()
	if err != nil {
		return 0, err
	}
	var cursor int64
	err = h.WithContext(ctx).
		Model(&MemoryRunModel{}).
		Select("COALESCE(MAX(cursor_at), 0)").
		Where("cursor_at > 0").
		Scan(&cursor).Error
	if err != nil {
		return 0, err
	}
	return cursor, nil
}

// RecoverInterruptedRuns marks any stale `running` Dream audit rows left behind
// by a previous crash or restart as `failed` so they never linger forever.
func (s *MemoryStore) RecoverInterruptedRuns(ctx context.Context, reason string, finishedAt int64) (int64, error) {
	h, err := s.wdb()
	if err != nil {
		return 0, err
	}
	res := h.WithContext(ctx).
		Model(&MemoryRunModel{}).
		Where("status = ?", "running").
		Updates(map[string]any{
			"status":      "failed",
			"phase":       "interrupted",
			"error":       reason,
			"finished_at": finishedAt,
			"duration_ms": gorm.Expr("CASE WHEN started_at > 0 AND ? > started_at THEN ? - started_at ELSE 0 END", finishedAt, finishedAt),
		})
	return res.RowsAffected, res.Error
}

func memoryItemToModel(it memory.Item) MemoryItemModel {
	tagsBytes, _ := json.Marshal(it.Tags)
	return MemoryItemModel{
		ID:              it.ID,
		Scope:           string(it.Scope),
		ProjectID:       it.ProjectID,
		Tier:            string(it.Tier),
		Kind:            string(it.Kind),
		Status:          string(it.Status),
		Veracity:        string(it.Veracity),
		DegradeTier:     it.DegradeTier,
		Pinned:          it.Pinned,
		Title:           it.Title,
		Content:         it.Content,
		TagsJSON:        string(tagsBytes),
		Importance:      it.Importance,
		Strength:        it.Strength,
		RecallCount:     it.RecallCount,
		LastRecalledAt:  it.LastRecalledAt,
		SourceSessionID: it.SourceSessionID,
		SupersededBy:    it.SupersededBy,
		ArchiveReason:   it.ArchiveReason,
		EmbeddingModel:  it.EmbeddingModel,
		EmbeddingDim:    it.EmbeddingDim,
		EmbeddingBlob:   memory.EncodeVector(it.Embedding),
		SearchTokens:    it.SearchTokens,
		CreatedAt:       it.CreatedAt,
		UpdatedAt:       it.UpdatedAt,
		DegradedAt:      it.DegradedAt,
	}
}

func normalizeMillis(ts int64) int64 {
	if ts > 0 && ts < 1e11 {
		return ts * 1000
	}
	return ts
}

func modelToMemoryItem(r MemoryItemModel) memory.Item {
	var tags []string
	if r.TagsJSON != "" {
		_ = json.Unmarshal([]byte(r.TagsJSON), &tags)
	}
	if tags == nil {
		tags = []string{}
	}
	return memory.Item{
		ID:              r.ID,
		Scope:           memory.Scope(r.Scope),
		ProjectID:       r.ProjectID,
		Tier:            memory.Tier(r.Tier),
		Kind:            memory.Kind(r.Kind),
		Status:          memory.Status(r.Status),
		Veracity:        memory.Veracity(r.Veracity),
		DegradeTier:     r.DegradeTier,
		Pinned:          r.Pinned,
		Title:           r.Title,
		Content:         r.Content,
		Tags:            tags,
		Importance:      r.Importance,
		Strength:        r.Strength,
		RecallCount:     r.RecallCount,
		LastRecalledAt:  r.LastRecalledAt,
		SourceSessionID: r.SourceSessionID,
		SupersededBy:    r.SupersededBy,
		ArchiveReason:   r.ArchiveReason,
		EmbeddingModel:  r.EmbeddingModel,
		EmbeddingDim:    r.EmbeddingDim,
		Embedding:       memory.DecodeVector(r.EmbeddingBlob),
		SearchTokens:    r.SearchTokens,
		CreatedAt:       normalizeMillis(r.CreatedAt),
		UpdatedAt:       normalizeMillis(r.UpdatedAt),
		DegradedAt:      normalizeMillis(r.DegradedAt),
	}
}

func modelToProposal(r MemoryProposalModel) memory.Proposal {
	var tags []string
	if r.TagsJSON != "" {
		_ = json.Unmarshal([]byte(r.TagsJSON), &tags)
	}
	if tags == nil {
		tags = []string{}
	}
	return memory.Proposal{
		ID:              r.ID,
		RunID:           r.RunID,
		Action:          memory.ProposalAction(r.Action),
		TargetID:        r.TargetID,
		SecondaryID:     r.SecondaryID,
		Scope:           memory.Scope(r.Scope),
		ProjectID:       r.ProjectID,
		Kind:            memory.Kind(r.Kind),
		Title:           r.Title,
		Content:         r.Content,
		Tags:            tags,
		Importance:      r.Importance,
		Reason:          r.Reason,
		SourceSessionID: r.SourceSessionID,
		Status:          r.Status,
		CreatedAt:       r.CreatedAt,
		ResolvedAt:      r.ResolvedAt,
	}
}

func modelToRun(r MemoryRunModel) memory.Run {
	return memory.Run{
		ID:              r.ID,
		Trigger:         r.Trigger,
		Status:          r.Status,
		Phase:           r.Phase,
		SessionsScanned: r.SessionsScanned,
		CreatedCount:    r.CreatedCount,
		PromotedCount:   r.PromotedCount,
		DegradedCount:   r.DegradedCount,
		ShadowedCount:   r.ShadowedCount,
		ProposalsCount:  r.ProposalsCount,
		Summary:         r.Summary,
		Error:           r.Error,
		StartedAt:       r.StartedAt,
		FinishedAt:      r.FinishedAt,
		DurationMs:      r.DurationMs,
		CursorAt:        r.CursorAt,
	}
}
