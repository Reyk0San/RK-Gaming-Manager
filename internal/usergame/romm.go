package usergame

import (
	"context"

	"github.com/uptrace/bun"
)

// ProjectRetro owns only the retro observation. Recompute old targets too,
// so a correction cannot leave a second copy carrying the same playtime.
func ProjectRetro(ctx context.Context, tx bun.Tx, user string) error {
	var targets []struct {
		ID            string
		Hours         *float64
		Earned, Total *int
	}
	err := tx.NewRaw(`SELECT p.id,m.selected_ms::double precision/3600000 AS hours,m.earned,m.total
 FROM user_games g JOIN user_game_platforms p ON p.user_game_id=g.id
 LEFT JOIN retro_metrics m ON m.copy_id=p.id AND m.user_id=g.user_id
 LEFT JOIN progress_observations o ON o.user_game_platform_id=p.id
 WHERE g.user_id=? AND p.external_game_id IS NULL
 AND NOT EXISTS(SELECT 1 FROM nintendo_activities n WHERE n.platform_id=p.id)
 AND (o.user_game_platform_id IS NULL OR o.source_account_id='retro:'||g.user_id
   OR EXISTS(SELECT 1 FROM retro_connections c WHERE c.user_id=g.user_id AND c.provider='romm'
       AND o.source_account_id='romm:'||c.id::text))
 AND (m.copy_id IS NOT NULL OR o.user_game_platform_id IS NOT NULL)
 ORDER BY g.id,p.id FOR UPDATE OF g,p`, user).Scan(ctx, &targets)
	if err != nil {
		return err
	}
	for _, v := range targets {
		if err = preserveUntrackedProgress(ctx, tx, v.ID); err != nil {
			return err
		}
		if v.Hours == nil && v.Earned == nil {
			if _, err = tx.NewRaw("DELETE FROM progress_observations WHERE user_game_platform_id=?", v.ID).Exec(ctx); err != nil {
				return err
			}
		} else {
			_, err = tx.NewRaw(`INSERT INTO progress_observations AS o(user_game_platform_id,source_account_id,hours_played,achievements_unlocked,achievements_total)
 VALUES(?,?,?,?,?) ON CONFLICT(user_game_platform_id) DO UPDATE SET
 source_account_id=EXCLUDED.source_account_id,hours_played=EXCLUDED.hours_played,
 achievements_unlocked=EXCLUDED.achievements_unlocked,achievements_total=EXCLUDED.achievements_total,observed_at=now()
 WHERE (o.source_account_id,o.hours_played,o.achievements_unlocked,o.achievements_total)
 IS DISTINCT FROM (EXCLUDED.source_account_id,EXCLUDED.hours_played,EXCLUDED.achievements_unlocked,EXCLUDED.achievements_total)`,
				v.ID, "retro:"+user, v.Hours, v.Earned, v.Total).Exec(ctx)
			if err != nil {
				return err
			}
		}
		_, err = tx.NewRaw(`WITH effective AS (
 SELECT target.id,COALESCE(m.hours_played,o.hours_played) AS hours,
 COALESCE(m.achievements_unlocked,o.achievements_unlocked) AS earned,
 COALESCE(m.achievements_total,o.achievements_total) AS total
 FROM user_game_platforms target LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=target.id
 LEFT JOIN progress_observations o ON o.user_game_platform_id=target.id WHERE target.id=?)
 UPDATE user_game_platforms p SET hours_played=e.hours,
 achievements_unlocked=CASE WHEN e.earned>e.total THEN p.achievements_unlocked ELSE e.earned END,
 achievements_total=CASE WHEN e.earned>e.total THEN p.achievements_total ELSE e.total END,updated_at=now()
 FROM effective e WHERE p.id=e.id AND (p.hours_played,p.achievements_unlocked,p.achievements_total)
 IS DISTINCT FROM (e.hours,e.earned,e.total)`, v.ID).Exec(ctx)
		if err != nil {
			return err
		}
	}
	return nil
}
