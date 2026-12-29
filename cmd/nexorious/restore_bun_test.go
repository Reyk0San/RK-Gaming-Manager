package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/migrate"
)

func TestRestoreBunReplacesPhysicalConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := freshDB(t, "serve_restore_bun")
	db.SetMaxIdleConns(serveBunIdleConns)
	var before, after int
	if err := db.NewRaw("SELECT pg_backend_pid()").Scan(ctx, &before); err != nil {
		t.Fatal(err)
	}
	if db.Stats().Idle == 0 {
		t.Fatal("expected an idle physical connection before drain")
	}
	if err := drainRestoreBun(db); err != nil {
		t.Fatal(err)
	}
	if stats := db.Stats(); stats.OpenConnections != 0 {
		t.Fatalf("physical connections survived drain: %+v", stats)
	}
	if err := reconnectRestoreBun(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := db.NewRaw("SELECT pg_backend_pid()").Scan(ctx, &after); err != nil {
		t.Fatal(err)
	}
	if before == after || db.Stats().Idle == 0 {
		t.Fatalf("pool not renewed: old PID=%d new PID=%d stats=%+v", before, after, db.Stats())
	}
	t.Logf("same Bun handle; old PostgreSQL PID=%d new PID=%d", before, after)
}

func TestRestoreBunRejectsAcquiredConnectionAndFailedPing(t *testing.T) {
	if testing.Short() {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := freshDB(t, "serve_restore_bun_busy")
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := drainRestoreBun(db); err == nil {
		t.Fatal("drain accepted active transaction")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := drainRestoreBun(db); err != nil {
		t.Fatal(err)
	}
	failedCtx, failedCancel := context.WithCancel(ctx)
	failedCancel()
	if err := reconnectRestoreBun(failedCtx, db); err == nil {
		t.Fatal("reconnect accepted canceled ping")
	}
	if stats := db.Stats(); stats.OpenConnections != 0 || stats.Idle != 0 {
		t.Fatalf("connection retained after failed ping: %+v", stats)
	}
	if err := reconnectRestoreBun(ctx, db); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreBunProbeDoesNotRecoverDuringMaintenance(t *testing.T) {
	if testing.Short() {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db := freshDB(t, "serve_restore_probe")
	mg := migrate.NewMigrator(db)
	mg.SetStateForTest(migrate.AppStateDBUnavailable)
	mg.SetProbeIntervalForTest(10 * time.Millisecond)
	var closed atomic.Bool
	closed.Store(true)
	gate := migrate.NewDBProbeGate(func() bool { return !closed.Load() })
	if err := gate.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	recovered := make(chan struct{}, 1)
	mg.StartDBProbeWithGate(ctx, db, func(context.Context) error {
		mg.SetStateForTest(migrate.AppStateReady)
		recovered <- struct{}{}
		return nil
	}, gate)
	gate.Resume()
	select {
	case <-recovered:
		t.Fatal("database probe recovered while HTTP gate still closed")
	case <-time.After(150 * time.Millisecond):
	}
	if mg.State() != migrate.AppStateDBUnavailable {
		t.Fatalf("unexpected state during maintenance: %s", mg.State())
	}
	closed.Store(false)
	select {
	case <-recovered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := gate.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if mg.State() != migrate.AppStateReady {
		t.Fatalf("probe not recovered: %s", mg.State())
	}
}
