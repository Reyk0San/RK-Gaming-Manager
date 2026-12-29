package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBK01OperationLeaseSerializesMutations(t *testing.T) {
	dir := t.TempDir()
	first := NewService(nil, "", dir, t.TempDir(), "test")
	second := NewService(nil, "", dir, t.TempDir(), "test")
	const id = "nexorious-backup-20261226-120000"
	path := filepath.Join(dir, id+".tar.gz")
	if err := os.WriteFile(path, []byte("protected"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := first.acquireOperation()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()

	for _, candidate := range []*Service{first, second} {
		for _, kind := range []string{"manual", "scheduled", "pre_restore"} {
			if _, err := candidate.CreateBackup(kind); !errors.Is(err, ErrOperationInProgress) {
				t.Errorf("create %s: expected conflict, got %v", kind, err)
			}
		}
		if err := candidate.DeleteBackup(id); !errors.Is(err, ErrOperationInProgress) {
			t.Errorf("delete: expected conflict, got %v", err)
		}
		if err := candidate.ApplyRetention("count", 0); !errors.Is(err, ErrOperationInProgress) {
			t.Errorf("retention: expected conflict, got %v", err)
		}
		if err := candidate.RestoreBackup(id, RestoreOpts{}); !errors.Is(err, ErrOperationInProgress) {
			t.Errorf("restore: expected conflict, got %v", err)
		}
		if _, err := candidate.RestoreFromUpload(path, RestoreOpts{}); !errors.Is(err, ErrOperationInProgress) {
			t.Errorf("upload restore: expected conflict, got %v", err)
		}
		if _, err := candidate.RestoreFromArchive(path, RestoreOpts{}); !errors.Is(err, ErrOperationInProgress) {
			t.Errorf("disk restore: expected conflict, got %v", err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "protected" {
		t.Fatalf("archive modified while lease held: %v", err)
	}

	// An unrelated backup directory can still operate.
	independent := NewService(nil, "", t.TempDir(), t.TempDir(), "test")
	unlockIndependent, err := independent.acquireOperation()
	if err != nil {
		t.Fatal(err)
	}
	unlockIndependent()

	release()
	release = nil
	if err := second.DeleteBackup(id); err != nil {
		t.Fatalf("lease did not release: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("delete did not complete: %v", err)
	}
}

func TestBK01OperationLeaseReleasedAfterError(t *testing.T) {
	dir := t.TempDir()
	first := NewService(nil, "%", dir, t.TempDir(), "test")
	if _, err := first.CreateBackup("manual"); err == nil {
		t.Fatal("expected invalid database URL")
	}
	second := NewService(nil, "", dir, t.TempDir(), "test")
	release, err := second.acquireOperation()
	if err != nil {
		t.Fatalf("lease retained after failed backup: %v", err)
	}
	release()
	// Also ensure the in-process lock was released.
	release, err = first.acquireOperation()
	if err != nil {
		t.Fatal(err)
	}
	release()
}
