package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBK01PublicationRejectsChecksumMismatch(t *testing.T) {
	const id = "nexorious-backup-20261226-120000"
	finalDir := t.TempDir()
	final := filepath.Join(finalDir, id+".tar.gz")
	base := bk01Stage(t, id, "SELECT 1;\n")
	if err := os.WriteFile(filepath.Join(base, id, "database.sql"), []byte("SELECT 2;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := createTarGz(final, base, id); err == nil {
		t.Fatal("expected checksum mismatch")
	}
	entries, err := os.ReadDir(finalDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed publication left %d entries", len(entries))
	}
}

func TestBK01UploadPublishesVerifiedCopy(t *testing.T) {
	const id = "nexorious-backup-20261226-120000"
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, id+".tar.gz")
	if err := createTarGz(src, bk01Stage(t, id, "SELECT 1;\n"), id); err != nil {
		t.Fatal(err)
	}
	destDir := t.TempDir()
	dest := filepath.Join(destDir, id+".tar.gz")
	svc := NewService(nil, "", destDir, t.TempDir(), "bk01")
	before := bk01ArchiveHash(t, src)
	if err := svc.publishUploadedArchive(src, dest, RestoreOpts{}); err != nil {
		t.Fatal(err)
	}
	if bk01ArchiveHash(t, dest) != before || bk01ArchiveHash(t, src) != before {
		t.Fatal("upload source or published archive changed")
	}

	other := filepath.Join(t.TempDir(), id+".tar.gz")
	if err := createTarGz(other, bk01Stage(t, id, "SELECT 2;\n"), id); err != nil {
		t.Fatal(err)
	}
	otherBefore := bk01ArchiveHash(t, other)
	if err := svc.publishUploadedArchive(other, dest, RestoreOpts{}); !errors.Is(err, errArchiveNameCollision) {
		t.Fatalf("expected exclusive publication conflict, got %v", err)
	}
	if bk01ArchiveHash(t, dest) != before || bk01ArchiveHash(t, other) != otherBefore {
		t.Fatal("collision modified archive or upload source")
	}
	entries, err := os.ReadDir(destDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected staged files: %v, %v", entries, err)
	}
}

func TestBK01UploadRejectsInvalidArchive(t *testing.T) {
	src := filepath.Join(t.TempDir(), "upload.tar.gz")
	if err := os.WriteFile(src, []byte("not an archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := bk01ArchiveHash(t, src)
	destDir := t.TempDir()
	dest := filepath.Join(destDir, "nexorious-backup-test.tar.gz")
	svc := NewService(nil, "", destDir, t.TempDir(), "bk01")
	if err := svc.publishUploadedArchive(src, dest, RestoreOpts{}); err == nil {
		t.Fatal("expected invalid archive rejection")
	}
	entries, err := os.ReadDir(destDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("invalid upload left files: %v, %v", entries, err)
	}
	if bk01ArchiveHash(t, src) != before {
		t.Fatal("invalid source modified")
	}
}
