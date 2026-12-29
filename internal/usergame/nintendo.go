package usergame

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uptrace/bun"
)

// ProjectNintendo changes only the automatic time layer. Never take over
// another provider's observation or write through a reassigned platform.
func ProjectNintendo(ctx context.Context, tx bun.Tx, user, activity, id, platform string, game int, hours *float64) error {
	var target string
	err := tx.NewRaw(`SELECT p.id FROM user_games g JOIN user_game_platforms p ON p.user_game_id=g.id
 WHERE p.id=? AND g.user_id=? AND g.game_id=? AND p.platform=? AND p.storefront IN ('physical','nintendo-eshop')
 AND p.external_game_id IS NULL FOR UPDATE OF g,p`, id, user, game, platform).Scan(ctx, &target)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if err = preserveUntrackedProgress(ctx, tx, id); err != nil {
		return err
	}
	source := "nintendo:" + activity
	res, err := tx.NewRaw(`INSERT INTO progress_observations(user_game_platform_id,source_account_id,hours_played)
 VALUES(?,?,?) ON CONFLICT(user_game_platform_id) DO UPDATE SET
 hours_played=EXCLUDED.hours_played, observed_at=now()
 WHERE progress_observations.source_account_id=EXCLUDED.source_account_id
 AND progress_observations.hours_played IS DISTINCT FROM EXCLUDED.hours_played`, id, source, hours).Exec(ctx)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var same bool
		if err = tx.NewRaw("SELECT EXISTS(SELECT 1 FROM progress_observations WHERE user_game_platform_id=? AND source_account_id=?)", id, source).Scan(ctx, &same); err != nil {
			return err
		}
		if !same {
			return ErrConflict
		}
		return nil
	}
	_, err = tx.NewRaw(`UPDATE user_game_platforms p SET hours_played=COALESCE(m.hours_played,o.hours_played),updated_at=now()
 FROM progress_observations o LEFT JOIN progress_manual_overrides m USING(user_game_platform_id)
 WHERE p.id=o.user_game_platform_id AND p.id=?`, id).Exec(ctx)
	return err
}
