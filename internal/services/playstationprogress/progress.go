// Package playstationprogress stores provider observations independently of manual progress.
package playstationprogress

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/drzero42/nexorious/internal/services/steamprogress"
	"github.com/uptrace/bun"
)

type Snapshot struct {
	PlaytimeSeconds *int64
	PlaytimeAt      *time.Time
	TrophiesAt      *time.Time
	Sets            []Set
}

type Set struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	OfficialPercent *int     `json:"official_percent,omitempty"`
	Groups          []Group  `json:"groups"`
	Trophies        []Trophy `json:"trophies"`
}

type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Trophy struct {
	ID          int        `json:"id"`
	Group       string     `json:"group"`
	Category    string     `json:"category"`
	Hidden      bool       `json:"hidden"`
	Name        string     `json:"title"`
	Description string     `json:"description"`
	Icon        string     `json:"icon"`
	Earned      bool       `json:"unlocked"`
	EarnedAt    *time.Time `json:"unlocked_at"`
	GlobalRate  *float64   `json:"global_rate,omitempty"`
	Rarity      *int       `json:"rarity,omitempty"`
}

// Save holds the config lock while publishing. A partial response updates
// only its successful metric, and a delayed retry cannot replace a newer read.
func Save(ctx context.Context, db *bun.DB, userID, configID, externalID, platform string, credentials *string, p Snapshot) error {
	if p.PlaytimeSeconds == nil && p.Sets == nil {
		return nil
	}
	var sets any
	if p.Sets != nil {
		raw, err := json.Marshal(p.Sets)
		if err != nil {
			return err
		}
		sets = json.RawMessage(raw)
	}
	return db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var current *string
		if err := tx.NewRaw(`SELECT storefront_credentials FROM user_sync_configs
			WHERE id=? AND user_id=? AND storefront='playstation-store' FOR SHARE`, configID, userID).Scan(ctx, &current); err != nil {
			return err
		}
		if current == nil || credentials == nil || *current != *credentials {
			return errors.New("PlayStation connection changed during sync")
		}
		_, err := tx.NewRaw(`INSERT INTO playstation_progress_snapshots AS old
			(external_game_id, platform, credential_tag, playtime_seconds, playtime_at, sets, trophies_at)
			SELECT id, ?, ?, ?, ?, ?, ? FROM external_games WHERE id=? AND user_id=? AND storefront='playstation-store'
			ON CONFLICT (external_game_id, platform, credential_tag) DO UPDATE SET
				playtime_seconds = CASE WHEN EXCLUDED.playtime_at >= old.playtime_at OR old.playtime_at IS NULL
					THEN GREATEST(EXCLUDED.playtime_seconds, old.playtime_seconds) ELSE old.playtime_seconds END,
				playtime_at = GREATEST(old.playtime_at, EXCLUDED.playtime_at),
				sets = CASE WHEN EXCLUDED.trophies_at >= old.trophies_at OR old.trophies_at IS NULL
					THEN COALESCE(EXCLUDED.sets, old.sets) ELSE old.sets END,
				trophies_at = GREATEST(old.trophies_at, EXCLUDED.trophies_at)`,
			platform, steamprogress.CredentialTag(credentials), p.PlaytimeSeconds, p.PlaytimeAt, sets, p.TrophiesAt,
			externalID, userID).Exec(ctx)
		return err
	})
}

func LoadCurrent(ctx context.Context, db bun.IDB, userID, externalID, platform string, includeSets bool) (*Snapshot, string, error) {
	var credentials *string
	if err := db.NewRaw(`SELECT storefront_credentials FROM user_sync_configs
		WHERE user_id=? AND storefront='playstation-store'`, userID).Scan(ctx, &credentials); err != nil {
		return nil, "", err
	}
	if credentials == nil {
		return nil, "", sql.ErrNoRows
	}
	tag := steamprogress.CredentialTag(credentials)
	var raw json.RawMessage
	var p Snapshot
	err := db.NewRaw(`SELECT s.playtime_seconds, s.playtime_at, s.trophies_at, CASE WHEN ? THEN s.sets END
		FROM playstation_progress_snapshots s JOIN external_games e ON e.id=s.external_game_id
		JOIN user_sync_configs c ON c.user_id=e.user_id AND c.storefront=e.storefront
		WHERE e.id=? AND e.user_id=? AND e.storefront='playstation-store' AND s.platform=? AND s.credential_tag=?
		AND c.storefront_credentials=?`,
		includeSets, externalID, userID, platform, tag, credentials).Scan(ctx, &p.PlaytimeSeconds, &p.PlaytimeAt, &p.TrophiesAt, &raw)
	if err != nil {
		return nil, tag, err
	}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &p.Sets); err != nil {
			return nil, tag, err
		}
	}
	return &p, tag, nil
}
