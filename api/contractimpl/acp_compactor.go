package contractimpl

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"auth/internal/core/piagent"
	"auth/model"
)

const (
	legacyACPCompactBatchSize = 10
	legacyACPCompactYield     = 20 * time.Millisecond
)

// compactLegacyACPEntryData rewrites a historical ACP assistant entry's
// agentTools in place: any tool record that still holds raw full-file "diffs"
// without precomputed compact "files" gets its unified diff computed once,
// drops the multi-hundred-KB "diffs" blob, and strips redundant large plain-text
// "output" dumps (matching prompt_stream.go's current write path).
func compactLegacyACPEntryData(rawData, cwd string) (string, bool) {
	if !strings.Contains(rawData, `"agentTools"`) || !strings.Contains(rawData, `"diffs"`) {
		return rawData, false
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(rawData), &payload); err != nil {
		return rawData, false
	}
	items, ok := payload["agentTools"].([]any)
	if !ok || len(items) == 0 {
		return rawData, false
	}
	changed := false
	for _, entry := range items {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		rawDiffs, hasDiffs := item["diffs"]
		if !hasDiffs || rawDiffs == nil {
			continue
		}
		existingFiles, hasFiles := item["files"].([]any)
		if !hasFiles || len(existingFiles) == 0 {
			diffs := agentToolDiffsOf(rawDiffs)
			if len(diffs) > 0 {
				rawTitle := stringOf(item["title"])
				rawKind := stringOf(item["kind"])
				rawName := stringOf(item["name"])
				explicitRawName := stringOf(item["rawName"])
				output := stringOf(item["output"])
				projected := acpProjectToolEx(acpToolSource{
					RawName:   explicitRawName,
					Title:     rawTitle,
					Kind:      rawKind,
					Fallback:  rawName,
					CWD:       cwd,
					Input:     mapOfAny(item["input"]),
					Locations: stringSliceOf(item["locations"]),
					Diffs:     diffs,
					Output:    output,
				})
				if files, ok := projected.Metadata["files"].([]map[string]any); ok && len(files) > 0 {
					item["files"] = files
					if len(output) > maxRedundantDiffOutputBytes {
						delete(item, "output")
					}
				} else if directFiles := acpBuildDiffFiles("", diffs, "", "", rawKind, cwd); len(directFiles) > 0 {
					item["files"] = directFiles
					if len(output) > maxRedundantDiffOutputBytes {
						delete(item, "output")
					}
				}
			}
		} else if len(stringOf(item["output"])) > maxRedundantDiffOutputBytes {
			delete(item, "output")
		}
		delete(item, "diffs")
		changed = true
	}
	if !changed {
		return rawData, false
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return rawData, false
	}
	return string(encoded), true
}

// CompactLegacyACPDiffs performs a gentle, resumable background pass that
// compacts legacy ACP session_entry rows containing uncompressed full-file
// diffs into compact precomputed unified diffs. Largest rows are processed
// first so heavy historical sessions become fast within seconds of startup.
func (d Deps) CompactLegacyACPDiffs(ctx context.Context) error {
	db, err := d.db()
	if err != nil {
		return err
	}
	rdb, err := d.rdb()
	if err != nil {
		return err
	}

	type candidateRow struct {
		ID        string `gorm:"column:id"`
		SessionID string `gorm:"column:session_id"`
		Data      string `gorm:"column:data"`
		Directory string `gorm:"column:directory"`
	}

	var compactedRows int
	var savedBytes int64
	seenIDs := make(map[string]struct{})

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var batch []candidateRow
		const q = `SELECT e.id, e.session_id, e.data, COALESCE(s.directory, '') AS directory
 FROM session_entry e
 LEFT JOIN session s ON s.id = e.session_id
 WHERE e.type = 'message'
   AND instr(e.data, '"agentTools"') > 0
   AND instr(e.data, '"diffs"') > 0
 ORDER BY LENGTH(e.data) DESC
 LIMIT ?`
		if err := rdb.WithContext(ctx).Raw(q, legacyACPCompactBatchSize).Scan(&batch).Error; err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}

		progressed := false
		for _, row := range batch {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, already := seenIDs[row.ID]; already {
				continue
			}
			seenIDs[row.ID] = struct{}{}

			nextData, changed := compactLegacyACPEntryData(row.Data, row.Directory)
			if !changed || nextData == row.Data {
				continue
			}

			res := db.WithContext(ctx).
				Model(&model.SessionEntryModel{}).
				Where("id = ? AND data = ?", row.ID, row.Data).
				UpdateColumn("data", nextData)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected > 0 {
				compactedRows++
				savedBytes += int64(len(row.Data) - len(nextData))
				progressed = true
				d.MsgCache.InvalidateSession(row.SessionID)
			}

			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(legacyACPCompactYield):
			}
		}

		if !progressed {
			break
		}
	}

	if compactedRows > 0 {
		slog.Default().InfoContext(ctx, "legacy ACP diff compaction completed",
			"rows", compactedRows,
			"savedMB", float64(savedBytes)/(1024*1024),
		)
	}
	return nil
}

// Keep piagent import referenced if future diff normalization expands.
var _ = piagent.AgentToolDiff{}
