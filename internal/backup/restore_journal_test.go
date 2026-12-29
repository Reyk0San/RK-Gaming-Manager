package backup_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/uptrace/bun"

	"github.com/drzero42/nexorious/internal/backup"
)

func bk02Journal(t *testing.T, f bk02SQLFixture, phase string) *backup.RestoreJournal {
	t.Helper()
	j, err := backup.ReadRestoreJournal(f.svc.BackupPath())
	if err != nil || j == nil {
		t.Fatalf("read durable journal: %v", err)
	}
	if j.Phase != phase {
		t.Fatalf("journal phase=%s want=%s", j.Phase, phase)
	}
	if j.SourceFile != filepath.Base(f.path) {
		t.Fatal("journal source differs")
	}
	if want := fmt.Sprintf("%x", sha256.Sum256(bk02ReadFile(t, f.path))); j.Proof.ArchiveSHA256 != want {
		t.Fatal("journal source digest differs")
	}
	if !j.Setup {
		p := filepath.Join(f.svc.BackupPath(), j.PreRestoreFile)
		if want := fmt.Sprintf("%x", sha256.Sum256(bk02ReadFile(t, p))); j.PreRestoreSHA256 != want {
			t.Fatal("journal recovery archive digest differs")
		}
		if _, err := f.svc.ValidateArchive(p, true, bk02Migration, ""); err != nil {
			t.Fatalf("invalid recovery archive: %v", err)
		}
	}
	return j
}

func TestBK02RestoreJournalRecordsCompletedCommit(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	err, maintenance, rebuilds := bk02RunSQLRestore(t, f, false)
	if err != nil || maintenance || rebuilds != 1 {
		t.Fatalf("restore failed: %v maintenance=%v rebuilds=%d", err, maintenance, rebuilds)
	}
	j := bk02Journal(t, f, backup.RestorePhaseCompleted)
	if j.Setup {
		t.Fatal("admin restore recorded as setup")
	}
	bk02ReadProof(t, f, j.Proof, true)
	if err := f.svc.ApplyRetention("count", 10); err != nil {
		t.Fatalf("completed journal blocked normal operations: %v", err)
	}
}

func TestBK02RestoreJournalProtectsUnresolvedAttempt(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02FailedSQL)
	err, maintenance, rebuilds := bk02RunSQLRestore(t, f, false)
	if err == nil || !maintenance || rebuilds != 0 {
		t.Fatalf("failure not gated: %v maintenance=%v rebuilds=%d", err, maintenance, rebuilds)
	}
	j := bk02Journal(t, f, backup.RestorePhaseApplying)
	bk02ReadProof(t, f, j.Proof, false)
	bk02AssertOldState(t, f)

	// A new service instance must also refuse mutation after the lease is
	// released: protection comes from durable state, not the old mutex.
	restarted := backup.NewService(nil, f.dsn, f.svc.BackupPath(), f.storage, "test")
	if err := restarted.DeleteBackup(bk02SQLArchiveID); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Errorf("source deletion not blocked: %v", err)
	}
	if err := restarted.ApplyRetention("count", 0); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Errorf("retention not blocked: %v", err)
	}
	if _, err := restarted.CreateBackup("manual"); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Errorf("backup not blocked: %v", err)
	}
	if err := restarted.RestoreBackup(bk02SQLArchiveID, backup.RestoreOpts{}); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Errorf("second restore not blocked: %v", err)
	}
	bk02Journal(t, f, backup.RestorePhaseApplying)
}

func TestBK02RestoreJournalPostCommitFailureDoesNotReplaySQL(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	maintenance := false
	state := ""
	failure := errors.New("simulated rebuild failure after commit")
	opts := backup.RestoreOpts{
		SkipPreRestore: true,
		SetMaintenance: func(active bool) { maintenance = active },
		ShutdownPool:   func() {},
		StopScheduler:  func() {},
		CloseDB: func() error {
			bk02Journal(t, f, backup.RestorePhasePrepared)
			return f.db.Close()
		},
		ReconnectDB: func() (*bun.DB, error) {
			bk02Journal(t, f, backup.RestorePhaseCommitted)
			db := bk02OpenDB(f.dsn)
			t.Cleanup(func() { _ = db.Close() })
			return db, db.PingContext(context.Background())
		},
		RebuildServices: func(*bun.DB) error { return failure },
		ReinitMigrator: func(*bun.DB) error {
			t.Error("must not continue after failed rebuild")
			return nil
		},
		SetAppState:  func(v string) { state = v },
		MaxMigration: bk02Migration,
	}
	err := f.svc.RestoreBackup(bk02SQLArchiveID, opts)
	if !errors.Is(err, failure) || !maintenance || state != "db_unavailable" {
		t.Fatalf("postcommit failure not gated: %v maintenance=%v state=%s", err, maintenance, state)
	}
	j := bk02Journal(t, f, backup.RestorePhaseCommitted)
	bk02ReadProof(t, f, j.Proof, true)
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM bk02_imported").Scan(&count); err != nil || count != 2 {
		t.Fatalf("committed import was lost: count=%d err=%v", count, err)
	}
}

func TestBK02RestoreJournalCorruptionBlocksMutations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, backup.RestoreJournalFile)
	if err := os.WriteFile(path, []byte(`{"version":1,"phase":"completed"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.ReadRestoreJournal(dir); err == nil {
		t.Fatal("corrupt journal accepted")
	}
	svc := backup.NewService(nil, "", dir, t.TempDir(), "test")
	if err := svc.ApplyRetention("count", 0); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Fatalf("mutation not blocked by corrupt journal: %v", err)
	}
}
