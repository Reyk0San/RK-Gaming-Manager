package backup_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/drzero42/nexorious/internal/backup"
)

func bk02DataRecoveryOpts() backup.RecoveryDataOpts {
	return backup.RecoveryDataOpts{
		RequireQuiesced: func() error { return nil },
		MaxMigration:    bk02Migration,
	}
}

func bk02RecoverData(t *testing.T, svc *backup.Service, opts backup.RecoveryDataOpts, phase string) {
	t.Helper()
	report, err := svc.RecoverRestoreData(context.Background(), opts)
	if err != nil || report.Journal == nil || report.Journal.Phase != phase {
		t.Fatalf("recovery phase=%+v err=%v want=%s", report, err, phase)
	}
	j, err := backup.ReadRestoreJournal(svc.BackupPath())
	if err != nil || j == nil || j.Phase != phase {
		t.Fatalf("durable phase=%+v err=%v want=%s", j, err, phase)
	}
	if err := svc.ApplyRetention("count", 0); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Fatalf("data recovery prematurely opened mutation gate: %v", err)
	}
}

func bk02CommitRecovery(t *testing.T, f bk02SQLFixture, admin bool) backup.RestoreJournal {
	t.Helper()
	j := bk02RecoveryJournal(t, f, backup.RestorePhaseApplying)
	if admin {
		id, err := f.svc.CreateBackup("pre_restore")
		if err != nil {
			t.Fatal(err)
		}
		p, err := f.svc.GetBackupPath(id)
		if err != nil {
			t.Fatal(err)
		}
		j.Setup = false
		j.PreRestoreFile = filepath.Base(p)
		j.PreRestoreSHA256 = fmt.Sprintf("%x", sha256.Sum256(bk02ReadFile(t, p)))
	}
	bk02WriteRecoveryJournal(t, f.svc.BackupPath(), j)
	conn, err := backup.ParseDatabaseURL(f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, bk02ValidSQL), j.Proof); err != nil {
		t.Fatal(err)
	}
	return j
}

func TestBK02DataRecoveryPreparedAbortIsIdempotent(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02RecoveryJournal(t, f, backup.RestorePhasePrepared)
	path := bk02WriteRecoveryJournal(t, f.svc.BackupPath(), j)
	source := bk02ReadFile(t, f.path)
	for i := 0; i < 2; i++ {
		bk02RecoverData(t, f.svc, bk02DataRecoveryOpts(), backup.RestorePhaseAborted)
		if i == 0 {
			bk02AssertOldState(t, f)
		}
	}
	before := bk02ReadFile(t, path)
	bk02RecoverData(t, f.svc, bk02DataRecoveryOpts(), backup.RestorePhaseAborted)
	if !bytes.Equal(before, bk02ReadFile(t, path)) || !bytes.Equal(source, bk02ReadFile(t, f.path)) {
		t.Fatal("aborted recovery changed archive or rewrote journal")
	}
	bk02ReadProof(t, f, j.Proof, false)
	bk02AssertOldState(t, f)
}

func TestBK02DataRecoveryAmbiguousAndQuiescence(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02RecoveryJournal(t, f, backup.RestorePhaseApplying)
	path := bk02WriteRecoveryJournal(t, f.svc.BackupPath(), j)
	before := bk02ReadFile(t, path)
	for _, opts := range []backup.RecoveryDataOpts{
		{},
		{RequireQuiesced: func() error { return errors.New("workers active") }},
		bk02DataRecoveryOpts(),
	} {
		if _, err := f.svc.RecoverRestoreData(context.Background(), opts); err == nil {
			t.Fatal("unsafe recovery accepted")
		}
		if !bytes.Equal(before, bk02ReadFile(t, path)) {
			t.Fatal("unsafe recovery changed journal")
		}
	}
	bk02AssertOldState(t, f)
}

func TestBK02DataRecoveryCommittedAdminPreservesArchives(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02CommitRecovery(t, f, true)
	dir := f.svc.BackupPath()
	pre := filepath.Join(dir, j.PreRestoreFile)
	sourceBytes := bk02ReadFile(t, f.path)
	preBytes := bk02ReadFile(t, pre)
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	// This marker is deliberately outside the archived SQL. A replay of that
	// SQL would remove it, making the test detect destructive reapplication.
	if _, err := db.ExecContext(context.Background(), "CREATE TABLE bk02_after_commit (id int)"); err != nil {
		t.Fatal(err)
	}
	restarted := backup.NewService(nil, f.dsn, dir, f.storage, "test")
	bk02RecoverData(t, restarted, bk02DataRecoveryOpts(), backup.RestorePhaseDataRecovered)
	journalPath := filepath.Join(dir, backup.RestoreJournalFile)
	before := bk02ReadFile(t, journalPath)
	bk02RecoverData(t, restarted, bk02DataRecoveryOpts(), backup.RestorePhaseDataRecovered)
	if !bytes.Equal(before, bk02ReadFile(t, journalPath)) {
		t.Fatal("idempotent recovery rewrote durable journal")
	}
	if !bytes.Equal(sourceBytes, bk02ReadFile(t, f.path)) || !bytes.Equal(preBytes, bk02ReadFile(t, pre)) {
		t.Fatal("recovery changed protected archives")
	}
	live := filepath.Join(f.storage, "cover_art")
	old := filepath.Join(f.storage, ".rk-cover-recovery-"+j.Proof.OperationID+"-previous")
	if string(bk02ReadFile(t, filepath.Join(live, "new.jpg"))) != "new-cover" ||
		string(bk02ReadFile(t, filepath.Join(old, "original.jpg"))) != "old-cover" {
		t.Fatal("cover promotion or old-tree preservation failed")
	}
	if _, err := os.Stat(filepath.Join(live, "original.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale cover survived in live tree")
	}
	var marker bool
	if err := db.QueryRowContext(context.Background(), "SELECT to_regclass('public.bk02_after_commit') IS NOT NULL").Scan(&marker); err != nil || !marker {
		t.Fatalf("committed SQL was replayed: %v", err)
	}
	bk02ReadProof(t, f, j.Proof, true)
}

func TestBK02DataRecoveryResumesInterruptedCoverPromotion(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02CommitRecovery(t, f, false)
	dir := f.svc.BackupPath()
	j.Phase = backup.RestorePhaseCommitted
	bk02WriteRecoveryJournal(t, dir, j)
	live := filepath.Join(f.storage, "cover_art")
	old := filepath.Join(f.storage, ".rk-cover-recovery-"+j.Proof.OperationID+"-previous")
	// Crash window: prior tree renamed, new tree not yet published.
	if err := os.Rename(live, old); err != nil {
		t.Fatal(err)
	}
	restarted := backup.NewService(nil, f.dsn, dir, f.storage, "test")
	bk02RecoverData(t, restarted, bk02DataRecoveryOpts(), backup.RestorePhaseDataRecovered)
	if string(bk02ReadFile(t, filepath.Join(live, "new.jpg"))) != "new-cover" ||
		string(bk02ReadFile(t, filepath.Join(old, "original.jpg"))) != "old-cover" {
		t.Fatal("interrupted promotion did not recover")
	}
	// A second, unexpected tree cannot be discarded over retained evidence.
	if err := os.WriteFile(filepath.Join(live, "unexpected.jpg"), []byte("unexpected"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.RecoverRestoreData(context.Background(), bk02DataRecoveryOpts()); err == nil {
		t.Fatal("unexpected live tree accepted")
	}
	if string(bk02ReadFile(t, filepath.Join(live, "unexpected.jpg"))) != "unexpected" {
		t.Fatal("unexpected tree destroyed")
	}
}

func TestBK02DataRecoveryRejectsIncompatibleArchive(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02CommitRecovery(t, f, false)
	opts := bk02DataRecoveryOpts()
	opts.MaxMigration = "20200101000001"
	if _, err := f.svc.RecoverRestoreData(context.Background(), opts); err == nil {
		t.Fatal("incompatible source recovered")
	}
	durable, err := backup.ReadRestoreJournal(f.svc.BackupPath())
	if err != nil || durable == nil || durable.Phase != backup.RestorePhaseCommitted {
		t.Fatalf("committed evidence lost: %+v %v", durable, err)
	}
	if string(bk02ReadFile(t, filepath.Join(f.storage, "cover_art", "original.jpg"))) != "old-cover" {
		t.Fatal("old cover changed before validation")
	}
	bk02ReadProof(t, f, j.Proof, true)
	bk02RecoverData(t, f.svc, bk02DataRecoveryOpts(), backup.RestorePhaseDataRecovered)
}
