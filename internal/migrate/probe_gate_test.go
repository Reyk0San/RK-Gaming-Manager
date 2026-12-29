package migrate

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestDBProbeGateWaitsForEntireTick(t *testing.T) {
	gate := NewDBProbeGate(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	go func() {
		defer close(finished)
		gate.TryRun(func() {
			close(entered)
			<-release
		})
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	drained := make(chan error, 1)
	go func() { drained <- gate.Pause(ctx) }()
	// Observe admission closing rather than relying on a goroutine sleep.
	for {
		gate.mu.Lock()
		paused := gate.paused
		gate.mu.Unlock()
		if paused {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case err := <-drained:
		t.Fatalf("drain returned before active tick completed: %v", err)
	default:
	}
	if gate.TryRun(func() { t.Error("a second probe escaped pause") }) {
		t.Fatal("admitted probe during drain")
	}
	close(release)
	select {
	case err := <-drained:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	<-finished
	if gate.TryRun(func() { t.Error("probe escaped completed pause") }) {
		t.Fatal("admitted probe while paused")
	}
	gate.Resume()
	if !gate.TryRun(func() {}) {
		t.Fatal("probe did not resume")
	}
}

func TestDBProbeGateTimeoutStaysClosed(t *testing.T) {
	gate := NewDBProbeGate(nil)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		gate.TryRun(func() {
			close(entered)
			<-release
		})
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-finished
	}()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := gate.Pause(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected drain cancellation, got %v", err)
	}
	close(release)
	<-finished
	if gate.TryRun(func() { t.Error("probe escaped failed drain") }) {
		t.Fatal("gate admitted work after failed drain")
	}
}

func TestDBProbeGateExternalMaintenanceBlocksAfterResume(t *testing.T) {
	var maintenance atomic.Bool
	gate := NewDBProbeGate(func() bool { return !maintenance.Load() })
	if !gate.TryRun(func() {}) {
		t.Fatal("initial probe blocked")
	}
	maintenance.Store(true)
	if gate.TryRun(func() { t.Error("probe escaped HTTP maintenance") }) {
		t.Fatal("external admission ignored")
	}
	if err := gate.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	gate.Resume()
	if gate.TryRun(func() { t.Error("probe escaped deferred HTTP reopening") }) {
		t.Fatal("resume ignored HTTP maintenance")
	}
	maintenance.Store(false)
	if !gate.TryRun(func() {}) {
		t.Fatal("probe blocked after both gates reopened")
	}
}
