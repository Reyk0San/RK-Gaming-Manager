package backup_test

import (
	"errors"
	"testing"

	"github.com/drzero42/nexorious/internal/backup"
)

func TestBK02RestoreDrainFailureStopsBeforePreRestore(t *testing.T) {
	f := bk02NewSQLFixture(t, bk02ValidSQL)
	before, err := f.svc.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("simulated drain timeout")
	calls := 0
	opts := backup.RestoreOpts{
		MaxMigration: bk02Migration,
		BeginMaintenance: func() error {
			calls++
			return sentinel
		},
		SetMaintenance: func(bool) { t.Error("restore continued past failed drain") },
		ShutdownPool:   func() { t.Error("pool shutdown before successful drain") },
		StopScheduler:  func() { t.Error("scheduler shutdown before successful drain") },
		CloseDB: func() error {
			t.Error("DB close before successful drain")
			return nil
		},
	}
	err = f.svc.RestoreBackup(bk02SQLArchiveID, opts)
	if !errors.Is(err, backup.ErrRestoreDrain) || !errors.Is(err, sentinel) || calls != 1 {
		t.Fatalf("drain error not propagated: calls=%d err=%v", calls, err)
	}
	after, err := f.svc.ListBackups()
	if err != nil || len(before) != len(after) {
		t.Fatalf("pre_restore created before drain: before=%d after=%d err=%v", len(before), len(after), err)
	}
	j, err := backup.ReadRestoreJournal(f.svc.BackupPath())
	if err != nil || j != nil {
		t.Fatalf("restore journal created before successful drain: %+v %v", j, err)
	}
	bk02AssertOldState(t, f)
}
