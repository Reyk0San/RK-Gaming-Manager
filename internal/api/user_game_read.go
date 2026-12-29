package api

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/drzero42/nexorious/internal/db/models"
)

// withUserGameRelations applies the canonical set of relations for projecting a
// user-game into a card/detail response: the game, its platforms (with platform,
// storefront, and external-game records — the last drives the store_url
// deep-link), and its tags. This is the single definition of that relation set;
// every card/detail read in this package loads through it.
func withUserGameRelations(q *bun.SelectQuery) *bun.SelectQuery {
	return q.
		Relation("Game").
		Relation("Platforms", func(q *bun.SelectQuery) *bun.SelectQuery {
			return withPlatformRelations(q).Relation("ExternalGame")
		}).
		Relation("Tags", func(q *bun.SelectQuery) *bun.SelectQuery {
			return q.Relation("Tag")
		})
}

// LoadUserGameDetail loads a single user-game owned by userID with the canonical
// relation set. Returns sql.ErrNoRows when the game does not exist or is not the
// caller's; callers map that to a 404.
func LoadUserGameDetail(ctx context.Context, db *bun.DB, userGameID, userID string) (*models.UserGame, error) {
	var ug models.UserGame
	if err := withUserGameRelations(db.NewSelect().Model(&ug)).
		Where("user_game.id = ?", userGameID).
		Where("user_game.user_id = ?", userID).
		Scan(ctx); err != nil {
		return nil, err
	}
	return &ug, nil
}

// LoadUserGameCardsByIDs loads user-games for the given ids with the canonical
// relation set, for list/card projections. Order is not guaranteed; callers that
// need a specific order re-apply it (the list handler) or key by id (pools).
func LoadUserGameCardsByIDs(ctx context.Context, db *bun.DB, ids []string) ([]models.UserGame, error) {
	var userGames []models.UserGame
	if len(ids) == 0 {
		return userGames, nil
	}
	if err := withUserGameRelations(db.NewSelect().Model(&userGames)).
		Where("user_game.id IN (?)", bun.List(ids)).
		Scan(ctx); err != nil {
		return nil, err
	}
	return userGames, nil
}

const hiddenProgressObservation = `(user_game_platform.storefront IS NOT DISTINCT FROM 'playstation-store'
			AND observed_progress.source_account_id IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM user_games psn_game JOIN user_sync_configs psn_cfg
			ON psn_cfg.user_id=psn_game.user_id AND psn_cfg.storefront='playstation-store'
			WHERE psn_game.id=user_game_platform.user_game_id
			AND encode(sha256(convert_to(psn_cfg.storefront_credentials, 'UTF8')), 'hex')=observed_progress.source_account_id
			)) OR (user_game_platform.storefront IS NOT DISTINCT FROM 'microsoft-store'
			AND observed_progress.source_account_id IS NOT NULL AND xbox_title.account_id::text IS DISTINCT FROM observed_progress.source_account_id)
			`

func withXboxProgressSource(q *bun.SelectQuery) *bun.SelectQuery {
	return q.Join(`LEFT JOIN user_games progress_game ON progress_game.id=user_game_platform.user_game_id
			AND user_game_platform.storefront='microsoft-store' AND user_game_platform.external_game_id IS NOT NULL`).
		Join(`LEFT JOIN xbox_connections progress_connection ON progress_connection.user_id=progress_game.user_id
			AND progress_connection.refresh_cipher IS NOT NULL`).
		Join(`LEFT JOIN external_games progress_external ON progress_external.id=user_game_platform.external_game_id
			AND progress_external.user_id=progress_game.user_id AND progress_external.storefront='microsoft-store'
			AND progress_external.resolved_igdb_id=progress_game.game_id`).
		Join(`LEFT JOIN xbox_titles xbox_title ON xbox_title.account_id=progress_connection.account_id
			AND xbox_title.external_game_id=progress_external.id`)
}

// withPlatformRelations loads labels, the two progress layers and stored Xbox measurements.
func withPlatformRelations(q *bun.SelectQuery) *bun.SelectQuery {
	return withXboxProgressSource(q.ColumnExpr("user_game_platform.*").
		ColumnExpr(hiddenProgressObservation + " AS observation_hidden").
		ColumnExpr(`CASE WHEN xbox_title.playtime_at IS NOT NULL THEN xbox_title.seconds / 3600.0 END AS xbox_observed_hours,
			xbox_title.playtime_at AS xbox_playtime_at, xbox_title.minutes_status AS xbox_minutes_status,
			xbox_title.earned AS xbox_observed_unlocked, xbox_title.possible AS xbox_observed_total,
			xbox_title.achievements_at AS xbox_achievements_at`)).
		Relation("PlatformRecord").
		Relation("StorefrontRecord").
		Relation("ManualProgress").
		Relation("ObservedProgress")
}
