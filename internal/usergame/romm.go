package usergame

import (
	"context"
	"github.com/uptrace/bun"
)

// ProjectRomM aggregates distinct provider sessions across variants. Never
// derive duration from timestamps or take over another source's observation.
func ProjectRomM(ctx context.Context, tx bun.Tx, user, connection string) error {
	var rows []struct {
		ID    string
		Hours float64
	}
	err := tx.NewRaw(`SELECT p.id,t.hours FROM (
 SELECT l.user_game_platform_id,SUM(e.duration_ms)::double precision/3600000 AS hours
 FROM retro_events e JOIN retro_links l ON l.connection_id=e.connection_id AND l.external_id=e.external_rom_id
 JOIN retro_connections c ON c.id=e.connection_id
 JOIN retro_titles r ON r.connection_id=l.connection_id AND r.external_id=l.external_id
 JOIN retro_platforms rp ON rp.connection_id=r.connection_id AND rp.external_id=r.platform_id
 JOIN user_game_platforms u ON u.id=l.user_game_platform_id AND u.platform=rp.platform
 JOIN user_games g ON g.id=u.user_game_id AND g.game_id=l.igdb_id AND g.user_id=c.user_id
 WHERE e.connection_id=? AND c.user_id=? AND l.match_state='matched'
 GROUP BY l.user_game_platform_id) t
 JOIN user_game_platforms p ON p.id=t.user_game_platform_id JOIN user_games parent ON parent.id=p.user_game_id
 WHERE parent.user_id=? AND p.external_game_id IS NULL AND p.storefront IN ('romm','physical')
 AND NOT EXISTS(SELECT 1 FROM nintendo_activities a WHERE a.platform_id=p.id)
 ORDER BY p.id FOR UPDATE OF parent,p`, connection, user, user).Scan(ctx, &rows)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err = preserveUntrackedProgress(ctx, tx, row.ID); err != nil {
			return err
		}
		source := "romm:" + connection
		if _, err = tx.NewRaw(`INSERT INTO progress_observations(user_game_platform_id,source_account_id,hours_played)
 VALUES(?,?,?) ON CONFLICT(user_game_platform_id) DO UPDATE SET hours_played=EXCLUDED.hours_played,observed_at=now()
 WHERE progress_observations.source_account_id=EXCLUDED.source_account_id
 AND progress_observations.hours_played IS DISTINCT FROM EXCLUDED.hours_played`, row.ID, source, row.Hours).Exec(ctx); err != nil {
			return err
		}
		if _, err = tx.NewRaw(`UPDATE user_game_platforms p SET hours_played=COALESCE(m.hours_played,o.hours_played),updated_at=now()
 FROM progress_observations o LEFT JOIN progress_manual_overrides m USING(user_game_platform_id)
 WHERE p.id=? AND p.id=o.user_game_platform_id AND o.source_account_id=?
 AND p.hours_played IS DISTINCT FROM COALESCE(m.hours_played,o.hours_played)`, row.ID, source).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}
