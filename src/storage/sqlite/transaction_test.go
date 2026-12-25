package sqlite

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mattn/go-sqlite3"
)

func TestBeginReservesWriter(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "yarr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Keep the second connection out of the pool while Begin uses the first.
	ctx := t.Context()
	other, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
		t.Fatal(err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	// No statements have run in tx yet. A deferred transaction would
	// still let another connection acquire the writer slot here.
	_, err = other.ExecContext(ctx, "BEGIN IMMEDIATE")
	if err == nil {
		other.ExecContext(ctx, "ROLLBACK")
		t.Fatal("second connection acquired the writer slot before the first write")
	}
	var e sqlite3.Error
	if !errors.As(err, &e) || (e.Code != sqlite3.ErrBusy && e.Code != sqlite3.ErrLocked) {
		t.Fatalf("expected SQLite writer contention, got %v", err)
	}
}
