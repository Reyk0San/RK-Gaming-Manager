package backup_test

import (
	"context"
	"strings"
	"testing"

	"github.com/drzero42/nexorious/internal/backup"
)

const bk02AuthSQL = `
CREATE TABLE public.user_sessions (id text PRIMARY KEY);
INSERT INTO public.user_sessions VALUES ('archive-session');
CREATE TABLE public.api_keys (id text PRIMARY KEY, revoked_at timestamptz);
INSERT INTO public.api_keys VALUES ('archive-active', NULL), ('archive-revoked', '2020-01-01 00:00:00+00');
CREATE TABLE public.bk02_imported (value text);
INSERT INTO public.bk02_imported VALUES ('restored-data');
`

func TestBK02RestoreAuthCommittedWithProof(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	conn, err := backup.ParseDatabaseURL(f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	proof := bk02NewProof(t, f)
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, bk02AuthSQL), proof); err != nil {
		t.Fatal(err)
	}
	bk02ReadProof(t, f, proof, true)
	ctx := context.Background()
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	if err := backup.VerifyRestoredAuth(ctx, db); err != nil {
		t.Fatal(err)
	}
	var total, oldRevocations int
	if err := db.QueryRowContext(ctx, `
SELECT count(*), count(*) FILTER (WHERE id='archive-revoked' AND revoked_at='2020-01-01 00:00:00+00')
FROM public.api_keys`).Scan(&total, &oldRevocations); err != nil || total != 2 || oldRevocations != 1 {
		t.Fatalf("API key history not preserved: total=%d previous=%d err=%v", total, oldRevocations, err)
	}
	var value string
	if err := db.QueryRowContext(ctx, "SELECT value FROM public.bk02_imported").Scan(&value); err != nil || value != "restored-data" {
		t.Fatalf("restored non-auth data changed: %q err=%v", value, err)
	}
}

func TestBK02RestoreAuthRevocationFailureRollsBackAll(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	ctx := context.Background()
	for _, query := range []string{
		"CREATE TABLE public.user_sessions (id text PRIMARY KEY)",
		"INSERT INTO public.user_sessions VALUES ('live-session')",
		"CREATE TABLE public.api_keys (id text PRIMARY KEY, revoked_at timestamptz)",
		"INSERT INTO public.api_keys VALUES ('live-key', NULL)",
	} {
		if _, err := f.db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := backup.ParseDatabaseURL(f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	// The dump loads successfully, but revoking its active key fails. This
	// happens after deleting the restored session and must roll back both.
	badSQL := bk02AuthSQL + "ALTER TABLE public.api_keys ADD CONSTRAINT reject_revoke CHECK (id <> 'archive-active' OR revoked_at IS NULL);"
	proof := bk02NewProof(t, f)
	if err := backup.RunPsqlRestoreWithProof(conn, bk02ProofSQL(t, badSQL), proof); err == nil || !strings.Contains(err.Error(), "reject_revoke") {
		t.Fatalf("expected revocation constraint failure, got %v", err)
	}
	bk02ReadProof(t, f, proof, false)
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	var session, key, marker string
	if err := db.QueryRowContext(ctx, "SELECT id FROM public.user_sessions").Scan(&session); err != nil || session != "live-session" {
		t.Fatalf("original session not preserved: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT id FROM public.api_keys WHERE revoked_at IS NULL").Scan(&key); err != nil || key != "live-key" {
		t.Fatalf("original active key not preserved: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT value FROM public.bk02_original").Scan(&marker); err != nil || marker != "preserve-me" {
		t.Fatalf("original business data not preserved: %v", err)
	}
}

func TestBK02RestoreAuthStrictReadinessAndPlainRestore(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	ctx := context.Background()
	if err := backup.VerifyRestoredAuth(ctx, f.db); err == nil {
		t.Fatal("missing auth tables considered safe")
	}
	conn, err := backup.ParseDatabaseURL(f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := backup.RunPsqlRestore(conn, bk02ProofSQL(t, bk02AuthSQL)); err != nil {
		t.Fatal(err)
	}
	db := bk02OpenDB(f.dsn)
	defer func() { _ = db.Close() }()
	if err := backup.VerifyRestoredAuth(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO public.user_sessions VALUES ('unexpected-session')"); err != nil {
		t.Fatal(err)
	}
	if err := backup.VerifyRestoredAuth(ctx, db); err == nil {
		t.Fatal("restored session considered safe")
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM public.user_sessions"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO public.api_keys VALUES ('unexpected-active', NULL)"); err != nil {
		t.Fatal(err)
	}
	if err := backup.VerifyRestoredAuth(ctx, db); err == nil {
		t.Fatal("active API key considered safe")
	}
}
