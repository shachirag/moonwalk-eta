// Package database opens the service's SQLite database and creates its schema. The database is
// in memory by default (Open); OpenFile keeps it in a file so it can be inspected with SQLite tools.
//
// Why exactly one connection: an in-memory SQLite database lives only as long as a connection to it
// is open, and every new connection to a plain ":memory:" database would see a different, empty
// database. The pool is therefore pinned to a single connection that is never recycled
// (no max lifetime, no idle timeout). Callers queue for that connection; request contexts carry a
// deadline, so a caller never waits forever. The consequence for code: never hold a transaction
// and then query through the *sqlx.DB in the same call path, or it waits on itself until the
// deadline. Repositories take the transaction explicitly for this reason.
//
// Swapping to a server database (Postgres) only needs a new
// Open: the repositories use portable SQL apart from the schema below.
package database

import (
	"context"
	_ "embed"
	"fmt"
	"path/filepath"
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers "sqlite"; no cgo needed
)

//go:embed schema.sql
var schema string

// DB is the shared handle. It is safe for concurrent use.
type DB struct {
	*sqlx.DB
}

// Open creates a fresh in-memory database named name and applies the schema. Two calls with
// different names give independent databases, which tests rely on.
func Open(ctx context.Context, name string) (*DB, error) {
	// cache=shared + a name keeps the database addressable by name; foreign_keys enables the
	// ON DELETE CASCADE the retention janitor relies on; busy_timeout covers short lock waits.
	return open(ctx, fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", name))
}

// OpenFile opens (creating it if needed) the database stored at path and applies the schema. Data
// survives restarts. The single-connection pool is kept, so behaviour matches the in-memory mode.
func OpenFile(ctx context.Context, path string) (*DB, error) {
	return open(ctx, fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", filepath.ToSlash(path)))
}

func open(ctx context.Context, dsn string) (*DB, error) {
	db, err := sqlx.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	if _, err := db.ExecContext(pingCtx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return &DB{DB: db}, nil
}

// InTx runs fn in a transaction, committing when fn returns nil and rolling back otherwise
// (including on panic, which is then re-raised).
func (d *DB) InTx(ctx context.Context, fn func(tx *sqlx.Tx) error) (err error) {
	tx, err := d.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}
