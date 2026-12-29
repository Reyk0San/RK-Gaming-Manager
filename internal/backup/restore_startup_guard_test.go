package backup_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/drzero42/nexorious/internal/backup"
)

func TestBK02StartupGuardInactiveAndExclusiveLease(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	first := backup.NewService(nil, "", dir, t.TempDir(), "test")
	second := backup.NewService(nil, "", dir, t.TempDir(), "test")
	release, err := first.AcquireStartupRestoreGuard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if other, err := second.AcquireStartupRestoreGuard(ctx); !errors.Is(err, backup.ErrRestoreStartupBlocked) || !errors.Is(err, backup.ErrOperationInProgress) {
		if other != nil {
			other()
		}
		t.Fatalf("concurrent startup guard bypassed lease: %v", err)
	}
	if err := second.ApplyRetention("count", 0); !errors.Is(err, backup.ErrOperationInProgress) {
		t.Fatalf("backup mutation bypassed startup lease: %v", err)
	}
	release()
	release() // idempotent explicit/deferred release

	// Completed journal is inactive even if retention removed its archive.
	j := backup.RestoreJournal{
		Version: 1, Phase: backup.RestorePhaseCompleted, Setup: true,
		SourceFile: "removed-by-retention.tar.gz",
		Proof: backup.RestoreProof{
			OperationID:   strings.Repeat("a", 32),
			ArchiveSHA256: strings.Repeat("b", 64),
		},
	}
	path := bk02WriteRecoveryJournal(t, dir, j)
	before := bk02ReadFile(t, path)
	after, err := second.AcquireStartupRestoreGuard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	after()
	if !bytes.Equal(before, bk02ReadFile(t, path)) {
		t.Fatal("inactive startup rewrote the journal")
	}
}

func TestBK02StartupGuardCorruptionAndCancellation(t *testing.T) {
	dir := t.TempDir()
	svc := backup.NewService(nil, "", dir, t.TempDir(), "test")
	path := filepath.Join(dir, backup.RestoreJournalFile)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		// Repeated failure must neither mutate the evidence nor leak a lease.
		release, err := svc.AcquireStartupRestoreGuard(context.Background())
		if release != nil {
			release()
			t.Fatal("corrupt journal admitted startup")
		}
		if !errors.Is(err, backup.ErrRestoreStartupBlocked) || !strings.Contains(err.Error(), "state=blocked") || errors.Is(err, backup.ErrOperationInProgress) {
			t.Fatalf("incorrect corrupt-journal diagnostic: %v", err)
		}
		if string(bk02ReadFile(t, path)) != "{" {
			t.Fatal("corrupt journal overwritten")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	release, err := svc.AcquireStartupRestoreGuard(ctx)
	if release != nil {
		release()
		t.Fatal("canceled startup was admitted")
	}
	if !errors.Is(err, context.Canceled) || !errors.Is(err, backup.ErrRestoreStartupBlocked) {
		t.Fatalf("incorrect cancellation diagnostic: %v", err)
	}
}

func TestBK02StartupGuardRealPostgresActivePhases(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	ctx := context.Background()
	dir := f.svc.BackupPath()
	restarted := backup.NewService(nil, f.dsn, dir, f.storage, "test")
	j := bk02RecoveryJournal(t, f, backup.RestorePhasePrepared)
	archive := bk02ReadFile(t, f.path)
	assertBlocked := func(phase string, state backup.RestoreRecoveryState) {
		t.Helper()
		j.Phase = phase
		path := bk02WriteRecoveryJournal(t, dir, j)
		before := bk02ReadFile(t, path)
		release, err := restarted.AcquireStartupRestoreGuard(ctx)
		if release != nil {
			release()
			t.Fatal("active restore admitted normal startup")
		}
		if !errors.Is(err, backup.ErrRestoreStartupBlocked) ||
			!strings.Contains(err.Error(), "state="+string(state)) ||
			!strings.Contains(err.Error(), "phase="+phase) {
			t.Fatalf("unexpected startup diagnostic for %s: %v", phase, err)
		}
		t.Logf("blocked startup: phase=%s state=%s", phase, state)
		if !bytes.Equal(before, bk02ReadFile(t, path)) || !bytes.Equal(archive, bk02ReadFile(t, f.path)) {
			t.Fatal("startup guard modified evidence")
		}
	}
	assertBlocked(backup.RestorePhasePrepared, backup.RecoveryPrepared)
	// An unavailable proof database cannot be mistaken for an absent proof.
	unavailable := backup.NewService(nil, "postgres://nobody:nope@127.0.0.1:1/none?sslmode=disable", dir, f.storage, "test")
	release, err := unavailable.AcquireStartupRestoreGuard(ctx)
	if release != nil {
		release()
		t.Fatal("startup admitted without access to commit proof")
	}
	if !errors.Is(err, backup.ErrRestoreStartupBlocked) || !strings.Contains(err.Error(), "state=blocked") {
		t.Fatalf("unavailable proof database did not block startup: %v", err)
	}
	assertBlocked(backup.RestorePhaseAborted, backup.RecoveryPrepared)
	assertBlocked(backup.RestorePhaseApplying, backup.RecoveryIndeterminate)
	assertBlocked(backup.RestorePhaseCommitted, backup.RecoveryBlocked)
	bk02AssertOldState(t, f)

	conn, err := backup.ParseDatabaseURL(f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the crash window: SQL committed, durable phase still applying.
	j.Phase = backup.RestorePhaseApplying
	bk02WriteRecoveryJournal(t, dir, j)
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, bk02ValidSQL), j.Proof); err != nil {
		t.Fatal(err)
	}
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, "CREATE TABLE public.bk02_startup_marker (id int)"); err != nil {
		t.Fatal(err)
	}
	assertBlocked(backup.RestorePhaseApplying, backup.RecoveryCommitted)
	assertBlocked(backup.RestorePhaseCommitted, backup.RecoveryCommitted)
	assertBlocked(backup.RestorePhaseDataRecovered, backup.RecoveryCommitted)
	assertBlocked(backup.RestorePhasePrepared, backup.RecoveryBlocked)
	var marker bool
	if err := db.QueryRowContext(ctx, "SELECT to_regclass('public.bk02_startup_marker') IS NOT NULL").Scan(&marker); err != nil || !marker {
		t.Fatalf("startup replayed committed SQL: %v", err)
	}
	if string(bk02ReadFile(t, filepath.Join(f.storage, "cover_art", "original.jpg"))) != "old-cover" {
		t.Fatal("diagnostic startup changed covers")
	}
	bk02ReadProof(t, f, j.Proof, true)
}
