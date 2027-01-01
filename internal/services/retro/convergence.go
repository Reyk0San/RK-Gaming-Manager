package retro

import (
	"context"
	"database/sql"
	"errors"

	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/uptrace/bun"
)

var ErrAssociation = errors.New("incompatible retro association")

// Serialize both importers and manual corrections per library, after HTTP.
func lockLibrary(ctx context.Context, tx bun.Tx, user string) error {
	var owner string
	return tx.NewRaw("SELECT id FROM users WHERE id=? FOR NO KEY UPDATE", user).Scan(ctx, &owner)
}

// Group by source title before projecting. Two different variants may prove
// one copy, but two distinct copies require a decision.
func reconcile(ctx context.Context, tx bun.Tx, user string) error {
	// A manual decision is durable, but a deleted or reassigned target
	// cannot silently redirect the user's metrics.
	_, err := tx.NewRaw(`UPDATE retro_links l SET match_state='conflict'
 FROM retro_connections c,retro_titles t
 WHERE c.user_id=? AND c.id=l.connection_id AND l.match_method='manual'
 AND t.connection_id=c.id AND t.external_id=l.external_id
 AND NOT EXISTS (
   SELECT 1 FROM retro_copies p JOIN retro_connections m ON m.user_id=p.user_id AND m.provider='romm'
   JOIN retro_platforms mp ON mp.connection_id=m.id AND mp.platform=p.platform
   WHERE p.id=l.user_game_platform_id AND p.user_id=c.user_id AND p.game_id=l.igdb_id
   AND ((c.provider='romm' AND mp.external_id=t.platform_id)
        OR (c.provider='retroachievements' AND mp.ra_id=t.platform_id)))`, user).Exec(ctx)
	if err != nil {
		return err
	}
	_, err = tx.NewRaw(`WITH evidence AS (
 SELECT a.connection_id,a.ra_id,a.rom_id,
        (a.conflict OR (a.ra_id=7212 AND coalesce(a.verified_igdb_id,a.rom_igdb_id)=1520)
         OR (r.ra_hash IS NOT NULL AND cardinality(progress.hashes)>0 AND NOT lower(r.ra_hash)=ANY(progress.hashes))) AS conflict,a.evidence,
        a.verified_igdb_id, a.rom_igdb_id, p.id AS copy_id, p.game_id,
        rp.ra_id AS console, t.platform_id AS ra_console,
        bool_subset.is_subset,
        count(*) OVER(PARTITION BY a.romm_connection_id,a.rom_id,bool_subset.is_subset) AS alternatives
 FROM retro_ra_candidates a
 JOIN retro_titles t ON t.connection_id=a.connection_id AND t.external_id=a.ra_id
 JOIN retro_ra_progress progress ON progress.connection_id=t.connection_id AND progress.external_id=t.external_id
 CROSS JOIN LATERAL (SELECT `+subsetSQL+` AS is_subset) bool_subset
 JOIN retro_titles r ON r.connection_id=a.romm_connection_id AND r.external_id=a.rom_id
 JOIN retro_platforms rp ON rp.connection_id=r.connection_id AND rp.external_id=r.platform_id
 LEFT JOIN retro_links l ON l.connection_id=r.connection_id AND l.external_id=r.external_id
 LEFT JOIN retro_copies p ON p.user_id=a.user_id AND p.id=l.user_game_platform_id
   AND p.platform=rp.platform AND p.game_id=a.verified_igdb_id
 WHERE a.user_id=? AND coalesce(l.match_method,'') NOT IN ('excluded','ancillary')
 ), resolved AS (
 SELECT connection_id,ra_id,min(game_id) AS game,min(copy_id) AS target,
 CASE WHEN bool_or(conflict OR alternatives>1 OR (rom_igdb_id IS NOT NULL AND
                verified_igdb_id IS NOT NULL AND rom_igdb_id<>verified_igdb_id))
            OR count(DISTINCT copy_id)>1 OR count(DISTINCT rom_igdb_id)>1 THEN 'conflict'
      WHEN bool_or(is_subset) THEN 'pending'
      WHEN count(copy_id)=count(*) AND bool_and(console IS NOT NULL AND console=ra_console)
           AND count(DISTINCT coalesce(rom_igdb_id,verified_igdb_id))=1 THEN 'matched'
      ELSE 'pending' END AS state,
 CASE WHEN bool_or(evidence='ra_id') THEN 'ra_id' ELSE 'ra_hash' END AS method
 FROM evidence GROUP BY connection_id,ra_id
 )
 INSERT INTO retro_links AS previous(connection_id,external_id,igdb_id,user_game_platform_id,match_state,match_method)
 SELECT t.connection_id,t.external_id,CASE WHEN r.state='matched' THEN r.game END,
        CASE WHEN r.state='matched' THEN r.target END,coalesce(r.state,'pending'),
        CASE WHEN `+subsetSQL+` THEN 'subset' ELSE coalesce(r.method,'none') END
 FROM retro_connections c JOIN retro_titles t ON t.connection_id=c.id
 LEFT JOIN resolved r ON r.connection_id=c.id AND r.ra_id=t.external_id
 WHERE c.user_id=? AND c.provider='retroachievements'
 ON CONFLICT(connection_id,external_id) DO UPDATE SET igdb_id=EXCLUDED.igdb_id,
 user_game_platform_id=EXCLUDED.user_game_platform_id,match_state=EXCLUDED.match_state,match_method=EXCLUDED.match_method
 WHERE previous.decided_at IS NULL`, user, user).Exec(ctx)
	if err != nil {
		return err
	}

	// Never assign two RA sets to one copy or select a winner by import order.
	_, err = tx.NewRaw(`WITH collisions AS (
 SELECT l.user_game_platform_id AS target FROM retro_links l JOIN retro_connections c ON c.id=l.connection_id
 WHERE c.user_id=? AND c.provider='retroachievements' AND l.match_state='matched'
 GROUP BY l.user_game_platform_id HAVING count(*)>1)
 UPDATE retro_links l SET match_state='conflict',user_game_platform_id=NULL,igdb_id=NULL
 FROM retro_connections c,collisions x WHERE c.id=l.connection_id AND c.user_id=?
 AND c.provider='retroachievements' AND l.user_game_platform_id=x.target AND l.decided_at IS NULL`, user, user).Exec(ctx)
	if err != nil {
		return err
	}
	return usergame.ProjectRetro(ctx, tx, user)
}

type Decision struct {
	Provider   string `json:"provider"`
	ExternalID int64  `json:"external_id"`
	Copy       string `json:"user_game_platform_id"`
	Exclude    bool   `json:"exclude"`
	CreateIGDB int    `json:"create_igdb_id"`
	Storefront string `json:"storefront"`
}

// Decide binds an existing copy, or explicitly excludes a source. The raw
// identifiers remain intact for subsequent reviews and reverse corrections.
func Decide(ctx context.Context, db *bun.DB, user string, d Decision) error {
	return (Service{DB: db}).Decide(ctx, user, d)
}

func (s Service) Decide(ctx context.Context, user string, d Decision) error {
	if (d.Provider != "romm" && d.Provider != "retroachievements") || d.ExternalID <= 0 || d.CreateIGDB < 0 || d.CreateIGDB > 2147483647 {
		return ErrAssociation
	}
	var md *igdb.GameMetadata
	if d.CreateIGDB != 0 {
		if d.Exclude || d.Copy != "" || (d.Storefront != "physical" && (d.Provider != "romm" || d.Storefront != "romm")) {
			return ErrAssociation
		}
		var err error
		md, err = s.game(ctx, d.CreateIGDB)
		if err != nil {
			return err
		}
		if md == nil || md.IgdbID != d.CreateIGDB || md.Title == "" || len(md.PlatformIDs) == 0 {
			return ErrAssociation
		}
	} else if d.Storefront != "" || d.Exclude != (d.Copy == "") {
		return ErrAssociation
	}
	return s.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockLibrary(ctx, tx, user); err != nil {
			return err
		}
		if md != nil {
			copyID, err := createCopy(ctx, tx, user, d, md)
			if err != nil {
				return err
			}
			d.Copy = copyID
		}
		var connection string
		var game int
		err := tx.NewRaw(`SELECT t.connection_id,coalesce(p.game_id,0)
 FROM retro_connections c JOIN retro_titles t ON t.connection_id=c.id
 JOIN retro_platforms rp ON rp.connection_id=c.id AND rp.external_id=t.platform_id
 LEFT JOIN retro_copies p ON p.user_id=c.user_id AND p.id=?
 WHERE c.user_id=? AND c.provider=? AND t.external_id=?
 AND (? OR (p.id IS NOT NULL AND (
   (c.provider='romm' AND rp.platform=p.platform AND (t.igdb_id IS NULL OR t.igdb_id=p.game_id) AND NOT EXISTS (
      SELECT 1 FROM retro_links a WHERE a.connection_id=c.id AND a.external_id=t.external_id AND a.match_method='ancillary')) OR
   (c.provider='retroachievements' AND NOT (t.external_id=7212 AND p.game_id=1520) AND EXISTS(
      SELECT 1 FROM retro_connections m JOIN retro_platforms mp ON mp.connection_id=m.id
      WHERE m.user_id=c.user_id AND m.provider='romm' AND mp.platform=p.platform AND mp.ra_id=t.platform_id
   ) AND NOT EXISTS(
      SELECT 1 FROM retro_links other WHERE other.connection_id=c.id AND other.external_id<>t.external_id
      AND other.user_game_platform_id=p.id AND (other.match_method='manual' OR other.match_state='matched')
   ) AND NOT EXISTS (
      SELECT 1 FROM retro_ra_candidates a WHERE a.connection_id=c.id AND a.ra_id=t.external_id
      AND NOT a.conflict AND a.verified_igdb_id<>p.game_id
      AND NOT (t.external_id=7212 AND a.verified_igdb_id=1520)
      AND NOT EXISTS (SELECT 1 FROM retro_ra_candidates disputed
        WHERE disputed.connection_id=c.id AND disputed.ra_id=t.external_id AND disputed.conflict)
   )))))`, d.Copy, user, d.Provider, d.ExternalID, d.Exclude).Scan(ctx, &connection, &game)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAssociation
		}
		if err != nil {
			return err
		}
		state, method := "matched", "manual"
		if d.Exclude {
			state, method = "pending", "excluded"
		}
		// Invalidate an in-flight plan that may still use this source as evidence.
		if d.Provider == "romm" {
			if _, err = tx.NewRaw("UPDATE retro_connections SET revision=revision+1 WHERE id=?", connection).Exec(ctx); err != nil {
				return err
			}
		}
		_, err = tx.NewRaw(`INSERT INTO retro_links(connection_id,external_id,igdb_id,user_game_platform_id,match_state,match_method,decided_at)
 VALUES(?,?,NULLIF(?,0),NULLIF(?,''),?,?,now())
 ON CONFLICT(connection_id,external_id) DO UPDATE SET igdb_id=EXCLUDED.igdb_id,
 user_game_platform_id=EXCLUDED.user_game_platform_id,match_state=EXCLUDED.match_state,
 match_method=EXCLUDED.match_method,decided_at=now()`, connection, d.ExternalID, game, d.Copy, state, method).Exec(ctx)
		if err != nil {
			return err
		}
		return reconcile(ctx, tx, user)
	})
}
