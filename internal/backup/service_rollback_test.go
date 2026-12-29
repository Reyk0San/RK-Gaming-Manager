package backup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uptrace/bun"
)

func createRollbackTestArchive(t *testing.T, backupDir, id string) {
	t.Helper()
	base := bk01Stage(t, id, "SELECT 1;\n")
	manifestPath := filepath.Join(base, id, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.BackupType = "pre_restore"
	data, err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := createTarGz(filepath.Join(backupDir, id+".tar.gz"), base, id); err != nil {
		t.Fatal(err)
	}
}

func TestHandleRestoreFailure_RollbackDropSchemaFails(t *testing.T) {
	backupDir := t.TempDir()
	storageDir := t.TempDir()

	preRestoreID := "nexorious-backup-20260101-000000"
	createRollbackTestArchive(t, backupDir, preRestoreID)

	origCommand, origRestore := RunPsqlCommand, RunPsqlRestore
	t.Cleanup(func() {
		RunPsqlCommand, RunPsqlRestore = origCommand, origRestore
	})
	dropReached := false
	RunPsqlCommand = func(_ DBConnParams, _ string) error { return nil }
	RunPsqlRestore = func(_ DBConnParams, _ string) error {
		dropReached = true
		return errors.New("simulated drop schema failure inside transaction")
	}

	var capturedState string
	opts := RestoreOpts{
		SetMaintenance:  func(bool) {},
		ShutdownPool:    func() {},
		StopScheduler:   func() {},
		CloseDB:         func() error { return nil },
		ReconnectDB:     func() (*bun.DB, error) { return nil, errors.New("should not reach reconnect") },
		RebuildServices: func(*bun.DB) error { return nil },
		ReinitMigrator:  func(*bun.DB) error { return nil },
		SetAppState:     func(s string) { capturedState = s },
		MaxMigration:    "99999999999999",
	}

	originalErr := errors.New("primary restore failed")
	svc := &Service{backupPath: backupDir, storagePath: storageDir}

	err := svc.handleRestoreFailure(originalErr, preRestoreID, DBConnParams{}, opts)

	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "rollback failed") {
		t.Errorf("error %q should contain 'rollback failed'", err.Error())
	}
	if !errors.Is(err, originalErr) {
		t.Errorf("error should wrap originalErr; got: %v", err)
	}
	if !dropReached {
		t.Error("rollback did not reach simulated drop failure")
	}
	if capturedState != "db_unavailable" {
		t.Errorf("SetAppState got %q, want 'db_unavailable'", capturedState)
	}
}
