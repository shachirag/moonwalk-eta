// Package repository is the only code that writes SQL. Each method takes an optional transaction:
// nil runs on the pool, a non-nil tx runs inside it. See pkg/database for why this matters with
// the single-connection in-memory database.
package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/moonwalk/eta/pkg/database"
)

// ErrNotFound is returned when a looked-up row does not exist.
var ErrNotFound = errors.New("not found")

// ErrDuplicate is returned when a UNIQUE constraint rejects a write.
var ErrDuplicate = errors.New("duplicate")

type querier interface {
	sqlx.ExtContext
	GetContext(ctx context.Context, dest any, query string, args ...any) error
	SelectContext(ctx context.Context, dest any, query string, args ...any) error
}

type base struct {
	db *database.DB
}

func (b base) q(tx *sqlx.Tx) querier {
	if tx != nil {
		return tx
	}
	return b.db.DB
}

// toMs and fromMs convert between time values and the INTEGER millisecond columns.
func toMs(t time.Time) int64 { return t.UnixMilli() }

func fromMs(ms int64) time.Time { return time.UnixMilli(ms) }

func optToMs(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.UnixMilli()
	return &v
}

func optFromMs(ms *int64) *time.Time {
	if ms == nil {
		return nil
	}
	t := time.UnixMilli(*ms)
	return &t
}

func durMs(d time.Duration) int64 { return d.Milliseconds() }

func msDur(ms int64) time.Duration { return time.Duration(ms) * time.Millisecond }

// placeholders returns the VALUES part of a multi-row INSERT: rows groups of cols "?".
// placeholders(2, 3) = "(?, ?, ?), (?, ?, ?)". It lets a whole list be inserted with one
// statement instead of one statement per row.
func placeholders(rows, cols int) string {
	one := "(" + strings.TrimSuffix(strings.Repeat("?, ", cols), ", ") + ")"
	return strings.TrimSuffix(strings.Repeat(one+", ", rows), ", ")
}

// mapWriteErr turns a UNIQUE violation into ErrDuplicate so the usecase can report a conflict.
func mapWriteErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrDuplicate
	}
	return err
}
