package backup

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

// Invalidate credentials restored by the archive, not just those in the
// database before the restore. This suffix executes after the dump and before
// the commit witness, inside the same fail-fast PostgreSQL transaction.
// Older/minimal schemas may not contain the tables yet. The runtime verifies
// both tables strictly after migration, before reopening HTTP or River.
const restoreAuthInvalidationSQL = `
DO $rk_restore_auth$
BEGIN
    IF pg_catalog.to_regclass('public.user_sessions') IS NOT NULL THEN
        DELETE FROM public.user_sessions;
        IF EXISTS (SELECT 1 FROM public.user_sessions) THEN
            RAISE EXCEPTION 'restored sessions remained after invalidation';
        END IF;
    END IF;
    IF pg_catalog.to_regclass('public.api_keys') IS NOT NULL THEN
        UPDATE public.api_keys SET revoked_at = pg_catalog.now()
        WHERE revoked_at IS NULL;
        IF EXISTS (SELECT 1 FROM public.api_keys WHERE revoked_at IS NULL) THEN
            RAISE EXCEPTION 'restored API keys remained active after revocation';
        END IF;
    END IF;
END;
$rk_restore_auth$;
`

// VerifyRestoredAuth is a strict, read-only readiness check after migrations.
// In particular an absent table is an error, not evidence that auth is safe.
func VerifyRestoredAuth(ctx context.Context, db *bun.DB) error {
	var sessions, activeKeys int64
	if err := db.QueryRowContext(ctx, `
SELECT (SELECT count(*) FROM public.user_sessions),
       (SELECT count(*) FROM public.api_keys WHERE revoked_at IS NULL)
`).Scan(&sessions, &activeKeys); err != nil {
		return fmt.Errorf("verify restored authentication state: %w", err)
	}
	if sessions != 0 || activeKeys != 0 {
		return fmt.Errorf("restored authentication state unsafe: sessions=%d active_api_keys=%d", sessions, activeKeys)
	}
	return nil
}
