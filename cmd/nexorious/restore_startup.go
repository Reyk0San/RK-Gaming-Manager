package main

import (
	"context"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/drzero42/nexorious/internal/backup"
	"github.com/drzero42/nexorious/internal/config"
	"github.com/drzero42/nexorious/internal/migrate"
)

// acquireStartupRestoreGuard runs before opening normal application database
// pools or initializing the migrator. Only the diagnostic proof lookup may
// connect to PostgreSQL when an active journal must be classified.
func acquireStartupRestoreGuard(ctx context.Context, cfg *config.Config) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	checkCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	svc := backup.NewService(nil, cfg.DatabaseURL, cfg.BackupPath, cfg.StoragePath, version)
	return svc.AcquireStartupRestoreGuard(checkCtx)
}

// beginStartupRestoreRecovery is only used by cold-start commands. At this
// point no HTTP handlers, probes or workers have been constructed. The same
// persistent directory must be shared between serve and migrate.
func beginStartupRestoreRecovery(ctx context.Context, cfg *config.Config) (*backup.StartupRecovery, func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	svc := backup.NewService(nil, cfg.DatabaseURL, cfg.BackupPath, cfg.StoragePath, version)
	// The lifetime lease is acquired before the operation lease and retained
	// until the entire server/migration process has shut down. A running
	// cooperating instance cannot be mistaken for a cold startup.
	releaseLifecycle, err := svc.AcquireApplicationLifecycleLease()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: application lifecycle lease: %w", backup.ErrRestoreStartupBlocked, err)
	}
	recovery, err := svc.BeginStartupRecovery(checkCtx, backup.RecoveryDataOpts{
		RequireQuiesced: func() error { return nil }, // exclusive lifecycle lease; no local services started
		MaxMigration:    migrate.LatestMigration(),
		MinMigration:    migrate.MinRestorableMigration,
	})
	if err != nil {
		releaseLifecycle()
		return nil, nil, err
	}
	return recovery, releaseLifecycle, nil
}

// recoverStartupDatabase runs only after the journal/proof/data phase has been
// resolved. This uses the same migration implementation as live restoration.
// An aborted (unapplied) attempt must not revoke the existing credentials.
func recoverStartupDatabase(ctx context.Context, db *bun.DB, mg *migrate.Migrator) error {
	recoveryCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := waitForDB(recoveryCtx, db, 30*time.Second); err != nil {
		return fmt.Errorf("%w: reconnect during recovery: %w", backup.ErrRestoreStartupBlocked, err)
	}
	if err := mg.ReinitAfterRestore(recoveryCtx, db); err != nil {
		return fmt.Errorf("%w: reinitialize recovered database: %w", backup.ErrRestoreStartupBlocked, err)
	}
	if mg.State() != migrate.AppStateReady {
		return fmt.Errorf("%w: migrations not ready: %s", backup.ErrRestoreStartupBlocked, mg.State())
	}
	if err := recoveryCtx.Err(); err != nil {
		return fmt.Errorf("%w: %w", backup.ErrRestoreStartupBlocked, err)
	}
	return nil
}

// completeStartupRecovery validates the actual handles that will be used
// (or, for the migrate command, verifies that both types of DB connection
// can be opened) before making a terminal journal durable. Only then may
// the startup lease be released and normal background services launched.
func completeStartupRecovery(ctx context.Context, recovery *backup.StartupRecovery, db *bun.DB, mg *migrate.Migrator, pingRiver func(context.Context) error) error {
	completeCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return recovery.Complete(completeCtx, func(ctx context.Context, state backup.RestoreRecoveryState) error {
		verifyCtx, verifyCancel := context.WithTimeout(ctx, 10*time.Second)
		defer verifyCancel()
		if mg.State() != migrate.AppStateReady {
			return fmt.Errorf("migrations not ready: %s", mg.State())
		}
		if err := db.PingContext(verifyCtx); err != nil {
			return fmt.Errorf("Bun ping: %w", err)
		}
		if err := pingRiver(verifyCtx); err != nil {
			return fmt.Errorf("River pool ping: %w", err)
		}
		if state == backup.RecoveryCommitted {
			// A committed restore must never resurrect archived credentials.
			// Unexpected active sessions/keys are a hard stop, not an
			// instruction to replay or silently alter the archived SQL.
			return backup.VerifyRestoredAuth(verifyCtx, db)
		}
		return nil
	})
}
