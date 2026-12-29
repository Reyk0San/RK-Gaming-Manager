package backup_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"testing"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/drzero42/nexorious/internal/backup"
)

func TestBK01RestoreHoldsLeaseAcrossPreRestore(t *testing.T) {
	backup.CheckTools()
	if !backup.PsqlAvailable() || !backup.PgDumpAvailable() {
		t.Fatal("qualification requires psql and pg_dump")
	}
	truncateAllTables(t)
	dir := t.TempDir()
	storage := t.TempDir()
	svc := backup.NewService(testDB, testDSN, dir, storage, "test")
	other := backup.NewService(testDB, testDSN, dir, storage, "test")
	id, err := svc.CreateBackup("manual")
	if err != nil {
		t.Fatal(err)
	}
	path, err := svc.GetBackupPath(id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before := sha256.Sum256(data)

	checkConflict := func() {
		if err := svc.ApplyRetention("count", 0); !errors.Is(err, backup.ErrOperationInProgress) {
			t.Errorf("retention during restore: %v", err)
		}
		if err := other.DeleteBackup(id); !errors.Is(err, backup.ErrOperationInProgress) {
			t.Errorf("delete from second service during restore: %v", err)
		}
	}
	preSeen := false
	opts := backup.RestoreOpts{
		SetMaintenance: func(active bool) {
			if active {
				checkConflict()
			}
		},
		ShutdownPool:  func() {},
		StopScheduler: func() {},
		CloseDB: func() error {
			checkConflict()
			archives, err := svc.ListBackups()
			if err != nil {
				t.Error(err)
			}
			for _, a := range archives {
				if a.BackupType == "pre_restore" && a.ID != id {
					preSeen = true
				}
			}
			return nil
		},
		ReconnectDB: func() (*bun.DB, error) {
			db := bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(testDSN))), pgdialect.New())
			testDB = db
			return db, nil
		},
		RebuildServices: func(*bun.DB) error { return nil },
		ReinitMigrator:  func(*bun.DB) error { return nil },
		SetAppState:     func(string) {},
		MaxMigration:    "99999999999999",
	}
	if err := svc.RestoreBackup(id, opts); err != nil {
		t.Fatal(err)
	}
	if !preSeen {
		t.Error("distinct pre_restore was not published before restoring")
	}
	data, err = os.ReadFile(path)
	if err != nil || sha256.Sum256(data) != before {
		t.Fatalf("source archive changed: %v", err)
	}
	if err := svc.ApplyRetention("count", 10); err != nil {
		t.Fatalf("lease not released after restore: %v", err)
	}
}

// The actual upload restore must preserve the upload bytes and recover the
// selected database state, with a different validated pre_restore archive.
func TestBK01UploadRestorePreservesSourceAndState(t *testing.T) {
	backup.CheckTools()
	if !backup.PsqlAvailable() || !backup.PgDumpAvailable() {
		t.Fatal("qualification requires psql and pg_dump")
	}
	truncateAllTables(t)
	ctx := context.Background()
	dir := t.TempDir()
	storage := t.TempDir()
	source := backup.NewService(testDB, testDSN, t.TempDir(), storage, "test")
	if _, err := testDB.ExecContext(ctx, "INSERT INTO users (id,username,password_hash) VALUES ('bk01-selected','bk01-selected','x')"); err != nil {
		t.Fatal(err)
	}
	sourceID, err := source.CreateBackup("manual")
	if err != nil {
		t.Fatal(err)
	}
	path, err := source.GetBackupPath(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before := sha256.Sum256(data)
	if _, err := testDB.ExecContext(ctx, "INSERT INTO users (id,username,password_hash) VALUES ('bk01-live-only','bk01-live-only','x')"); err != nil {
		t.Fatal(err)
	}
	svc := backup.NewService(testDB, testDSN, dir, storage, "test")
	opts := backup.RestoreOpts{
		SetMaintenance: func(bool) {},
		ShutdownPool:   func() {},
		StopScheduler:  func() {},
		CloseDB:        func() error { return nil },
		ReconnectDB: func() (*bun.DB, error) {
			db := bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(testDSN))), pgdialect.New())
			testDB = db
			return db, nil
		},
		RebuildServices: func(*bun.DB) error { return nil },
		ReinitMigrator:  func(*bun.DB) error { return nil },
		SetAppState:     func(string) {},
		MaxMigration:    "99999999999999",
	}
	id, err := svc.RestoreFromUpload(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	archives, err := svc.ListBackups()
	if err != nil || len(archives) != 2 {
		t.Fatalf("expected uploaded archive and pre_restore: %v, %v", archives, err)
	}
	for _, a := range archives {
		p, err := svc.GetBackupPath(a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ValidateArchive(p, true, opts.MaxMigration, opts.MinMigration); err != nil {
			t.Fatal(err)
		}
		if a.ID == id {
			data, err := os.ReadFile(p)
			if err != nil || sha256.Sum256(data) != before || a.BackupType != "manual" {
				t.Fatalf("published upload changed: %v", err)
			}
		} else if a.BackupType != "pre_restore" {
			t.Fatalf("expected distinct pre_restore, got %v", a)
		}
	}
	data, err = os.ReadFile(path)
	if err != nil || sha256.Sum256(data) != before {
		t.Fatalf("upload source changed: %v", err)
	}
	var selected, live int
	if err := testDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE id='bk01-selected'").Scan(&selected); err != nil {
		t.Fatal(err)
	}
	if err := testDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE id='bk01-live-only'").Scan(&live); err != nil {
		t.Fatal(err)
	}
	if selected != 1 || live != 0 {
		t.Fatalf("incorrect restored state: selected=%d live=%d", selected, live)
	}
}
