package backup_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/uptrace/bun"

	"github.com/drzero42/nexorious/internal/backup"
)

func bk02WorkerOpts(t *testing.T, f bk02SQLFixture) backup.RestoreOpts {
	t.Helper()
	return backup.RestoreOpts{
		MaxMigration:   bk02Migration,
		SetMaintenance: func(bool) {},
		SetAppState:    func(string) {},
		ShutdownPool:   func() {},
		StopScheduler:  func() {},
		CloseDB:        func() error { return f.db.Close() },
		ReconnectDB: func() (*bun.DB, error) {
			db := bk02OpenDB(f.dsn)
			t.Cleanup(func() { _ = db.Close() })
			return db, db.PingContext(context.Background())
		},
		RebuildServices: func(*bun.DB) error { return nil },
		ReinitMigrator:  func(*bun.DB) error { return nil },
	}
}

func TestBK02WorkerDrainStopsBeforePreRestore(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	opts := bk02WorkerOpts(t, f)
	sentinel := errors.New("active worker")
	opts.QuiesceWorkers = func() error { return sentinel }
	opts.ResumeWorkers = func() error { t.Error("unsafe resume"); return nil }
	opts.CloseDB = func() error { t.Error("unsafe DB close"); return nil }
	maintenance := false
	opts.SetMaintenance = func(v bool) { maintenance = v }
	err := f.svc.RestoreBackup(bk02SQLArchiveID, opts)
	if !errors.Is(err, sentinel) || !maintenance {
		t.Fatalf("worker failure not gated: %v maintenance=%v", err, maintenance)
	}
	archives, err := f.svc.ListBackups()
	if err != nil || len(archives) != 1 {
		t.Fatalf("pre_restore created before drain: %v count=%d", err, len(archives))
	}
	j, err := backup.ReadRestoreJournal(f.svc.BackupPath())
	if err != nil || j != nil {
		t.Fatalf("unexpected journal before drain: %v %v", j, err)
	}
	bk02AssertOldState(t, f)
}

func TestBK02WorkerResumeAfterPreRestoreFailure(t *testing.T) {
	for _, resumeFails := range []bool{false, true} {
		name := "resume_ok"
		if resumeFails {
			name = "resume_error"
		}
		t.Run(name, func(t *testing.T) {
			f := bk02NewSQLFixture(t, bk02ValidSQL)
			opts := bk02WorkerOpts(t, f)
			oldPath := os.Getenv("PATH")
			maintenance := false
			opts.SetMaintenance = func(v bool) { maintenance = v }
			opts.QuiesceWorkers = func() error {
				t.Setenv("PATH", t.TempDir())
				return nil
			}
			resumes := 0
			sentinel := errors.New("resume failed")
			opts.ResumeWorkers = func() error {
				resumes++
				t.Setenv("PATH", oldPath)
				if resumeFails {
					return sentinel
				}
				return nil
			}
			opts.CloseDB = func() error { t.Error("DB closed after pre_restore failure"); return nil }
			err := f.svc.RestoreBackup(bk02SQLArchiveID, opts)
			if err == nil || resumes != 1 || maintenance != resumeFails || errors.Is(err, sentinel) != resumeFails {
				t.Fatalf("incorrect pre_restore recovery: %v resumes=%d maintenance=%v", err, resumes, maintenance)
			}
			bk02AssertOldState(t, f)
		})
	}
}

func TestBK02WorkerResumeAfterMigrationsAndCommit(t *testing.T) {
	for _, resumeFails := range []bool{false, true} {
		name := "resume_ok"
		if resumeFails {
			name = "resume_error"
		}
		t.Run(name, func(t *testing.T) {
			f := bk02NewSQLFixture(t, bk02ValidSQL)
			opts := bk02WorkerOpts(t, f)
			maintenance := false
			migrated := false
			opts.SetMaintenance = func(v bool) { maintenance = v }
			opts.QuiesceWorkers = func() error {
				archives, err := f.svc.ListBackups()
				if err != nil || len(archives) != 1 || !maintenance {
					t.Fatalf("worker stop ordering failed: %v archives=%d", err, len(archives))
				}
				return nil
			}
			opts.ReinitMigrator = func(*bun.DB) error { migrated = true; return nil }
			sentinel := errors.New("resume failed after commit")
			opts.ResumeWorkers = func() error {
				j := bk02Journal(t, f, backup.RestorePhaseCommitted)
				if !migrated || !maintenance || j.Setup {
					t.Fatal("worker resume before migration or commit")
				}
				if resumeFails {
					return sentinel
				}
				return nil
			}
			err := f.svc.RestoreBackup(bk02SQLArchiveID, opts)
			if errors.Is(err, sentinel) != resumeFails || (err != nil) != resumeFails || maintenance != resumeFails {
				t.Fatalf("resume result: %v maintenance=%v", err, maintenance)
			}
			if resumeFails {
				bk02Journal(t, f, backup.RestorePhaseCommitted)
				if err := f.svc.ApplyRetention("count", 0); !errors.Is(err, backup.ErrOperationInProgress) {
					t.Fatal("failed worker resume reopened archive mutation")
				}
			} else {
				bk02Journal(t, f, backup.RestorePhaseCompleted)
			}
		})
	}
}
