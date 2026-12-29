package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	riverpgxv5 "github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/drzero42/nexorious/internal/migrate"
)

type lifecycleFakeRiver struct {
	starts, stops, hardStops int
	startErr, stopErr        error
}

func (f *lifecycleFakeRiver) Start(context.Context) error { f.starts++; return f.startErr }
func (f *lifecycleFakeRiver) Stop(context.Context) error  { f.stops++; return f.stopErr }
func (f *lifecycleFakeRiver) StopAndCancel(context.Context) error {
	f.hardStops++
	return nil
}

func TestRiverLifecycleSerializesStartupPauseResume(t *testing.T) {
	f := &lifecycleFakeRiver{}
	l := &riverLifecycle{client: f, runCtx: context.Background()}
	ready := func() bool { return true }
	prepares := 0
	prepare := func() { prepares++ }

	// Setup restore may precede the initial worker start.
	if err := l.pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	if started, err := l.tryStart(ready, prepare); started || err != nil {
		t.Fatalf("worker startup escaped pause: %v %v", started, err)
	}
	if err := l.resume(false); err != nil {
		t.Fatal(err)
	}
	if started, err := l.tryStart(ready, prepare); !started || err != nil {
		t.Fatalf("startup failed: %v %v", started, err)
	}
	if err := l.pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := l.resume(true); err != nil {
		t.Fatal(err)
	}
	if started, err := l.tryStart(ready, prepare); started || err != nil {
		t.Fatalf("duplicate startup: %v %v", started, err)
	}
	if f.starts != 2 || f.stops != 1 || prepares != 1 || f.hardStops != 0 {
		t.Fatalf("unexpected lifecycle calls: %+v prepares=%d", f, prepares)
	}
	if err := l.shutdown(time.Second, time.Second); err != nil {
		t.Fatal(err)
	}
	if started, err := l.tryStart(ready, prepare); started || err != nil {
		t.Fatal("startup escaped shutdown gate")
	}
}

func TestRiverLifecycleFailedDrainBlocksResume(t *testing.T) {
	f := &lifecycleFakeRiver{}
	l := &riverLifecycle{client: f, runCtx: context.Background()}
	ready := func() bool { return true }
	if _, err := l.tryStart(ready, func() {}); err != nil {
		t.Fatal(err)
	}
	f.stopErr = context.DeadlineExceeded
	if err := l.pause(context.Background()); !errors.Is(err, f.stopErr) {
		t.Fatalf("drain error not propagated: %v", err)
	}
	if err := l.resume(true); err == nil {
		t.Fatal("resume allowed with unresolved drain")
	}
	if started, err := l.tryStart(ready, func() {}); started || err != nil {
		t.Fatal("watcher escaped failed drain")
	}
	if f.starts != 1 || f.hardStops != 0 {
		t.Fatalf("restore forced cancellation or restarted workers: %+v", f)
	}
	if err := l.shutdown(time.Millisecond, time.Second); err != nil || f.hardStops != 1 {
		t.Fatalf("process shutdown did not escalate: err=%v calls=%+v", err, f)
	}
}

func TestRiverLifecycleFailedStartBlocksWatcher(t *testing.T) {
	f := &lifecycleFakeRiver{}
	l := &riverLifecycle{client: f, runCtx: context.Background()}
	ready := func() bool { return true }
	if err := l.pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.startErr = errors.New("simulated start failure")
	if err := l.resume(true); !errors.Is(err, f.startErr) {
		t.Fatalf("start error not propagated: %v", err)
	}
	if started, err := l.tryStart(ready, func() {}); started || err != nil || f.starts != 1 {
		t.Fatalf("watcher retried failed resume: %v %v calls=%+v", started, err, f)
	}
}

type lifecycleJobArgs struct{ Number int }

func (lifecycleJobArgs) Kind() string { return "rk_lifecycle_test" }

type lifecycleJobWorker struct {
	river.WorkerDefaults[lifecycleJobArgs]
	entered chan int
	release chan struct{}
}

func (w *lifecycleJobWorker) Work(ctx context.Context, job *river.Job[lifecycleJobArgs]) error {
	w.entered <- job.Args.Number
	if job.Args.Number == 1 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-w.release:
		}
	}
	return nil
}

func TestRiverLifecycleRealClientRestartsWithOriginalPool(t *testing.T) {
	if testing.Short() {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	const name = "serve_river_lifecycle"
	db := freshDB(t, name)
	if err := runStartupMigrations(ctx, db, migrate.NewMigrator(db), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	dsn := strings.Replace(testDSN, "/nexorious_test?", "/"+name+"?", 1)
	pool, err := openPgxPool(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	worker := &lifecycleJobWorker{entered: make(chan int, 8), release: make(chan struct{})}
	workers := river.NewWorkers()
	river.AddWorker(workers, worker)
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Workers: workers,
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	runningCtx, runningCancel := context.WithCancel(context.Background())
	defer runningCancel()
	l := &riverLifecycle{client: client, runCtx: runningCtx}
	defer func() {
		if err := l.shutdown(5*time.Second, 2*time.Second); err != nil {
			t.Errorf("shutdown real River: %v", err)
		}
	}()
	waitJob := func(want int) {
		t.Helper()
		select {
		case got := <-worker.entered:
			if got != want {
				t.Fatalf("worker executed %d, want %d", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("waiting for job %d: %v", want, ctx.Err())
		}
	}
	if started, err := l.tryStart(func() bool { return true }, func() {}); !started || err != nil {
		t.Fatalf("real startup: %v %v", started, err)
	}
	if _, err := client.Insert(ctx, lifecycleJobArgs{Number: 1}, nil); err != nil {
		t.Fatal(err)
	}
	waitJob(1)
	drained := make(chan error, 1)
	go func() { drained <- l.pause(ctx) }()
	select {
	case err := <-drained:
		close(worker.release)
		t.Fatalf("drain returned with worker still active: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(worker.release)
	select {
	case err := <-drained:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("pool still has acquired connections after real River stop")
	}

	// Simulate restoring/reconnecting: keep the pool/client identities, and
	// discard old PostgreSQL connections before resuming the same client.
	pool.Reset()
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Insert(ctx, lifecycleJobArgs{Number: 2}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-worker.entered:
		t.Fatalf("job executed while paused: %d", got)
	case <-time.After(150 * time.Millisecond):
	}
	if err := l.resume(true); err != nil {
		t.Fatal(err)
	}
	waitJob(2)
	if err := l.pause(ctx); err != nil {
		t.Fatal(err)
	}
	pool.Reset()
	if err := l.resume(true); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Insert(ctx, lifecycleJobArgs{Number: 3}, nil); err != nil {
		t.Fatal(err)
	}
	waitJob(3)
}
