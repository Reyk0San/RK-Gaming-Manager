package backup

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// bk01Stage creates a synthetic, internally consistent archive source.
// Each caller has its own staging directory, even when IDs collide.
func bk01Stage(t *testing.T, id, body string) string {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, id)
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	sql := []byte(body)
	manifest := Manifest{
		Version:           ManifestVersion,
		CreatedAt:         time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
		AppVersion:        "bk01-test",
		MigrationVersion:  "20261029000003",
		BackupType:        "manual",
		DatabaseFile:      "database.sql",
		DatabaseSizeBytes: int64(len(sql)),
		DatabaseChecksum:  fmt.Sprintf("sha256:%x", sha256.Sum256(sql)),
		CoverArtChecksum:  fmt.Sprintf("sha256:%x", sha256.Sum256(nil)),
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"database.sql": sql, "manifest.json": data} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return base
}

func bk01ArchiveHash(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

func TestBK01PublicationPreservesExistingArchive(t *testing.T) {
	const id = "nexorious-backup-20261226-120000"
	final := filepath.Join(t.TempDir(), id+".tar.gz")
	first := bk01Stage(t, id, "SELECT 1;\n")
	second := bk01Stage(t, id, "SELECT 2;\n")

	if err := createTarGz(final, first, id); err != nil {
		t.Fatalf("initial publication: %v", err)
	}
	before := bk01ArchiveHash(t, final)
	err := createTarGz(final, second, id)
	after := bk01ArchiveHash(t, final)
	t.Logf("existing archive SHA-256 before=%x after=%x", before, after)
	if after != before {
		t.Error("BK-01: an existing published archive was overwritten")
	}
	if err == nil {
		t.Error("BK-01: publication to an existing path incorrectly succeeded")
	}
}

func TestBK01FailedPublicationLeavesNoFinalArchive(t *testing.T) {
	const id = "nexorious-backup-20261226-120000"
	final := filepath.Join(t.TempDir(), id+".tar.gz")
	base := bk01Stage(t, id, "SELECT 1;\n")

	// Deterministic failure at the first archive write, before a valid archive exists.
	if err := os.Remove(filepath.Join(base, id, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if err := createTarGz(final, base, id); err == nil {
		t.Fatal("expected archive creation to fail without a manifest")
	}
	if _, err := os.Stat(final); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("BK-01: final path visible after failed publication: stat error=%v", err)
	}
}

func TestBK01ConcurrentPublicationOnlyOneWinner(t *testing.T) {
	const id = "nexorious-backup-20261226-120000"
	const writers = 4
	final := filepath.Join(t.TempDir(), id+".tar.gz")

	type result struct {
		index int
		err   error
	}
	stages := make([]string, writers)
	bodies := make([]string, writers)
	for i := range stages {
		bodies[i] = fmt.Sprintf("SELECT %d;\n", i+1)
		stages[i] = bk01Stage(t, id, bodies[i])
	}
	start := make(chan struct{})
	done := make(chan result, writers)
	for i, base := range stages {
		go func(i int, base string) {
			<-start
			done <- result{i, createTarGz(final, base, id)}
		}(i, base)
	}
	close(start)

	winners := 0
	winner := -1
	for range writers {
		r := <-done
		if r.err == nil {
			winners++
			winner = r.index
		}
	}
	t.Logf("successful publications=%d/%d", winners, writers)
	if winners != 1 {
		t.Fatalf("BK-01: expected one exclusive publisher; got %d", winners)
	}
	out := t.TempDir()
	if err := ExtractTarGz(final, out); err != nil {
		t.Fatalf("published archive not extractable: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(out, id, "database.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != bodies[winner] {
		t.Errorf("published archive does not contain the winning payload")
	}
}
