package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// The production instance keeps one client identity: workers, HTTP handlers
// and notification producers all reference it. Start after a successful Stop
// reinitializes River's execution loops without replacing those references.
type managedRiverClient interface {
	Start(context.Context) error
	Stop(context.Context) error
	StopAndCancel(context.Context) error
}

type riverLifecycle struct {
	mu              sync.Mutex
	client          managedRiverClient
	runCtx          context.Context
	possiblyRunning bool
	held            bool
	shuttingDown    bool
}

func (l *riverLifecycle) startLocked() error {
	// A failed Start is treated conservatively until Stop confirms quiescence.
	l.possiblyRunning = true
	if err := l.client.Start(l.runCtx); err != nil {
		l.held = true
		return fmt.Errorf("start River: %w", err)
	}
	return nil
}

// tryStart serializes the startup watcher with restoration and shutdown.
// prepare runs only when a real start will be attempted.
func (l *riverLifecycle) tryStart(ready func() bool, prepare func()) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held || l.shuttingDown || l.possiblyRunning || !ready() {
		return false, nil
	}
	prepare()
	if err := l.startLocked(); err != nil {
		return false, err
	}
	return true, nil
}

// pause closes the startup gate even if River has never started (setup).
// A restore must not proceed after a timed-out Stop: a worker may still
// be writing. No hard cancellation is attempted for a restore.
func (l *riverLifecycle) pause(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.shuttingDown {
		return errors.New("river shutdown in progress")
	}
	l.held = true
	if l.possiblyRunning {
		if err := l.client.Stop(ctx); err != nil {
			return fmt.Errorf("drain River: %w", err)
		}
		l.possiblyRunning = false
	}
	return ctx.Err()
}

// resume must be invoked only after data recovery/reconnection and migrations
// succeeded, or after a provably pre-mutation abort. Failed starts keep the
// startup watcher held and prevent a second worker generation.
func (l *riverLifecycle) resume(ready bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.shuttingDown || !l.held || l.possiblyRunning {
		return errors.New("river is not safely paused for resume")
	}
	if ready {
		if err := l.startLocked(); err != nil {
			return err
		}
	}
	l.held = false
	return nil
}

// Only process shutdown can escalate to hard cancellation. In particular,
// a failed graceful drain never authorizes database restoration.
func (l *riverLifecycle) shutdown(grace, hard time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.shuttingDown = true
	l.held = true
	if !l.possiblyRunning {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	err := l.client.Stop(ctx)
	cancel()
	if err != nil {
		hardCtx, hardCancel := context.WithTimeout(context.Background(), hard)
		defer hardCancel()
		if hardErr := l.client.StopAndCancel(hardCtx); hardErr != nil {
			return errors.Join(err, hardErr)
		}
	}
	l.possiblyRunning = false
	return nil
}
