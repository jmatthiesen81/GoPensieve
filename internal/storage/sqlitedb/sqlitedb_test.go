package sqlitedb

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

func open(t *testing.T) (*DB, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "database.sqlite")
	db, err := Open(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, file
}

func TestPragmasAndMigrations(t *testing.T) {
	db, file := open(t)
	ctx := context.Background()
	var mode string
	var fk int
	if err := db.W.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode %q %v", mode, err)
	}
	if err := db.R.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys %d %v", fk, err)
	}
	if v, _ := db.SchemaVersion(ctx); v != LatestVersion() || v < 1 {
		t.Fatalf("schema version %d, latest %d", v, LatestVersion())
	}
	if _, err := db.R.ExecContext(ctx, `CREATE TABLE x(a)`); err == nil {
		t.Fatal("reader pool must be read-only")
	}
	db.Close()
	// Reopening applies nothing twice.
	db2, err := Open(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	db2.Close()
}

func audit(t *testing.T, db *DB, action string) {
	t.Helper()
	if _, err := db.W.Exec(`INSERT INTO audit_log (at, action, result) VALUES ('2026-12-06T00:00:00Z', ?, 'ok')`, action); err != nil {
		t.Fatal(err)
	}
}

// Search semantics (German compounds, folding, tenant scoping) are tested in
// internal/service against real repositories.

func TestConcurrentWritesAndReads(t *testing.T) {
	db, _ := open(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			tx, err := db.W.Begin()
			if err != nil {
				t.Error(err)
				return
			}
			_, err = tx.Exec(`INSERT INTO audit_log (at, action, result) VALUES ('2026-12-06T00:00:00Z', ?, 'ok')`, i)
			if err != nil {
				tx.Rollback()
				t.Error(err)
				return
			}
			if err := tx.Commit(); err != nil {
				t.Error(err)
			}
		}(i)
		go func() {
			defer wg.Done()
			var n int
			if err := db.R.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var n int
	db.R.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n)
	if n != 20 {
		t.Fatalf("rows %d", n)
	}
}

func TestBackupIsConsistentAndRestorable(t *testing.T) {
	db, _ := open(t)
	audit(t, db, "before-backup")
	dst := filepath.Join(t.TempDir(), "backup.sqlite")
	if err := db.Backup(context.Background(), dst); err != nil {
		t.Fatal(err)
	}
	if err := db.Backup(context.Background(), dst); err == nil {
		t.Fatal("backup must not overwrite an existing file")
	}
	restored, err := Open(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var n int
	if err := restored.R.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'before-backup'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("restored data: %d %v", n, err)
	}
	var fts int
	if err := restored.R.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'documents_fts_trigram'`).Scan(&fts); err != nil || fts != 1 {
		t.Fatal("search index missing in backup")
	}
}
