package model

import (
	"context"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"
)

// SQLiteHealthReport captures live SQLite write-lock responsiveness, file/WAL
// sizes, freelist fragmentation, and connection-pool wait metrics.
type SQLiteHealthReport struct {
	OK               bool    `json:"ok"`
	WriteLockMs      float64 `json:"writeLockMs"`
	DBBytes          int64   `json:"dbBytes"`
	WALBytes         int64   `json:"walBytes"`
	SHMBytes         int64   `json:"shmBytes"`
	FreelistPages    int64   `json:"freelistPages"`
	PageSize         int64   `json:"pageSize"`
	OpenConnections  int     `json:"openConnections"`
	InUseConnections int     `json:"inUseConnections"`
	PoolWaitCount    int64   `json:"poolWaitCount"`
	PoolWaitMs       float64 `json:"poolWaitMs"`
	Error            string  `json:"error,omitempty"`
}

// ProbeDBHealth runs a fast non-mutating write-lock probe (`BEGIN IMMEDIATE` +
// `ROLLBACK`), inspects SQLite file/WAL/SHM sizes and `PRAGMA freelist_count`,
// and reads connection-pool wait statistics.
func ProbeDBHealth(ctx context.Context, gdb *gorm.DB, dbPath string) SQLiteHealthReport {
	var rep SQLiteHealthReport
	if gdb == nil {
		rep.Error = "database handle is nil"
		return rep
	}

	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	sqlDB, err := gdb.DB()
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	stats := sqlDB.Stats()
	rep.OpenConnections = stats.OpenConnections
	rep.InUseConnections = stats.InUse
	rep.PoolWaitCount = stats.WaitCount
	rep.PoolWaitMs = float64(stats.WaitDuration.Microseconds()) / 1000.0

	if clean := strings.TrimSpace(dbPath); clean != "" && !strings.Contains(clean, ":memory:") {
		if info, sErr := os.Stat(clean); sErr == nil {
			rep.DBBytes = info.Size()
		}
		if info, sErr := os.Stat(clean + "-wal"); sErr == nil {
			rep.WALBytes = info.Size()
		}
		if info, sErr := os.Stat(clean + "-shm"); sErr == nil {
			rep.SHMBytes = info.Size()
		}
	}

	conn, err := sqlDB.Conn(probeCtx)
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	defer func() { _ = conn.Close() }()

	start := time.Now()
	if _, err := conn.ExecContext(probeCtx, "BEGIN IMMEDIATE"); err != nil {
		rep.WriteLockMs = float64(time.Since(start).Microseconds()) / 1000.0
		rep.Error = err.Error()
		return rep
	}
	_, _ = conn.ExecContext(probeCtx, "ROLLBACK")
	rep.WriteLockMs = float64(time.Since(start).Microseconds()) / 1000.0

	_ = conn.QueryRowContext(probeCtx, "PRAGMA freelist_count").Scan(&rep.FreelistPages)
	_ = conn.QueryRowContext(probeCtx, "PRAGMA page_size").Scan(&rep.PageSize)
	rep.OK = true
	return rep
}
