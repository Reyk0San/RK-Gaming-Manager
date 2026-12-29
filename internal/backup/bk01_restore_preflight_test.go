package backup

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uptrace/bun"
)

const preflightID = "nexorious-backup-20261226-120000"

func preflightArchive(t *testing.T, destDir string, mutate func(*Manifest), extra func(string)) string {
	t.Helper()
	base := bk01Stage(t, preflightID, "SELECT 1;\n")
	dir := filepath.Join(base, preflightID)
	if mutate != nil {
		path := filepath.Join(dir, "manifest.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var manifest Manifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			t.Fatal(err)
		}
		mutate(&manifest)
		data, err = json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if extra != nil {
		extra(dir)
	}
	path := filepath.Join(destDir, preflightID+".tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately bypass publication validation for negative fixtures.
	if err := writeTarGz(f, base, preflightID); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBK01RestorePreflightRejectsInvalidArchives(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Manifest)
		extra  func(string)
		want   string
	}{
		{name: "sql size", mutate: func(m *Manifest) { m.DatabaseSizeBytes++ }, want: "size mismatch"},
		{name: "sql checksum", extra: func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "database.sql"), []byte("SELECT 2;\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: "checksum mismatch"},
		{name: "cover count", mutate: func(m *Manifest) { m.CoverArtCount++ }, want: "count or size mismatch"},
		{name: "cover checksum", extra: func(dir string) {
			if err := os.Mkdir(filepath.Join(dir, "cover_art"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "cover_art", "cover.jpg"), []byte("modified"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: "cover_art checksum mismatch"},
		{name: "missing sql", extra: func(dir string) {
			if err := os.Remove(filepath.Join(dir, "database.sql")); err != nil {
				t.Fatal(err)
			}
		}, want: "hash extracted database"},
		{name: "old migration", mutate: func(m *Manifest) { m.MigrationVersion = "20260601000001" }, want: "predates v0.17.1"},
		{name: "future version", mutate: func(m *Manifest) { m.Version = 999 }, want: "unknown manifest version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := preflightArchive(t, dir, tc.mutate, tc.extra)
			before := bk01ArchiveHash(t, path)
			svc := NewService(nil, "postgres://u:p@localhost:5432/db", dir, t.TempDir(), "test")
			opts := RestoreOpts{
				SkipPreRestore: true,
				MaxMigration:   "20261029000003",
				MinMigration:   "20260612000001",
				SetMaintenance: func(bool) { t.Fatal("invalid archive entered maintenance") },
			}
			err := svc.RestoreBackup(preflightID, opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if bk01ArchiveHash(t, path) != before {
				t.Fatal("selected archive changed")
			}
		})
	}
}

func TestBK01RestorePreflightRejectsTruncatedGzip(t *testing.T) {
	dir := t.TempDir()
	path := preflightArchive(t, dir, nil, nil)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"missing footer", data[:len(data)-8]},
		{"corrupt footer", append(append([]byte(nil), data[:len(data)-8]...), make([]byte, 8)...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.body, 0o600); err != nil {
				t.Fatal(err)
			}
			svc := NewService(nil, "postgres://u:p@localhost:5432/db", dir, t.TempDir(), "test")
			if err := svc.RestoreBackup(preflightID, RestoreOpts{SetMaintenance: func(bool) {
				t.Fatal("invalid gzip entered maintenance")
			}}); err == nil {
				t.Fatal("invalid gzip was accepted")
			}
		})
	}
}

func TestBK01RestorePreflightRejectsDuplicateEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "duplicate.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for i := 0; i < 2; i++ {
		if err := tw.WriteHeader(&tar.Header{Name: "backup/database.sql", Mode: 0o600, Size: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ExtractTarGz(path, t.TempDir()); !errors.Is(err, os.ErrExist) {
		t.Fatalf("duplicate entry should fail, got %v", err)
	}
}

func TestBK01RequiredPreRestoreStopsBeforeClose(t *testing.T) {
	for _, available := range []bool{false, true} {
		name := "pg_dump unavailable"
		if available {
			name = "pg_dump disappears after check"
		}
		t.Run(name, func(t *testing.T) {
			// No command can run; simulate both a negative availability check
			// and a pg_dump execution failure without touching any database.
			t.Setenv("PATH", t.TempDir())
			previous := pgDumpAvailable
			pgDumpAvailable = available
			t.Cleanup(func() { pgDumpAvailable = previous })
			dir := t.TempDir()
			path := preflightArchive(t, dir, nil, nil)
			before := bk01ArchiveHash(t, path)
			svc := NewService(nil, "postgres://u:p@localhost:5432/db", dir, t.TempDir(), "test")
			var transitions []bool
			opts := RestoreOpts{
				SetMaintenance: func(active bool) { transitions = append(transitions, active) },
				ShutdownPool:   func() { t.Fatal("pool stopped without pre_restore") },
				StopScheduler:  func() { t.Fatal("scheduler stopped without pre_restore") },
				CloseDB:        func() error { t.Fatal("DB closed without pre_restore"); return nil },
				ReconnectDB:    func() (*bun.DB, error) { t.Fatal("DB reconnected without pre_restore"); return nil, nil },
			}
			err := svc.RestoreBackup(preflightID, opts)
			if err == nil || !strings.Contains(err.Error(), "pre_restore") {
				t.Fatalf("expected required pre_restore failure, got %v", err)
			}
			if available {
				if len(transitions) != 2 || !transitions[0] || transitions[1] {
					t.Fatalf("maintenance not released: %v", transitions)
				}
			} else if len(transitions) != 0 {
				t.Fatalf("entered maintenance without pg_dump: %v", transitions)
			}
			if bk01ArchiveHash(t, path) != before {
				t.Fatal("source archive changed")
			}
			lease, err := svc.acquireOperation()
			if err != nil {
				t.Fatalf("lease retained after preflight failure: %v", err)
			}
			lease()
		})
	}
}

func TestBK01RestorePreflightAcceptsLegacyManifest(t *testing.T) {
	dir := t.TempDir()
	path := preflightArchive(t, dir, func(m *Manifest) {
		m.AppVersion = "0.17.1"
		m.MigrationVersion = "20260612000001"
	}, nil)
	svc := NewService(nil, "", dir, t.TempDir(), "test")
	if _, err := svc.ValidateArchive(path, true, "20261029000003", "20260612000001"); err != nil {
		t.Fatalf("legacy manifest version 1 rejected: %v", err)
	}
}
