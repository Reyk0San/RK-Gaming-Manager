package backup_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/drzero42/nexorious/internal/backup"
)

func bk02WriteRecoveryJournal(t *testing.T, dir string, j backup.RestoreJournal) string {
	t.Helper()
	data, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, backup.RestoreJournalFile)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func bk02RecoveryJournal(t *testing.T, f bk02SQLFixture, phase string) backup.RestoreJournal {
	t.Helper()
	return backup.RestoreJournal{
		Version:          1,
		Phase:            phase,
		Proof:            bk02NewProof(t, f),
		SourceFile:       filepath.Base(f.path),
		MigrationVersion: bk02Migration,
		Setup:            true,
	}
}

func bk02AssertRecovery(t *testing.T, svc *backup.Service, want backup.RestoreRecoveryState, wantErr bool) {
	t.Helper()
	path := filepath.Join(svc.BackupPath(), backup.RestoreJournalFile)
	before, readErr := os.ReadFile(path)
	report, err := svc.InspectRestoreRecovery(context.Background())
	if report.State != want || (err != nil) != wantErr {
		t.Fatalf("recovery state=%s want=%s error=%v wantError=%v", report.State, want, err, wantErr)
	}
	after, afterErr := os.ReadFile(path)
	if !bytes.Equal(before, after) || (readErr == nil) != (afterErr == nil) {
		t.Fatal("inspection modified journal")
	}
}

func TestBK02RecoveryInspectionInactiveAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	svc := backup.NewService(nil, "", dir, t.TempDir(), "test")
	bk02AssertRecovery(t, svc, backup.RecoveryInactive, false)

	j := backup.RestoreJournal{
		Version:    1,
		Phase:      backup.RestorePhaseCompleted,
		Proof:      backup.RestoreProof{OperationID: strings.Repeat("a", 32), ArchiveSHA256: strings.Repeat("b", 64)},
		SourceFile: "removed-by-retention.tar.gz",
		Setup:      true,
	}
	path := bk02WriteRecoveryJournal(t, dir, j)
	bk02AssertRecovery(t, svc, backup.RecoveryInactive, false)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	bk02AssertRecovery(t, svc, backup.RecoveryBlocked, true)
	if err := svc.ApplyRetention("count", 0); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Fatalf("corrupt journal did not block mutations: %v", err)
	}
}

func TestBK02RecoveryInspectionUnappliedAndAmbiguous(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02RecoveryJournal(t, f, backup.RestorePhasePrepared)
	dir := f.svc.BackupPath()
	bk02WriteRecoveryJournal(t, dir, j)
	bk02AssertRecovery(t, f.svc, backup.RecoveryPrepared, false)

	j.Phase = backup.RestorePhaseApplying
	bk02WriteRecoveryJournal(t, dir, j)
	bk02AssertRecovery(t, f.svc, backup.RecoveryIndeterminate, false)
	if err := f.svc.DeleteBackup(bk02SQLArchiveID); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Fatalf("inspection released mutation gate: %v", err)
	}
	bk02AssertOldState(t, f)

	j.Phase = backup.RestorePhaseCommitted
	bk02WriteRecoveryJournal(t, dir, j)
	bk02AssertRecovery(t, f.svc, backup.RecoveryBlocked, true)
}

func TestBK02RecoveryInspectionCommitAndContradictions(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02RecoveryJournal(t, f, backup.RestorePhaseApplying)
	dir := f.svc.BackupPath()
	bk02WriteRecoveryJournal(t, dir, j)
	conn, err := backup.ParseDatabaseURL(f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, bk02ValidSQL), j.Proof); err != nil {
		t.Fatal(err)
	}

	// Simulate the window after SQL commit but before the journal advances.
	restarted := backup.NewService(nil, f.dsn, dir, f.storage, "test")
	bk02AssertRecovery(t, restarted, backup.RecoveryCommitted, false)
	j.Phase = backup.RestorePhaseCommitted
	bk02WriteRecoveryJournal(t, dir, j)
	bk02AssertRecovery(t, restarted, backup.RecoveryCommitted, false)

	j.Phase = backup.RestorePhasePrepared
	bk02WriteRecoveryJournal(t, dir, j)
	bk02AssertRecovery(t, restarted, backup.RecoveryBlocked, true)

	// A mismatched digest with the same operation ID must also block.
	j.Phase = backup.RestorePhaseApplying
	j.SourceFile = "other.tar.gz"
	other := []byte("different source")
	if err := os.WriteFile(filepath.Join(dir, j.SourceFile), other, 0o600); err != nil {
		t.Fatal(err)
	}
	j.Proof.ArchiveSHA256 = fmt.Sprintf("%x", sha256.Sum256(other))
	bk02WriteRecoveryJournal(t, dir, j)
	bk02AssertRecovery(t, restarted, backup.RecoveryBlocked, true)

	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM bk02_imported").Scan(&count); err != nil || count != 2 {
		t.Fatalf("committed records changed: count=%d err=%v", count, err)
	}
	// The diagnostic cannot promote covers or replay SQL.
	if got := bk02ReadFile(t, filepath.Join(f.storage, "cover_art", "original.jpg")); string(got) != "old-cover" {
		t.Fatal("inspection modified original cover")
	}
}

func TestBK02RecoveryInspectionArchiveIntegrity(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02RecoveryJournal(t, f, backup.RestorePhaseApplying)
	dir := f.svc.BackupPath()
	j.Setup = false
	j.PreRestoreFile = "pre_restore-test.tar.gz"
	pre := filepath.Join(dir, j.PreRestoreFile)
	data := []byte("protected pre_restore bytes")
	j.PreRestoreSHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	bk02WriteRecoveryJournal(t, dir, j)
	bk02AssertRecovery(t, f.svc, backup.RecoveryBlocked, true) // missing

	if err := os.WriteFile(pre, data, 0o600); err != nil {
		t.Fatal(err)
	}
	bk02AssertRecovery(t, f.svc, backup.RecoveryIndeterminate, false)
	if err := os.WriteFile(pre, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	bk02AssertRecovery(t, f.svc, backup.RecoveryBlocked, true)
	if err := os.WriteFile(pre, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path, []byte("changed source"), 0o600); err != nil {
		t.Fatal(err)
	}
	bk02AssertRecovery(t, f.svc, backup.RecoveryBlocked, true)
}

func TestBK02RecoveryInspectionUnavailableDatabase(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02RecoveryJournal(t, f, backup.RestorePhaseApplying)
	dir := f.svc.BackupPath()
	bk02WriteRecoveryJournal(t, dir, j)
	svc := backup.NewService(nil, "postgres://test:test@127.0.0.1:1/unavailable?sslmode=disable", dir, f.storage, "test")
	bk02AssertRecovery(t, svc, backup.RecoveryBlocked, true)
}
