package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/drzero42/nexorious/internal/backup"
	"github.com/drzero42/nexorious/internal/migrate"
)

func TestRestoreStartupFinalizesRealInterruptedArchives(t *testing.T) {
	if testing.Short() {
		t.Skip("requires isolated PostgreSQL")
	}
	backup.CheckTools()
	if !backup.PgDumpAvailable() || !backup.PsqlAvailable() {
		t.Fatal("qualification requires PostgreSQL tools")
	}
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprintf("committed_%t", committed), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			name := fmt.Sprintf("serve_startup_recovery_%t", committed)
			db := freshDB(t, name)
			if err := runStartupMigrations(ctx, db, migrate.NewMigrator(db), 10*time.Second); err != nil {
				t.Fatal(err)
			}
			dsn := strings.Replace(testDSN, "/nexorious_test?", "/"+name+"?", 1)
			dir, storage := t.TempDir(), t.TempDir()
			svc := backup.NewService(db, dsn, dir, storage, "test")
			exec := func(query string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			exec("INSERT INTO public.users (id, username, password_hash) VALUES ('recovery-user', 'archived-user', 'synthetic-hash')")
			exec("INSERT INTO public.user_sessions (id, user_id, session_id_hash, expires_at) VALUES ('old-session', 'recovery-user', 'synthetic-session-hash', now() + interval '1 day')")
			exec("INSERT INTO public.api_keys (id, user_id, name, key_hash) VALUES ('old-key', 'recovery-user', 'synthetic', 'synthetic-api-key-hash')")
			cover := filepath.Join(storage, "cover_art", "sample.jpg")
			if err := os.MkdirAll(filepath.Dir(cover), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cover, []byte("archived-cover"), 0o600); err != nil {
				t.Fatal(err)
			}
			id, err := svc.CreateBackup("manual")
			if err != nil {
				t.Fatal(err)
			}
			exec("UPDATE public.users SET username='live-user'")
			if err := os.WriteFile(cover, []byte("live-cover"), 0o600); err != nil {
				t.Fatal(err)
			}
			interruption := errors.New("simulated interruption")
			opts := backup.RestoreOpts{
				SetMaintenance: func(bool) {},
				ShutdownPool:   func() {},
				StopScheduler:  func() {},
				CloseDB: func() error {
					if !committed {
						return interruption
					}
					return drainRestoreBun(db)
				},
				ReconnectDB: func() (*bun.DB, error) {
					return db, reconnectRestoreBun(ctx, db)
				},
				RebuildServices: func(*bun.DB) error { return interruption },
				ReinitMigrator:  func(*bun.DB) error { return nil },
				SetAppState:     func(string) {},
				MaxMigration:    migrate.LatestMigration(),
				MinMigration:    migrate.MinRestorableMigration,
			}
			if err := svc.RestoreBackup(id, opts); !errors.Is(err, interruption) {
				t.Fatalf("expected interruption, got %v", err)
			}
			j, err := backup.ReadRestoreJournal(dir)
			wantPhase := backup.RestorePhasePrepared
			if committed {
				wantPhase = backup.RestorePhaseCommitted
			}
			if err != nil || j == nil || j.Phase != wantPhase {
				t.Fatalf("interrupted journal=%+v err=%v want=%s", j, err, wantPhase)
			}
			// A marker added after the archive (or after commit) detects SQL replay.
			exec("CREATE TABLE public.rk_startup_live_marker (id int)")
			if committed {
				// Simulate loss of the live cover publication before restart.
				if err := os.Remove(cover); err != nil {
					t.Fatal(err)
				}
				// A new active credential is forbidden even with a valid commit
				// witness; the actual readiness path must refuse service.
				exec("INSERT INTO public.user_sessions (id, user_id, session_id_hash, expires_at) VALUES ('unexpected', 'recovery-user', 'unexpected-hash', now() + interval '1 day')")
			}
			envFile := startupTestEnv(t, dsn, dir)
			t.Setenv("STORAGE_PATH", storage)
			runMigrateCommand := func() error {
				root := newRootCmd()
				root.SetArgs([]string{"--config", envFile, "migrate"})
				return root.ExecuteContext(ctx)
			}
			if committed {
				if err := runMigrateCommand(); !errors.Is(err, backup.ErrRestoreStartupBlocked) || !strings.Contains(err.Error(), "restored authentication state unsafe") {
					t.Fatalf("unsafe restored credentials admitted recovery: %v", err)
				}
				pending, err := backup.ReadRestoreJournal(dir)
				if err != nil || pending == nil || pending.Phase != backup.RestorePhaseDataRecovered {
					t.Fatalf("failed readiness did not preserve recovery phase: %+v %v", pending, err)
				}
				// Remove only the synthetic fault from this isolated qualification DB.
				exec("DELETE FROM public.user_sessions WHERE id='unexpected'")
			}
			if err := runMigrateCommand(); err != nil {
				t.Fatal(err)
			}
			terminal := backup.RestorePhaseAbortedCompleted
			username, image := "live-user", "live-cover"
			wantSessions, wantKeys := 1, 1
			if committed {
				terminal = backup.RestorePhaseCompleted
				username, image = "archived-user", "archived-cover"
				wantSessions, wantKeys = 0, 0
			}
			finished, err := backup.ReadRestoreJournal(dir)
			if err != nil || finished == nil || finished.Phase != terminal {
				t.Fatalf("terminal journal=%+v err=%v want=%s", finished, err, terminal)
			}
			var gotUser string
			var sessions, keys int
			var marker bool
			if err := db.QueryRowContext(ctx, `
SELECT (SELECT username FROM public.users WHERE id='recovery-user'),
       (SELECT count(*) FROM public.user_sessions),
       (SELECT count(*) FROM public.api_keys WHERE revoked_at IS NULL),
       to_regclass('public.rk_startup_live_marker') IS NOT NULL
`).Scan(&gotUser, &sessions, &keys, &marker); err != nil || gotUser != username || sessions != wantSessions || keys != wantKeys || !marker {
				t.Fatalf("unexpected recovered state: user=%s sessions=%d keys=%d marker=%v err=%v", gotUser, sessions, keys, marker, err)
			}
			if got, err := os.ReadFile(cover); err != nil || string(got) != image {
				t.Fatalf("unexpected recovered cover: %v", err)
			}
			if present, err := backup.ReadRestoreProof(ctx, db, j.Proof); err != nil || present != committed {
				t.Fatalf("commit proof=%v expected=%v err=%v", present, committed, err)
			}
			if err := runMigrateCommand(); err != nil {
				t.Fatalf("restart after terminal journal failed: %v", err)
			}
			t.Logf("recovery completed: phase=%s sessions=%d active_keys=%d", terminal, sessions, keys)
		})
	}
}

func TestRestoreStartupRecoveryRejectsLiveInstance(t *testing.T) {
	dir := t.TempDir()
	svc := backup.NewService(nil, "", dir, t.TempDir(), "test")
	release, err := svc.AcquireApplicationLifecycleLease()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// The lifetime lease must not impede normal backup operations.
	op, err := svc.AcquireStartupRestoreGuard(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	op()
	envFile := startupTestEnv(t, "postgres://nobody:nope@127.0.0.1:1/none?sslmode=disable", dir)
	for _, args := range [][]string{{"serve"}, {"migrate"}} {
		root := newRootCmd()
		root.SetArgs(append([]string{"--config", envFile}, args...))
		if err := root.Execute(); !errors.Is(err, backup.ErrRestoreStartupBlocked) || !errors.Is(err, backup.ErrOperationInProgress) {
			t.Fatalf("live instance not excluded for %v: %v", args, err)
		}
	}
	release()
	next, err := svc.AcquireApplicationLifecycleLease()
	if err != nil {
		t.Fatalf("lifecycle lease not released: %v", err)
	}
	next()
}
