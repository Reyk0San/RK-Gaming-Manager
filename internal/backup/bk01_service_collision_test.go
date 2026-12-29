package backup_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/backup"
)

// TestBK01CreateBackupPreservesLegacyNames exercises the real service and
// pg_dump against TestMain's isolated PostgreSQL database. Reserve a bounded
// window of legacy, second-based names rather than racing a one-second clock.
func TestBK01CreateBackupPreservesLegacyNames(t *testing.T) {
	backup.CheckTools()
	if !backup.PgDumpAvailable() {
		t.Fatal("qualification requires pg_dump")
	}
	truncateAllTables(t)
	dir := t.TempDir()
	storage := t.TempDir()
	svc := backup.NewService(testDB, testDSN, dir, storage, "bk01-test")
	seedID, err := svc.CreateBackup("manual")
	if err != nil {
		t.Fatalf("create seed: %v", err)
	}
	seedPath, err := svc.GetBackupPath(seedID)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := os.ReadFile(seedPath)
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(seed)
	start := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Second)
	end := start.Add(62 * time.Second)
	reserved := map[string]bool{seedID: true}
	for stamp := start; !stamp.After(end); stamp = stamp.Add(time.Second) {
		id := "nexorious-backup-" + stamp.Format("20060102-150405")
		if reserved[id] {
			continue
		}
		path := filepath.Join(dir, id+".tar.gz")
		if err := os.WriteFile(path, seed, 0o600); err != nil {
			t.Fatal(err)
		}
		reserved[id] = true
	}

	if time.Now().UTC().After(end) {
		t.Fatal("test setup exceeded reserved time window")
	}
	id, err := svc.CreateBackup("pre_restore")
	if err != nil {
		t.Fatalf("new backup must receive a unique ID: %v", err)
	}
	if time.Now().UTC().After(end) {
		t.Fatal("test execution exceeded reserved time window")
	}
	if reserved[id] {
		t.Errorf("BK-01: service reused an occupied legacy ID: %s", id)
	}
	for oldID := range reserved {
		path := filepath.Join(dir, oldID+".tar.gz")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("existing archive %s unavailable: %v", oldID, err)
			continue
		}
		if got := sha256.Sum256(data); got != want {
			t.Errorf("BK-01: existing archive %s changed: before=%x after=%x", oldID, want, got)
		}
	}
	path, err := svc.GetBackupPath(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(fmt.Errorf("new backup missing: %w", err))
	}
}
