package backup_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/backup"
)

func bk02ProofSQL(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "database.sql")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func bk02NewProof(t *testing.T, f bk02SQLFixture) backup.RestoreProof {
	t.Helper()
	p, err := backup.NewRestoreProof(fmt.Sprintf("%x", sha256.Sum256(bk02ReadFile(t, f.path))))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func bk02ReadProof(t *testing.T, f bk02SQLFixture, p backup.RestoreProof, want bool) {
	t.Helper()
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := backup.ReadRestoreProof(ctx, db, p)
	if err != nil || got != want {
		t.Fatalf("restore proof present=%v, expected=%v, err=%v", got, want, err)
	}
}

func TestBK02RestoreProofCommitAndDumpExclusion(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	conn, err := backup.ParseDatabaseURL(f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	proof := bk02NewProof(t, f)
	bk02ReadProof(t, f, proof, false)
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, bk02ValidSQL), proof); err != nil {
		t.Fatal(err)
	}
	bk02ReadProof(t, f, proof, true)
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM bk02_imported").Scan(&count); err != nil || count != 2 {
		t.Fatalf("proof without matching committed data: count=%d err=%v", count, err)
	}

	mismatch := proof
	mismatch.ArchiveSHA256 = strings.Repeat("0", 64)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if present, err := backup.ReadRestoreProof(ctx, db, mismatch); err == nil || present {
		t.Fatalf("mismatched digest accepted: present=%v err=%v", present, err)
	}
	dump := filepath.Join(t.TempDir(), "database.sql")
	if err := backup.RunPgDump(conn, dump); err != nil {
		t.Fatal(err)
	}
	data := string(bk02ReadFile(t, dump))
	if strings.Contains(data, "_rk_restore_control") || strings.Contains(data, proof.OperationID) {
		t.Fatal("operational proof leaked into backup")
	}
	if !strings.Contains(data, "bk02_imported") {
		t.Fatal("business schema missing from dump")
	}
}

func TestBK02RestoreProofRollbackPreservesPriorProof(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	conn, err := backup.ParseDatabaseURL(f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	first := bk02NewProof(t, f)
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, bk02ValidSQL), first); err != nil {
		t.Fatal(err)
	}
	second := bk02NewProof(t, f)
	if second.OperationID == first.OperationID {
		t.Fatal("duplicate randomly generated restore identity")
	}
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, bk02FailedSQL), second); err == nil {
		t.Fatal("expected SQL failure")
	}
	bk02ReadProof(t, f, first, true)
	bk02ReadProof(t, f, second, false)

	// A repeated operation ID must cause the entire attempted mutation to
	// roll back rather than replacing the original commit evidence.
	replacement := "CREATE TABLE bk02_replacement (value text); INSERT INTO bk02_replacement VALUES ('replace');"
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, replacement), first); err == nil {
		t.Fatal("duplicate operation identity incorrectly committed")
	}
	bk02ReadProof(t, f, first, true)
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM bk02_imported").Scan(&count); err != nil || count != 2 {
		t.Fatalf("previous committed data lost: count=%d err=%v", count, err)
	}
	var replacementExists bool
	if err := db.QueryRowContext(context.Background(), "SELECT to_regclass('public.bk02_replacement') IS NOT NULL").Scan(&replacementExists); err != nil || replacementExists {
		t.Fatalf("partial replacement: exists=%v err=%v", replacementExists, err)
	}
}

func TestBK02RestoreProofRejectsInvalidIdentity(t *testing.T) {
	if _, err := backup.NewRestoreProof("not-a-sha256"); err == nil {
		t.Fatal("invalid digest accepted")
	}
	// Must be rejected before attempting to execute psql.
	p := backup.RestoreProof{OperationID: "invalid", ArchiveSHA256: strings.Repeat("a", 64)}
	if err := backup.RunPsqlRestoreWithProof(backup.DBConnParams{}, "unused", p); err == nil {
		t.Fatal("invalid operation identity accepted")
	}
}
