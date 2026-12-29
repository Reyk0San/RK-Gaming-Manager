package backup_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/drzero42/nexorious/internal/backup"
)

const bk02SQLArchiveID = "nexorious-backup-20261227-120000"
const bk02Migration = "20261029000003"

type bk02SQLFixture struct {
	dsn     string
	db      *bun.DB
	svc     *backup.Service
	path    string
	storage string
}

func bk02OpenDB(dsn string) *bun.DB {
	return bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn))), pgdialect.New())
}

// A separate disposable database in the existing TestMain PostgreSQL
// container: destructive restore must never target the shared test database.
func bk02NewSQLFixture(t *testing.T, sqlBody string) bk02SQLFixture {
	t.Helper()
	backup.CheckTools()
	if !backup.PsqlAvailable() || !backup.PgDumpAvailable() {
		t.Fatal("qualification requires psql and pg_dump")
	}

	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	name := "rk_bk02_" + hex.EncodeToString(suffix[:])
	ctx := context.Background()
	admin := testDB
	dsnURL, err := url.Parse(testDSN)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create isolated restore fixture: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.ExecContext(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop isolated restore fixture %s: %v", name, err)
		}
	})
	dsnURL.Path = "/" + name
	dsnURL.RawPath = ""
	dsn := dsnURL.String()
	db := bk02OpenDB(dsn)
	t.Cleanup(func() { _ = db.Close() })

	// Minimal synthetic schema for backup statistics and a durable marker.
	// No user credentials, source integrations or application data are used.
	for _, stmt := range []string{
		"CREATE TABLE users (id text)",
		"CREATE TABLE user_games (game_id bigint)",
		"CREATE TABLE tags (id text)",
		"CREATE TABLE bun_migrations (name text)",
		"INSERT INTO bun_migrations VALUES ('" + bk02Migration + "')",
		"CREATE TABLE bk02_original (value text NOT NULL)",
		"INSERT INTO bk02_original VALUES ('preserve-me')",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}

	storage := t.TempDir()
	coverDir := filepath.Join(storage, "cover_art")
	if err := os.Mkdir(coverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coverDir, "original.jpg"), []byte("old-cover"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Integrity-valid archive, even when its SQL deliberately fails.
	const cover = "new-cover"
	manifest := backup.Manifest{
		Version:           backup.ManifestVersion,
		CreatedAt:         time.Now().UTC(),
		AppVersion:        "bk02-test",
		MigrationVersion:  bk02Migration,
		BackupType:        "manual",
		DatabaseFile:      "database.sql",
		DatabaseSizeBytes: int64(len(sqlBody)),
		DatabaseChecksum:  fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(sqlBody))),
		CoverArtCount:     1,
		CoverArtSizeBytes: int64(len(cover)),
		CoverArtChecksum:  fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(cover))),
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := createTarGzWithFiles(t, dir, map[string]string{
		bk02SQLArchiveID + "/manifest.json":     string(data),
		bk02SQLArchiveID + "/database.sql":      sqlBody,
		bk02SQLArchiveID + "/cover_art/new.jpg": cover,
	})
	finalPath := filepath.Join(dir, bk02SQLArchiveID+".tar.gz")
	if err := os.Rename(path, finalPath); err != nil {
		t.Fatal(err)
	}
	svc := backup.NewService(db, dsn, dir, storage, "bk02-test")
	if _, err := svc.ValidateArchive(finalPath, true, bk02Migration, ""); err != nil {
		t.Fatalf("invalid test archive, not a SQL reproduction: %v", err)
	}
	return bk02SQLFixture{dsn: dsn, db: db, svc: svc, path: finalPath, storage: storage}
}

func bk02ReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func bk02AssertOldState(t *testing.T, f bk02SQLFixture) {
	t.Helper()
	// Open a fresh connection after the service terminates its old backend.
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	var value string
	if err := db.QueryRowContext(ctx, "SELECT value FROM bk02_original").Scan(&value); err != nil {
		t.Errorf("BK02: original schema/data lost after SQL failure: %v", err)
	} else if value != "preserve-me" {
		t.Errorf("BK02: original marker changed: %q", value)
	}
	var imported bool
	if err := db.QueryRowContext(ctx, "SELECT to_regclass('public.bk02_imported') IS NOT NULL").Scan(&imported); err != nil {
		t.Errorf("check partial import: %v", err)
	} else if imported {
		t.Error("BK02: partial import table survived SQL failure")
	}
	old, err := os.ReadFile(filepath.Join(f.storage, "cover_art", "original.jpg"))
	if err != nil || string(old) != "old-cover" {
		t.Errorf("BK02: original cover changed: %q (%v)", old, err)
	}
	if _, err := os.Stat(filepath.Join(f.storage, "cover_art", "new.jpg")); !os.IsNotExist(err) {
		t.Errorf("BK02: new cover visible after SQL failure: %v", err)
	}
}

func bk02RunSQLRestore(t *testing.T, f bk02SQLFixture, skipPreRestore bool) (bool, int, error) {
	t.Helper()
	maintenance := false
	rebuilds := 0
	opts := backup.RestoreOpts{
		SkipPreRestore: skipPreRestore,
		SetMaintenance: func(active bool) { maintenance = active },
		ShutdownPool:   func() {},
		StopScheduler:  func() {},
		CloseDB:        func() error { return f.db.Close() },
		ReconnectDB: func() (*bun.DB, error) {
			db := bk02OpenDB(f.dsn)
			t.Cleanup(func() { _ = db.Close() })
			return db, db.PingContext(context.Background())
		},
		RebuildServices: func(*bun.DB) error { rebuilds++; return nil },
		ReinitMigrator:  func(*bun.DB) error { return nil },
		SetAppState:     func(string) {},
		MaxMigration:    bk02Migration,
	}
	err := f.svc.RestoreBackup(bk02SQLArchiveID, opts)
	return maintenance, rebuilds, err
}

const bk02ValidSQL = "CREATE TABLE bk02_imported (value text NOT NULL);\nINSERT INTO bk02_imported VALUES ('first');\nINSERT INTO bk02_imported VALUES ('last');\n"
const bk02FailedSQL = "CREATE TABLE bk02_imported (value text NOT NULL);\nINSERT INTO bk02_imported VALUES ('first');\nSELECT 1/0;\nINSERT INTO bk02_imported VALUES ('after-error');\n"

// Positive control: the fixture, archive, callbacks and SQL runner work.
func TestBK02SQLRestoreValidControl(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	before := sha256.Sum256(bk02ReadFile(t, f.path))
	maintenance, rebuilds, err := bk02RunSQLRestore(t, f, true)
	if err != nil || maintenance || rebuilds != 1 {
		t.Fatalf("valid control failed: err=%v maintenance=%v rebuilds=%d", err, maintenance, rebuilds)
	}
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM bk02_imported").Scan(&count); err != nil || count != 2 {
		t.Fatalf("control data: count=%d err=%v", count, err)
	}
	if got := string(bk02ReadFile(t, filepath.Join(f.storage, "cover_art", "new.jpg"))); got != "new-cover" {
		t.Fatalf("control cover mismatch: %q", got)
	}
	if sha256.Sum256(bk02ReadFile(t, f.path)) != before {
		t.Fatal("control source archive changed")
	}
}

// Setup has no pre_restore. Only a genuinely atomic SQL transaction can
// preserve the original schema after an error in the middle of the dump.
func TestBK02SQLRestoreSetupFailureIsAtomic(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02FailedSQL)
	before := sha256.Sum256(bk02ReadFile(t, f.path))
	maintenance, rebuilds, err := bk02RunSQLRestore(t, f, true)
	if err == nil {
		t.Error("BK02: SQL failure incorrectly reported as success")
	}
	t.Logf("restore err=%v maintenance=%v rebuilds=%d", err, maintenance, rebuilds)
	if !maintenance || rebuilds != 0 {
		t.Errorf("BK02: SQL failure must remain gated without rebuilding services at this stage")
	}
	bk02AssertOldState(t, f)
	if sha256.Sum256(bk02ReadFile(t, f.path)) != before {
		t.Error("BK02: selected archive changed")
	}
}

// Admin path adds a mandatory pre_restore. It must not report success for a
// SQL failure and its original data/media must remain intact.
func TestBK02SQLRestoreAdminFailurePreservesState(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02FailedSQL)
	before := sha256.Sum256(bk02ReadFile(t, f.path))
	maintenance, rebuilds, err := bk02RunSQLRestore(t, f, false)
	if err == nil {
		t.Error("BK02: administrative restore incorrectly reported success")
	}
	t.Logf("restore err=%v maintenance=%v rebuilds=%d", err, maintenance, rebuilds)
	if !maintenance || rebuilds != 0 {
		t.Errorf("BK02: SQL failure must remain gated without rebuilding services at this stage")
	}
	bk02AssertOldState(t, f)
	if sha256.Sum256(bk02ReadFile(t, f.path)) != before {
		t.Error("BK02: selected archive changed")
	}
	archives, err := f.svc.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	var preRestoreCount int
	for _, a := range archives {
		if a.BackupType == "pre_restore" && a.ID != bk02SQLArchiveID {
			preRestoreCount++
			path, err := f.svc.GetBackupPath(a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.svc.ValidateArchive(path, true, bk02Migration, ""); err != nil {
				t.Errorf("pre_restore invalid: %v", err)
			}
		}
	}
	if preRestoreCount != 1 {
		t.Errorf("expected one distinct pre_restore, got %d", preRestoreCount)
	}
}
