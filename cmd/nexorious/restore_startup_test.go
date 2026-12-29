package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/backup"
)

func startupTestEnv(t *testing.T, dsn, dir string) string {
	t.Helper()
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("DB_ENCRYPTION_KEY", "test-db-encryption-key-32-bytes!!")
	t.Setenv("BACKUP_PATH", dir)
	t.Setenv("STORAGE_PATH", t.TempDir())
	t.Setenv("UPDATE_CHECK_ENABLED", "false")
	t.Setenv("IGDB_CLIENT_ID", "")
	t.Setenv("IGDB_CLIENT_SECRET", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	path := filepath.Join(t.TempDir(), "test.env")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRestoreStartupBlocksNormalCLICommands(t *testing.T) {
	dir := t.TempDir()
	journal := filepath.Join(dir, backup.RestoreJournalFile)
	if err := os.WriteFile(journal, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The guard must fail before any ordinary DB connection or service
	// initialization, even when PostgreSQL would be unreachable.
	envFile := startupTestEnv(t, "postgres://nobody:nope@127.0.0.1:1/none?sslmode=disable", dir)
	for _, args := range [][]string{
		{"serve"},
		{"serve", "--migrate"},
		{"migrate"},
		{"migrate", "status"},
		{"reset-password", "synthetic-user"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			root := newRootCmd()
			root.SetArgs(append([]string{"--config", envFile}, args...))
			root.SetIn(strings.NewReader(""))
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := root.ExecuteContext(ctx); !errors.Is(err, backup.ErrRestoreStartupBlocked) {
				t.Fatalf("command did not fail closed: %v", err)
			}
			if data, err := os.ReadFile(journal); err != nil || string(data) != "{" {
				t.Fatalf("command changed journal: %v", err)
			}
		})
	}
}

func TestRestoreStartupAllowsNormalMigrateWithoutJournal(t *testing.T) {
	if testing.Short() {
		t.Skip("requires isolated PostgreSQL")
	}
	const name = "serve_restore_startup"
	db := freshDB(t, name)
	dsn := strings.Replace(testDSN, "/nexorious_test?", "/"+name+"?", 1)
	dir := t.TempDir()
	envFile := startupTestEnv(t, dsn, dir)
	for _, args := range [][]string{{"migrate"}, {"migrate", "status"}} {
		root := newRootCmd()
		root.SetArgs(append([]string{"--config", envFile}, args...))
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		err := root.ExecuteContext(ctx)
		cancel()
		if err != nil {
			t.Fatalf("normal command %v failed: %v", args, err)
		}
		if len(args) == 2 && (!strings.Contains(out.String(), "pending=0") || !strings.Contains(out.String(), "state=ready")) {
			t.Fatalf("normal status not ready: %s", out.String())
		}
	}
	var users bool
	if err := db.QueryRowContext(context.Background(), "SELECT to_regclass('public.users') IS NOT NULL").Scan(&users); err != nil || !users {
		t.Fatalf("normal migrations not applied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, backup.RestoreJournalFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("normal migration unexpectedly wrote restore journal: %v", err)
	}
}
