// Package storage provides SQLite WAL/FTS5/vec1 persistence, AES-256-GCM AAD secret vaulting,
// and encrypted Cloudflare R2 snapshot synchronization.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	"github.com/ncruces/go-sqlite3/ext/vec1"
)

const (
	sqliteMemoryPath = ":memory:"
	sqliteFileScheme = "file"
)

// DB wraps the SQLite connection pool and tracks write epochs for snapshot synchronization.
type DB struct {
	sqlDB      *sql.DB
	path       string
	writeEpoch atomic.Uint64
}

// Open opens (or creates) the SQLite database at dbPath, registers fts5 and vec1 extensions,
// enforces WAL/FK/busy_timeout pragmas, and runs pending schema migrations.
func Open(ctx context.Context, dbPath string) (*DB, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("database path must not be empty")
	}
	cleanPath := filepath.Clean(dbPath)
	if cleanPath != sqliteMemoryPath && !strings.HasPrefix(cleanPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(cleanPath), 0o750); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}

	dsn := buildDSN(cleanPath)
	sqlDB, err := driver.Open(dsn, func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", cleanPath, err)
	}
	if cleanPath == sqliteMemoryPath {
		sqlDB.SetMaxOpenConns(1)
		sqlDB.SetMaxIdleConns(1)
	} else {
		// Bound pure-Go WASM SQLite connection pool and recycle idle instances so monotonic
		// wazero linear-memory allocations cannot pin 64-120+ MiB permanently on a 512 MiB host.
		sqlDB.SetMaxOpenConns(4)
		sqlDB.SetMaxIdleConns(2)
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
	}

	// Verify connection and ensure WAL mode is active on the database file.
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	var masterCount int
	if err := sqlDB.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&masterCount); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("inspect sqlite_master: %w", err)
	}
	if masterCount == 0 {
		if _, err := sqlDB.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL;`); err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("set auto_vacuum incremental: %w", err)
		}
	}

	// All per-connection PRAGMAs (WAL, foreign_keys, busy_timeout, cache_size) are applied via buildDSN.
	db := &DB{
		sqlDB: sqlDB,
		path:  cleanPath,
	}

	if err := db.migrate(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("run migrations: %w", err)
	}

	return db, nil
}

func buildDSN(cleanPath string) string {
	if strings.HasPrefix(cleanPath, "file:") {
		return cleanPath
	}
	q := url.Values{}
	q.Add("_txlock", "immediate")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "auto_vacuum(INCREMENTAL)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "cache_size(-4096)")
	q.Add("_pragma", "wal_autocheckpoint(1000)")
	if cleanPath == sqliteMemoryPath {
		return "file::memory:?" + q.Encode()
	}
	u := url.URL{
		Scheme:   sqliteFileScheme,
		Path:     filepath.ToSlash(cleanPath),
		RawQuery: q.Encode(),
	}
	return u.String()
}

// SQL returns the underlying *sql.DB handle.
func (d *DB) SQL() *sql.DB {
	return d.sqlDB
}

// Path returns the cleaned filesystem path of the SQLite database.
func (d *DB) Path() string {
	return d.path
}

// Close runs PRAGMA optimize to refresh query-planner statistics and closes the SQLite pool.
func (d *DB) Close() error {
	if d == nil || d.sqlDB == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _ = d.sqlDB.ExecContext(ctx, `PRAGMA optimize;`)
	cancel()
	return d.sqlDB.Close()
}

// MarkDirty increments the database write epoch for dirty snapshot detection.
func (d *DB) MarkDirty() {
	d.writeEpoch.Add(1)
}

// WriteEpoch returns the current monotonic write epoch counter.
func (d *DB) WriteEpoch() uint64 {
	return d.writeEpoch.Load()
}

// BeginImmediate starts a write-serialized BEGIN IMMEDIATE SQLite transaction.
func (d *DB) BeginImmediate(ctx context.Context) (*sql.Tx, error) {
	return d.sqlDB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
}

// SnapshotToFile creates a transactionally consistent standalone SQLite copy at dstPath using VACUUM INTO.
func (d *DB) SnapshotToFile(ctx context.Context, dstPath string) error {
	cleanDst := filepath.Clean(dstPath)
	if _, err := d.sqlDB.ExecContext(ctx, `VACUUM INTO ?`, cleanDst); err != nil {
		return fmt.Errorf("vacuum into snapshot: %w", err)
	}
	return nil
}

// Compact optimizes FTS5 indexes (when optimizeFTS is true), converts legacy databases
// to PRAGMA auto_vacuum = INCREMENTAL via a one-time VACUUM if needed, reclaims up to
// maxPages via PRAGMA incremental_vacuum, and truncates the WAL file.
func (d *DB) Compact(ctx context.Context, maxPages int, optimizeFTS bool) error {
	if d == nil || d.sqlDB == nil {
		return errors.New("db must not be nil")
	}
	if maxPages <= 0 {
		maxPages = 200
	} else {
		maxPages = min(maxPages, 2000)
	}

	if optimizeFTS {
		if _, err := d.sqlDB.ExecContext(ctx, `INSERT INTO message_fts(message_fts) VALUES('optimize')`); err != nil {
			return fmt.Errorf("optimize message_fts: %w", err)
		}
		if _, err := d.sqlDB.ExecContext(ctx, `INSERT INTO inbox_message_fts(inbox_message_fts) VALUES('optimize')`); err != nil {
			return fmt.Errorf("optimize inbox_message_fts: %w", err)
		}
	}

	var autoVacuum int
	if err := d.sqlDB.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&autoVacuum); err != nil {
		return fmt.Errorf("query auto_vacuum: %w", err)
	}
	if autoVacuum != 2 {
		if _, err := d.sqlDB.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL; VACUUM;`); err != nil {
			return fmt.Errorf("convert auto_vacuum incremental: %w", err)
		}
	}

	if _, err := d.sqlDB.ExecContext(ctx, `PRAGMA incremental_vacuum(`+strconv.Itoa(maxPages)+`)`); err != nil {
		return fmt.Errorf("incremental_vacuum: %w", err)
	}
	if _, err := d.sqlDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return fmt.Errorf("wal_checkpoint truncate: %w", err)
	}
	d.MarkDirty()
	return nil
}
