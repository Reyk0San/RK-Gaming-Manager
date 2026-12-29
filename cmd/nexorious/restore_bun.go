package main

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

const serveBunIdleConns = 5

// drainRestoreBun discards physical database/sql connections without closing
// the shared Bun handle held by handlers, workers and the migrator. The HTTP,
// worker and probe drains must have completed before this callback runs.
func drainRestoreBun(db *bun.DB) error {
	if inUse := db.Stats().InUse; inUse != 0 {
		return fmt.Errorf("restore: Bun pool still has %d acquired connections", inUse)
	}
	db.SetMaxIdleConns(0)
	if stats := db.Stats(); stats.InUse != 0 || stats.Idle != 0 {
		return fmt.Errorf("restore: Bun pool not drained: in_use=%d idle=%d", stats.InUse, stats.Idle)
	}
	return nil
}

// reconnectRestoreBun verifies a new physical connection before allowing the
// original pool to retain idle connections again. A failure is propagated;
// the calling restoration keeps maintenance closed.
func reconnectRestoreBun(ctx context.Context, db *bun.DB) error {
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("restore: reconnect Bun: %w", err)
	}
	db.SetMaxIdleConns(serveBunIdleConns)
	return nil
}
