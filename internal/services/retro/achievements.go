package retro

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/drzero42/nexorious/internal/crypto"
	"github.com/drzero42/nexorious/internal/ratelimit"
	ra "github.com/drzero42/nexorious/internal/services/retroachievements"
	"github.com/google/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
)

type Achievements struct {
	DB     *bun.DB
	Cipher *crypto.Encrypter
	Client *ra.Client
}

func NewAchievements(db *bun.DB, cipher *crypto.Encrypter, version string) Achievements {
	// Share a conservative request budget between API and River processes.
	return Achievements{db, cipher, ra.New(ratelimit.NewPostgres(db, "retroachievements", 1, 1), nil, version)}
}

func (s Achievements) Connect(ctx context.Context, user, account, key string) error {
	return s.connect(ctx, user, account, key, true)
}

func (s Achievements) Test(ctx context.Context, user, account, key string) error {
	return s.connect(ctx, user, account, key, false)
}

func (s Achievements) connect(ctx context.Context, user, account, key string, save bool) error {
	if user == "" || s.Cipher == nil {
		return ra.ErrAccount
	}
	profile, err := s.Client.Profile(ctx, key, account)
	if err != nil {
		return err
	}
	if !save {
		return nil
	}
	cipher, err := s.Cipher.Encrypt([]byte(key))
	if err != nil {
		return err
	}
	result, err := s.DB.NewRaw(`INSERT INTO retro_connections
 (id,user_id,provider,base_url,external_account_id,credentials_cipher,account_ulid,display_name)
 VALUES(?,?,'retroachievements',?,?,?,?,?)
 ON CONFLICT(user_id,provider) DO UPDATE SET credentials_cipher=EXCLUDED.credentials_cipher,
 display_name=EXCLUDED.display_name,revision=retro_connections.revision+1
 WHERE retro_connections.account_ulid=EXCLUDED.account_ulid
 AND retro_connections.external_account_id=EXCLUDED.external_account_id`,
		uuid.NewString(), user, ra.Origin, profile.ID, cipher, profile.ULID, profile.User).Exec(ctx)
	if err != nil {
		return err
	}
	return requireOneConnection(result.RowsAffected())
}

func requireOneConnection(n int64, err error) error {
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrChanged
	}
	return nil
}

type account struct {
	ID, AccountULID, CredentialsCipher string
	ExternalAccountID, Revision        int64
}

func (s Achievements) Sync(ctx context.Context, user string) error {
	var c account
	err := s.DB.NewRaw(`UPDATE retro_connections SET revision=revision+1
 WHERE user_id=? AND provider='retroachievements'
 RETURNING id,account_ulid,credentials_cipher,external_account_id,revision`, user).Scan(ctx, &c)
	if err != nil {
		return err
	}
	secret, err := s.Cipher.Decrypt(c.CredentialsCipher)
	if err != nil {
		return ra.ErrAccount
	}
	key := string(secret)
	profile, err := s.Client.Profile(ctx, key, c.AccountULID)
	if err != nil {
		return err
	}
	if profile.ID != c.ExternalAccountID || profile.ULID != c.AccountULID {
		return ErrChanged
	}
	index, err := s.Client.Index(ctx, key, c.AccountULID)
	if err != nil {
		return err
	}

	var incomplete bool
	for _, id := range slices.Sorted(maps.Keys(index)) {
		err = s.syncGame(ctx, c, key, index[id])
		// A disappearing or incomplete title cannot erase previous progress
		// or prevent other titles from being imported.
		var status *ra.HTTPError
		if errors.Is(err, ra.ErrPartial) || (errors.As(err, &status) && status.Status == 404) {
			incomplete = true
			continue
		}
		if err != nil {
			return err
		}
	}
	if incomplete {
		return ra.ErrPartial
	}
	return s.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockLibrary(ctx, tx, user); err != nil {
			return err
		}
		result, err := tx.NewRaw(`UPDATE retro_connections SET display_name=?,hardcore_points=COALESCE(?,hardcore_points),
 softcore_points=COALESCE(?,softcore_points),last_success_at=now()
 WHERE id=? AND user_id=? AND revision=?`, profile.User, profile.TotalPoints, profile.TotalSoftcorePoints, c.ID, user, c.Revision).Exec(ctx)
		if err != nil {
			return err
		}
		if err = requireOneConnection(result.RowsAffected()); err != nil {
			return err
		}
		return reconcile(ctx, tx, user)
	})
}

func (s Achievements) syncGame(ctx context.Context, c account, key string, summary ra.Summary) error {
	fingerprint, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	var fresh, needHashes bool
	err = s.DB.NewRaw(`SELECT
 COALESCE(p.fetched_at>now()-interval '7 days' AND p.fingerprint=?::jsonb,false),
 (p.hashes IS NULL OR p.fetched_at<=now()-interval '7 days') AND coalesce(p.total,1)>0
 FROM retro_connections c LEFT JOIN retro_ra_progress p ON p.connection_id=c.id AND p.external_id=?
 WHERE c.id=? AND c.revision=?`, string(fingerprint), summary.GameID, c.ID, c.Revision).Scan(ctx, &fresh, &needHashes)
	if err != nil || fresh && !needHashes {
		return err
	}
	game, err := s.Client.Game(ctx, key, c.AccountULID, summary)
	if err != nil {
		return err
	}
	var hashes []string
	// Cache supported files even when RA is imported before the ROM library.
	if needHashes && *game.NumAchievements > 0 {
		hashes, err = s.Client.Hashes(ctx, key, game.ID)
		var status *ra.HTTPError
		if err != nil && (!errors.As(err, &status) || status.Status != 404) {
			return err
		}
		if hashes == nil {
			hashes = []string{}
		}
	}
	// No network calls under a row lock. Commit one game as a resumable unit.
	return s.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var revision int64
		if err := tx.NewRaw("SELECT revision FROM retro_connections WHERE id=? FOR UPDATE", c.ID).Scan(ctx, &revision); err != nil {
			return err
		}
		if revision != c.Revision {
			return ErrChanged
		}
		return saveGame(ctx, tx, c.ID, game, summary, string(fingerprint), hashes)
	})
}

func instant(value *ra.Timestamp) *time.Time {
	if value == nil {
		return nil
	}
	return &value.Time
}

func saveGame(ctx context.Context, tx bun.Tx, id string, g ra.Game, summary ra.Summary, fingerprint string, hashes []string) error {
	if _, err := tx.NewRaw(`INSERT INTO retro_platforms(connection_id,external_id,slug,ra_id) VALUES(?,?,?,?)
 ON CONFLICT(connection_id,external_id) DO UPDATE SET slug=EXCLUDED.slug`, id, g.ConsoleID, g.ConsoleName, g.ConsoleID).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.NewRaw(`INSERT INTO retro_titles(connection_id,external_id,platform_id,title,ra_id,variant_data)
 VALUES(?,?,?,?,?,jsonb_strip_nulls(jsonb_build_object('parent_game_id',?::bigint,'image_icon',NULLIF(?::text,''))))
 ON CONFLICT(connection_id,external_id) DO UPDATE SET title=EXCLUDED.title,platform_id=EXCLUDED.platform_id,
 variant_data=retro_titles.variant_data || EXCLUDED.variant_data,last_seen_at=now()`, id, g.ID, g.ConsoleID, g.Title, g.ID, g.ParentGameID, g.ImageIcon).Exec(ctx); err != nil {
		return err
	}
	if g.HighestAwardKind == nil {
		g.HighestAwardKind = summary.HighestAwardKind
		g.HighestAwardDate = summary.HighestAwardDate
	}
	_, err := tx.NewRaw(`INSERT INTO retro_ra_progress AS p(connection_id,external_id,total,earned,hardcore,
 completion,completion_hardcore,award,award_at,last_played,last_unlock,playtime_seconds,fingerprint,hashes)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?::jsonb,?::text[])
 ON CONFLICT(connection_id,external_id) DO UPDATE SET total=EXCLUDED.total,earned=EXCLUDED.earned,hardcore=EXCLUDED.hardcore,
 completion=COALESCE(EXCLUDED.completion,p.completion),completion_hardcore=COALESCE(EXCLUDED.completion_hardcore,p.completion_hardcore),
 award=COALESCE(EXCLUDED.award,p.award),award_at=CASE WHEN EXCLUDED.award IS NULL THEN p.award_at ELSE EXCLUDED.award_at END,
 last_played=GREATEST(EXCLUDED.last_played,p.last_played),last_unlock=GREATEST(EXCLUDED.last_unlock,p.last_unlock),
 playtime_seconds=GREATEST(EXCLUDED.playtime_seconds,p.playtime_seconds),
 hashes=COALESCE(EXCLUDED.hashes,p.hashes),fingerprint=EXCLUDED.fingerprint,fetched_at=now()`,
		id, g.ID, g.NumAchievements, g.NumAwardedToUser, g.NumAwardedToUserHardcore, g.UserCompletion, g.UserCompletionHardcore,
		g.HighestAwardKind, instant(g.HighestAwardDate), instant(summary.LastPlayed), instant(summary.MostRecentAwardedDate),
		g.UserTotalPlaytime, fingerprint, pgdialect.Array(hashes)).Exec(ctx)
	if err != nil {
		return err
	}
	if _, err = tx.NewRaw("UPDATE retro_achievements SET active=false WHERE connection_id=? AND external_id=? AND active", id, g.ID).Exec(ctx); err != nil {
		return err
	}
	for _, a := range g.Achievements {
		if _, err = tx.NewRaw(`INSERT INTO retro_achievements AS old(connection_id,external_id,achievement_id,title,description,badge,points,earned_at,hardcore_at)
 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(connection_id,external_id,achievement_id) DO UPDATE SET
 title=EXCLUDED.title,description=EXCLUDED.description,badge=COALESCE(NULLIF(EXCLUDED.badge,''),old.badge),points=EXCLUDED.points,
 earned_at=LEAST(EXCLUDED.earned_at,old.earned_at),hardcore_at=COALESCE(EXCLUDED.hardcore_at,old.hardcore_at),active=true`,
			id, g.ID, a.ID, a.Title, a.Description, a.BadgeName, a.Points, instant(a.DateEarned), instant(a.DateEarnedHardcore)).Exec(ctx); err != nil {
			return err
		}
	}
	// A partial response may omit dates even when the counters look valid.
	// Roll back the entire title if retained unlocks contradict the new totals.
	var earned, hardcore int
	err = tx.NewRaw(`SELECT count(*) FILTER(WHERE earned_at IS NOT NULL OR hardcore_at IS NOT NULL),
 count(*) FILTER(WHERE hardcore_at IS NOT NULL) FROM retro_achievements
 WHERE connection_id=? AND external_id=? AND active`, id, g.ID).Scan(ctx, &earned, &hardcore)
	if err != nil {
		return err
	}
	if earned != *g.NumAwardedToUser || hardcore != *g.NumAwardedToUserHardcore {
		return ra.ErrPartial
	}
	raw, err := json.Marshal(map[string]any{
		"seconds": g.UserTotalPlaytime, "duration_state": g.PlaytimeState, "kind": "cumulative",
		"earned": earned, "hardcore": hardcore, "total": g.NumAchievements,
		"completion": g.UserCompletion, "completion_hardcore": g.UserCompletionHardcore,
		"award": g.HighestAwardKind, "award_at": g.HighestAwardDate, "last_played": summary.LastPlayed,
	})
	if err != nil {
		return err
	}
	return observe(ctx, tx, id, g.ID, "ra_progress", raw)
}
