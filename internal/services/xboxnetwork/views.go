package xboxnetwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/uptrace/bun"
)

type ConnectionState struct {
	Configured     bool            `json:"configured"`
	Connected      bool            `json:"connected"`
	ReauthRequired bool            `json:"reauth_required"`
	Profile        json.RawMessage `json:"profile,omitempty"`
}

func (b *Backend) State(ctx context.Context, user string) (ConnectionState, error) {
	s := ConnectionState{Configured: b.Enabled()}
	var profile string
	err := b.db.NewRaw(`SELECT refresh_cipher IS NOT NULL,refresh_cipher IS NULL,profile FROM xbox_connections WHERE user_id=?`, user).Scan(ctx, &s.Connected, &s.ReauthRequired, &profile)
	if err == nil {
		s.Profile = json.RawMessage(profile)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return s, err
}

type RunView struct {
	ID              string          `json:"id"`
	Status          string          `json:"status"`
	StartedAt       time.Time       `json:"started_at"`
	FinishedAt      *time.Time      `json:"finished_at"`
	Requests        int             `json:"requests"`
	TitlesProcessed int             `json:"titles_processed"`
	Issues          json.RawMessage `json:"issues"`
	Pending         int             `json:"pending"`
}

func (b *Backend) Runs(ctx context.Context, user string) ([]RunView, error) {
	rows := []RunView{}
	err := b.db.NewRaw(`SELECT r.id,r.status,r.started_at,r.finished_at,r.requests,r.titles_processed,r.issues,(SELECT count(*) FROM xbox_sync_work w WHERE w.run_id=r.id AND r.status='running' AND NOT done) pending FROM xbox_sync_runs r JOIN xbox_connections c ON c.account_id=r.account_id WHERE c.user_id=? ORDER BY r.started_at DESC LIMIT 20`, user).Scan(ctx, &rows)
	return rows, err
}

type TitleView struct {
	ID                string          `json:"title_id"`
	External          string          `json:"external_game_id"`
	Name              string          `json:"name"`
	IGDB              *int            `json:"matched_igdb_id"`
	Activity          bool            `json:"from_activity"`
	AchievementTitle  bool            `json:"from_achievements"`
	Ownership         string          `json:"commercial_ownership"`
	Platforms         json.RawMessage `json:"reported_platforms"`
	ManualHours       *float64        `json:"manual_hours"`
	EffectiveHours    *float64        `json:"effective_hours"`
	PlaytimeAt        *time.Time      `json:"playtime_at"`
	AchievementsAt    *time.Time      `json:"achievements_at"`
	Seconds           *int64          `json:"observed_seconds"`
	MinutesStatus     *string         `json:"minutes_status"`
	AchievementStatus *string         `json:"achievement_status"`
	Earned            *int            `json:"unlocked"`
	Possible          *int            `json:"total"`
	Score             *int            `json:"earned_gamerscore"`
	MaxScore          *int            `json:"possible_gamerscore"`
	Percent           *float64        `json:"percent"`
}

const titleSelect = `SELECT t.title_id AS id,e.id AS external,e.title AS name,e.resolved_igdb_id AS igdb,t.activity,t.achievement_title,'unknown' AS ownership,to_json(t.platforms) AS platforms,linked.manual_hours,linked.effective_hours,t.playtime_at,t.achievements_at,t.seconds,t.minutes_status,t.achievement_status,t.earned,t.possible,t.score,t.max_score,100.0*t.earned/nullif(t.possible,0) AS percent FROM xbox_titles t JOIN xbox_connections c ON c.account_id=t.account_id JOIN external_games e ON e.id=t.external_game_id AND e.user_id=c.user_id
LEFT JOIN LATERAL (SELECT max(m.hours_played) manual_hours,max(p.hours_played) effective_hours FROM user_game_platforms p
JOIN user_games g ON g.id=p.user_game_id AND g.user_id=c.user_id LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=p.id
WHERE p.external_game_id=e.id AND p.storefront='microsoft-store' HAVING count(*)=1) linked ON true WHERE c.user_id=?`

func (b *Backend) Titles(ctx context.Context, user string, offset, limit int) ([]TitleView, error) {
	rows := []TitleView{}
	err := b.db.NewRaw(titleSelect+" ORDER BY e.title,t.title_id LIMIT ? OFFSET ?", user, limit, offset).Scan(ctx, &rows)
	return rows, err
}
func (b *Backend) Title(ctx context.Context, user, id string) (TitleView, error) {
	var v TitleView
	err := b.db.NewRaw(titleSelect+" AND t.title_id=?", user, id).Scan(ctx, &v)
	return v, err
}
func (b *Backend) Achievements(ctx context.Context, user, id string, offset, limit int) (json.RawMessage, error) {
	var value string
	err := b.db.NewRaw(`SELECT jsonb_build_object('coverage',t.achievement_status,'snapshot_available',t.achievements IS NOT NULL,'items',coalesce((SELECT jsonb_agg(p.item ORDER BY p.n) FROM (SELECT item,n FROM jsonb_array_elements(t.achievements) WITH ORDINALITY AS a(item,n) ORDER BY n LIMIT ? OFFSET ?) p),'[]')) FROM xbox_titles t JOIN xbox_connections c ON c.account_id=t.account_id WHERE c.user_id=? AND t.title_id=?`, limit, offset, user, id).Scan(ctx, &value)
	return json.RawMessage(value), err
}
func (b *Backend) Link(ctx context.Context, user, title, platform string) error {
	return b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var c activeConnection
		if err := tx.NewRaw(`SELECT account_id,user_id FROM xbox_connections WHERE user_id=? FOR SHARE`, user).Scan(ctx, &c); err != nil {
			return err
		}
		var external string
		if err := tx.NewRaw(`SELECT external_game_id FROM xbox_titles WHERE account_id=? AND title_id=?`, c.AccountID, title).Scan(ctx, &external); err != nil {
			return err
		}
		var game int
		if err := tx.NewRaw(`UPDATE user_game_platforms p SET external_game_id=? FROM user_games g WHERE g.id=p.user_game_id AND g.user_id=? AND p.id=? AND p.storefront='microsoft-store' AND (p.external_game_id IS NULL OR p.external_game_id=?) RETURNING g.game_id`, external, user, platform, external).Scan(ctx, &game); err != nil {
			return err
		}
		var matched string
		if err := tx.NewRaw(`UPDATE external_games SET resolved_igdb_id=? WHERE id=? AND user_id=? AND (resolved_igdb_id IS NULL OR resolved_igdb_id=?) RETURNING id`, game, external, user, game).Scan(ctx, &matched); err != nil {
			return err
		}
		return project(ctx, tx, c, title)
	})
}
