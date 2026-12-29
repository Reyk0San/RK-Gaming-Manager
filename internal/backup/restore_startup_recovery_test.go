package backup_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/drzero42/nexorious/internal/backup"
)

func bk02AssertStartupRecoveryPhase(t *testing.T, svc *backup.Service, want string) {
	t.Helper()
	j, err := backup.ReadRestoreJournal(svc.BackupPath())
	if err != nil || j == nil || j.Phase != want {
		t.Fatalf("durable phase=%+v err=%v want=%s", j, err, want)
	}
}

func TestBK02StartupRecoveryCommittedRetryAndCompletion(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02CommitRecovery(t, f, true)
	ctx := context.Background()
	dir := f.svc.BackupPath()
	sourceBefore := bk02ReadFile(t, f.path)
	prePath := filepath.Join(dir, j.PreRestoreFile)
	preBefore := bk02ReadFile(t, prePath)
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, "CREATE TABLE public.bk02_startup_retained (id int)"); err != nil {
		t.Fatal(err)
	}
	restarted := backup.NewService(nil, f.dsn, dir, f.storage, "test")
	recovery, err := restarted.BeginStartupRecovery(ctx, bk02DataRecoveryOpts())
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Close()
	if recovery.State() != backup.RecoveryCommitted {
		t.Fatalf("state=%s", recovery.State())
	}
	bk02AssertStartupRecoveryPhase(t, restarted, backup.RestorePhaseDataRecovered)
	if err := f.svc.ApplyRetention("count", 100); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Fatalf("startup recovery lost exclusive lease: %v", err)
	}
	if err := recovery.Complete(ctx, nil); !errors.Is(err, backup.ErrRestoreStartupBlocked) {
		t.Fatalf("completion without readiness accepted: %v", err)
	}
	failure := errors.New("simulated readiness failure")
	if err := recovery.Complete(ctx, func(context.Context, backup.RestoreRecoveryState) error {
		return failure
	}); !errors.Is(err, failure) {
		t.Fatalf("readiness failure not propagated: %v", err)
	}
	bk02AssertStartupRecoveryPhase(t, restarted, backup.RestorePhaseDataRecovered)
	recovery.Close()
	if err := recovery.Complete(ctx, func(context.Context, backup.RestoreRecoveryState) error {
		t.Error("verification called after lease release")
		return nil
	}); err == nil {
		t.Fatal("completion allowed after lease release")
	}

	// Simulate another cold startup after the failed readiness check.
	recovery2, err := restarted.BeginStartupRecovery(ctx, bk02DataRecoveryOpts())
	if err != nil {
		t.Fatal(err)
	}
	defer recovery2.Close()
	checks := 0
	verify := func(ctx context.Context, state backup.RestoreRecoveryState) error {
		checks++
		if state != backup.RecoveryCommitted {
			t.Fatalf("unexpected recovery state: %s", state)
		}
		return db.PingContext(ctx)
	}
	if err := recovery2.Complete(ctx, verify); err != nil {
		t.Fatal(err)
	}
	if err := recovery2.Complete(ctx, verify); err != nil || checks != 1 {
		t.Fatalf("completion is not idempotent: checks=%d err=%v", checks, err)
	}
	bk02AssertStartupRecoveryPhase(t, restarted, backup.RestorePhaseCompleted)
	if err := f.svc.ApplyRetention("count", 100); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Fatalf("terminal journal released lease before caller: %v", err)
	}
	recovery2.Close()
	release, err := f.svc.AcquireStartupRestoreGuard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if !bytes.Equal(sourceBefore, bk02ReadFile(t, f.path)) || !bytes.Equal(preBefore, bk02ReadFile(t, prePath)) {
		t.Fatal("source or pre_restore changed")
	}
	if string(bk02ReadFile(t, filepath.Join(f.storage, "cover_art", "new.jpg"))) != "new-cover" {
		t.Fatal("recovered cover not present")
	}
	var marker bool
	if err := db.QueryRowContext(ctx, "SELECT to_regclass('public.bk02_startup_retained') IS NOT NULL").Scan(&marker); err != nil || !marker {
		t.Fatalf("committed SQL was replayed: %v", err)
	}
	bk02ReadProof(t, f, j.Proof, true)
}

func TestBK02StartupRecoveryPreparedTerminalPreservesOriginal(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	ctx := context.Background()
	j := bk02RecoveryJournal(t, f, backup.RestorePhasePrepared)
	bk02WriteRecoveryJournal(t, f.svc.BackupPath(), j)
	archive := bk02ReadFile(t, f.path)
	recovery, err := f.svc.BeginStartupRecovery(ctx, bk02DataRecoveryOpts())
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Close()
	if recovery.State() != backup.RecoveryPrepared {
		t.Fatalf("state=%s", recovery.State())
	}
	bk02AssertStartupRecoveryPhase(t, f.svc, backup.RestorePhaseAborted)
	if err := recovery.Complete(ctx, func(_ context.Context, state backup.RestoreRecoveryState) error {
		if state != backup.RecoveryPrepared {
			t.Fatalf("state=%s", state)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	bk02AssertStartupRecoveryPhase(t, f.svc, backup.RestorePhaseAbortedCompleted)
	recovery.Close()
	release, err := f.svc.AcquireStartupRestoreGuard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := f.svc.ApplyRetention("count", 100); err != nil {
		t.Fatalf("aborted terminal state did not release mutation gate: %v", err)
	}
	if !bytes.Equal(archive, bk02ReadFile(t, f.path)) {
		t.Fatal("original archive changed")
	}
	bk02ReadProof(t, f, j.Proof, false)
	bk02AssertOldState(t, f)
}

func TestBK02StartupRecoveryIndeterminateRemainsBlocked(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	j := bk02RecoveryJournal(t, f, backup.RestorePhaseApplying)
	path := bk02WriteRecoveryJournal(t, f.svc.BackupPath(), j)
	before := bk02ReadFile(t, path)
	for i := 0; i < 2; i++ {
		r, err := f.svc.BeginStartupRecovery(context.Background(), bk02DataRecoveryOpts())
		if r != nil {
			r.Close()
			t.Fatal("indeterminate recovery admitted startup")
		}
		if !errors.Is(err, backup.ErrRestoreStartupBlocked) || errors.Is(err, backup.ErrOperationInProgress) {
			t.Fatalf("indeterminate state did not block cleanly: %v", err)
		}
		if !bytes.Equal(before, bk02ReadFile(t, path)) {
			t.Fatal("indeterminate journal changed")
		}
	}
	bk02AssertOldState(t, f)
}
