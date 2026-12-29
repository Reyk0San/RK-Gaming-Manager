//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func cbr03Write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func cbr03Stage(t *testing.T, dir, text string) string {
	t.Helper()
	f, err := os.CreateTemp(dir, archiveStagePrefix+"*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if !isArchiveStageName(filepath.Base(f.Name())) {
		t.Fatal("Go tempfile naming contract changed")
	}
	return f.Name()
}

func cbr03Absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("stage remains: %s (%v)", filepath.Base(path), err)
	}
}

func cbr03Content(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("preserved file %s changed: %v", filepath.Base(path), err)
	}
}

func cbr03Opts() RecoveryDataOpts {
	return RecoveryDataOpts{RequireQuiesced: func() error { return nil }}
}

func TestCBR03StartupRecoveryRemovesOnlyPrivateStages(t *testing.T) {
	dir := t.TempDir()
	first := cbr03Stage(t, dir, "partial synthetic")
	second := cbr03Stage(t, dir, "validated synthetic")
	link := cbr03Stage(t, dir, "published synthetic")
	final := filepath.Join(dir, "nexorious-backup-20261227-010000.tar.gz")
	if err := os.Link(link, final); err != nil {
		t.Fatal(err)
	}
	infoBefore, err := os.Lstat(final)
	if err != nil {
		t.Fatal(err)
	}
	foreign := map[string]string{
		".rk-backup-stage-abc":                    "foreign suffix",
		".rk-backup-stage-000012":                 "noncanonical suffix",
		".rk-backup-stage-4294967296":             "out of range",
		".rk-backup-stage-321.tar.gz":             "foreign archive",
		".rk-backup-stage-1234":                   "foreign permissions",
		"nexorious-backup-20261227-020000.tar.gz": "pre_restore synthetic",
		"unrelated.txt":                           "foreign file",
	}
	for name, content := range foreign {
		mode := os.FileMode(0o600)
		if name == ".rk-backup-stage-1234" {
			mode = 0o644
		}
		cbr03Write(t, filepath.Join(dir, name), content, mode)
	}
	sub := filepath.Join(dir, ".rk-backup-stage-222")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	cbr03Write(t, filepath.Join(sub, ".rk-backup-stage-1"), "nested", 0o600)
	outside := filepath.Join(t.TempDir(), "outside")
	cbr03Write(t, outside, "outside", 0o600)
	symlink := filepath.Join(dir, ".rk-backup-stage-333")
	if err := os.Symlink(outside, symlink); err != nil {
		t.Fatal(err)
	}
	svc := NewService(nil, "", dir, t.TempDir(), "test")
	recovery, err := svc.BeginStartupRecovery(context.Background(), cbr03Opts())
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Close()
	if recovery.State() != RecoveryInactive {
		t.Fatalf("startup state: %s", recovery.State())
	}
	for _, path := range []string{first, second, link} {
		cbr03Absent(t, path)
	}
	cbr03Content(t, final, "published synthetic")
	infoAfter, err := os.Lstat(final)
	if err != nil || !os.SameFile(infoBefore, infoAfter) {
		t.Fatal("published inode changed")
	}
	for name, content := range foreign {
		cbr03Content(t, filepath.Join(dir, name), content)
	}
	cbr03Content(t, filepath.Join(sub, ".rk-backup-stage-1"), "nested")
	cbr03Content(t, outside, "outside")
	if target, err := os.Readlink(symlink); err != nil || target != outside {
		t.Fatal("foreign symlink changed")
	}
	recovery.Close()
	// Idempotent startup; permanent lock, final and foreign files remain.
	release, err := svc.AcquireStartupRestoreGuard(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	cbr03Content(t, final, "published synthetic")
}

func TestCBR03OperationLeasePreventsActiveCleanup(t *testing.T) {
	dir := t.TempDir()
	first := NewService(nil, "", dir, t.TempDir(), "test")
	second := NewService(nil, "", dir, t.TempDir(), "test")
	release, err := first.acquireOperation()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	stage := cbr03Stage(t, dir, "active")
	if unlock, err := second.acquireOperation(); !errors.Is(err, ErrOperationInProgress) {
		if unlock != nil {
			unlock()
		}
		t.Fatalf("operation conflict expected: %v", err)
	}
	if r, err := second.BeginStartupRecovery(context.Background(), cbr03Opts()); !errors.Is(err, ErrOperationInProgress) {
		if r != nil {
			r.Close()
		}
		t.Fatalf("startup conflict expected: %v", err)
	}
	cbr03Content(t, stage, "active")
	release()
	release = nil
	unlock, err := second.acquireOperation()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	cbr03Absent(t, stage)
}

func TestCBR03InvalidJournalPreservesStage(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(nil, "", dir, t.TempDir(), "test")
	stage := cbr03Stage(t, dir, "evidence")
	journal := filepath.Join(dir, RestoreJournalFile)
	cbr03Write(t, journal, "{", 0o600)
	if r, err := svc.BeginStartupRecovery(context.Background(), cbr03Opts()); !errors.Is(err, ErrRestoreStartupBlocked) {
		if r != nil {
			r.Close()
		}
		t.Fatalf("invalid journal admitted: %v", err)
	}
	if release, err := svc.acquireOperation(); !errors.Is(err, ErrOperationInProgress) {
		if release != nil {
			release()
		}
		t.Fatalf("invalid journal admitted operation: %v", err)
	}
	cbr03Content(t, stage, "evidence")
	cbr03Content(t, journal, "{")
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	r, err := svc.BeginStartupRecovery(context.Background(), cbr03Opts())
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	cbr03Absent(t, stage)
}
