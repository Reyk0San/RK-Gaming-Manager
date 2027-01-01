package retro

import (
	"context"
	"slices"
	"strings"

	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/uptrace/bun"
)

// Called only after the user confirms an IGDB id and acquisition type.
// Never guess between console mappings, editions or existing copies.
func createCopy(ctx context.Context, tx bun.Tx, user string, d Decision, md *igdb.GameMetadata) (string, error) {
	var options []struct {
		Platform string
		System   int
	}
	if err := tx.NewRaw(`SELECT DISTINCT mp.platform,s.igdb_platform_id AS system
 FROM retro_connections c JOIN retro_titles t ON t.connection_id=c.id
 JOIN retro_connections m ON m.user_id=c.user_id AND m.provider='romm'
 JOIN retro_platforms mp ON mp.connection_id=m.id
 JOIN platforms s ON s.name=mp.platform
 WHERE c.user_id=? AND c.provider=? AND t.external_id=? AND t.available
 AND NOT EXISTS (SELECT 1 FROM retro_links l WHERE l.connection_id=c.id AND l.external_id=t.external_id
    AND (l.match_state='matched' OR l.match_method='ancillary'))
 AND ((c.provider='romm' AND mp.external_id=t.platform_id AND (t.igdb_id IS NULL OR t.igdb_id=?))
 OR (c.provider='retroachievements' AND mp.ra_id=t.platform_id AND NOT `+subsetSQL+`))`,
		user, d.Provider, d.ExternalID, d.CreateIGDB).Scan(ctx, &options); err != nil {
		return "", err
	}
	var platform string
	for _, o := range options {
		if slices.Contains(md.PlatformIDs, o.System) {
			if platform != "" {
				return "", ErrAssociation
			}
			platform = o.Platform
		}
	}
	if platform == "" || strings.TrimSpace(md.Title) == "" {
		return "", ErrAssociation
	}
	var exists bool
	if err := tx.NewRaw(`SELECT EXISTS(SELECT 1 FROM user_games g JOIN user_game_platforms p ON p.user_game_id=g.id
 WHERE g.user_id=? AND g.game_id=? AND p.platform=?)`, user, d.CreateIGDB, platform).Scan(ctx, &exists); err != nil {
		return "", err
	}
	if exists {
		return "", ErrAssociation
	}
	if _, err := tx.NewRaw("INSERT INTO games(id,title,igdb_platform_ids) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", d.CreateIGDB, md.Title, igdb.EncodePlatformIDs(md.PlatformIDs)).Exec(ctx); err != nil {
		return "", err
	}
	id, created, err := usergame.PreparePlatformLink(ctx, tx, user, d.CreateIGDB, platform, d.Storefront, "owned")
	if err != nil {
		return "", err
	}
	if !created {
		return "", ErrAssociation
	}
	return id, nil
}
