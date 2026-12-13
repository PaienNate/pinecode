package model

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"time"

	"gorm.io/gorm"
)

// SQLite tuning for the read and write handles.
//
// Follows the settings sealdice-core settled on (see
// https://highperformancesqlite.com/articles/sqlite-recommended-pragmas):
//
//   - journal_mode=wal: readers never block the writer. This one is stored in the
//     database file, so it is applied once rather than per connection.
//   - busy_timeout: wait instead of failing when another connection holds a lock.
//   - synchronous=NORMAL: durable against application crashes, which is the
//     worthwhile trade in WAL mode.
//   - cache_size negative means KiB, capping each connection's page cache.
//   - journal_size_limit keeps a checkpointed WAL from growing without bound.
//
// Everything except journal_mode is connection-local: SQLite resets it on every
// new connection, so the values go in the DSN where the driver applies them to
// each one.
var sqliteConnPragmas = []string{
	"busy_timeout(15000)",
	"synchronous(1)",               // NORMAL
	"cache_size(-32768)",           // 32 MiB page cache per connection for large session logs
	"temp_store(2)",                // MEMORY temp tables for recursive CTEs & sorting
	"journal_size_limit(67108864)", // 64 MiB
	"foreign_keys(1)",
}

// sqliteDSN builds a URI filename carrying the connection pragmas and the
// transaction mode.
//
// The write handle opens transactions as immediate, so a write never has to
// upgrade a read lock halfway through and deadlock against another writer. The
// read handle uses deferred, so readers never take a write lock at all.
func sqliteDSN(path, txlock string) string {
	values := url.Values{}
	if txlock != "" {
		values.Set("_txlock", txlock)
	}
	for _, pragma := range sqliteConnPragmas {
		values.Add("_pragma", pragma)
	}
	escaped := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(path)
	return "file:" + escaped + "?" + values.Encode()
}

// sqlitePath strips the scheme and parameters from a DSN, leaving a file path
// the read and write handles can both open.
func sqlitePath(dsn string) string {
	dsn = strings.TrimPrefix(dsn, "sqlite://")
	if strings.HasPrefix(dsn, "file:") {
		if strings.Contains(dsn, "mode=memory") {
			return ":memory:"
		}
		if i := strings.IndexByte(dsn, '?'); i >= 0 {
			dsn = dsn[:i]
		}
		dsn = strings.TrimPrefix(dsn, "file:")
	}
	return dsn
}

// isMemoryPath reports whether the DSN names an in-memory database, which cannot
// be shared between two handles.
func isMemoryPath(path string) bool {
	return path == "" || path == ":memory:" || strings.Contains(path, "mode=memory")
}

// sqliteReadPoolSize keeps the read pool near the CPU count without letting a
// many-core host reserve a page cache per connection.
func sqliteReadPoolSize() int {
	n := runtime.GOMAXPROCS(0)
	if n < 2 {
		return 2
	}
	if n > 4 {
		return 4
	}
	return n
}

// openSQLiteHandles opens the write handle and, for a file database, a separate
// read handle over the same file.
//
// One writer is deliberate: SQLite allows a single writer anyway, and a pool of
// write connections only produces lock contention. Readers are the concurrent
// path under WAL.
func openSQLiteHandles(path string, open func(dsn string) (*gorm.DB, error)) (*gorm.DB, *gorm.DB, error) {
	write, err := open(sqliteDSN(path, "immediate"))
	if err != nil {
		return nil, nil, fmt.Errorf("打开 SQLite 写连接失败: %w", err)
	}

	read := write
	if !isMemoryPath(path) {
		read, err = open(sqliteDSN(path, "deferred"))
		if err != nil {
			if sqlDB, closeErr := write.DB(); closeErr == nil {
				_ = sqlDB.Close()
			}
			return nil, nil, fmt.Errorf("打开 SQLite 读连接失败: %w", err)
		}
	}

	if pool, err := write.DB(); err == nil {
		pool.SetMaxOpenConns(1)
		pool.SetMaxIdleConns(1)
	}
	if read != write {
		if pool, err := read.DB(); err == nil {
			size := sqliteReadPoolSize()
			pool.SetMaxOpenConns(size)
			pool.SetMaxIdleConns(size)
			pool.SetConnMaxIdleTime(5 * time.Minute)
		}
	}

	return write, read, nil
}

// applySQLiteFilePragmas sets the pragmas that belong to the database file
// rather than a connection, and seeds the query planner statistics.
func applySQLiteFilePragmas(write *gorm.DB) error {
	if err := write.Exec("PRAGMA journal_mode=WAL").Error; err != nil {
		return fmt.Errorf("设置 journal_mode 失败: %w", err)
	}
	// 0x10002 asks SQLite to run the same analysis as "PRAGMA optimize" after
	// the tables settle, which keeps plans good without a manual ANALYZE.
	if err := write.Exec("PRAGMA optimize=0x10002").Error; err != nil {
		return fmt.Errorf("设置 optimize 失败: %w", err)
	}
	return nil
}
