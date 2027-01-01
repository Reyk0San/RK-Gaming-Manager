package tasks

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Scope discovery to the syncing user. Only a verified, current copy can
// schedule global catalog work. Variants share a single River job per IGDB ID.
const retroCatalog = ` FROM retro_connections c
 JOIN retro_links l ON l.connection_id=c.id AND l.match_state='matched'
 JOIN retro_titles t ON t.connection_id=c.id AND t.external_id=l.external_id AND t.available
 JOIN retro_copies p ON p.user_id=c.user_id AND p.id=l.user_game_platform_id AND p.game_id=l.igdb_id
 JOIN platforms s ON s.name=p.platform AND s.igdb_platform_id>0
 JOIN games g ON g.id=p.game_id
 WHERE c.provider='romm' AND g.id>0 AND
 (NULLIF(g.description,'') IS NULL OR NULLIF(g.genre,'') IS NULL OR NULLIF(g.developer,'') IS NULL
 OR NULLIF(g.publisher,'') IS NULL OR g.release_date IS NULL OR NULLIF(g.cover_art_url,'') IS NULL)`

func (w *RomMWorker) queueMissing(ctx context.Context, user string) error {
	var ids []int32
	if err := w.Service.DB.NewRaw("SELECT DISTINCT g.id"+retroCatalog+" AND c.user_id=? ORDER BY g.id", user).Scan(ctx, &ids); err != nil {
		return err
	}
	for _, id := range ids {
		if err := w.EnqueueMetadata(ctx, MetadataFetchArgs{GameID: id, Retro: true}); err != nil {
			return err
		}
	}
	return nil
}

var retroCoverID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

// A routine RomM sync may fill gaps but must never overwrite edits. Recheck
// eligibility after queueing and use the current values at UPDATE time.
func (w *MetadataFetchWorker) fillRetro(ctx context.Context, id int32) error {
	type target struct {
		System  int
		Missing bool
	}
	var rows []target
	if err := w.DB.NewRaw("SELECT DISTINCT s.igdb_platform_id AS system, NULLIF(g.cover_art_url,'') IS NULL AS missing"+retroCatalog+" AND g.id=?", id).Scan(ctx, &rows); err != nil || len(rows) == 0 {
		return err
	}
	md, err := w.IGDBClient.GetGameByID(ctx, int(id))
	if err != nil {
		return err
	}
	if md.IgdbID != int(id) || strings.TrimSpace(md.Title) == "" || !slices.ContainsFunc(rows, func(row target) bool { return slices.Contains(md.PlatformIDs, row.System) }) {
		return fmt.Errorf("incompatible IGDB metadata for game %d", id)
	}
	var cover *string
	if rows[0].Missing && md.CoverImageID != "" {
		if !retroCoverID.MatchString(md.CoverImageID) {
			return fmt.Errorf("invalid IGDB cover id for game %d", id)
		}
		url, e := w.IGDBClient.DownloadCoverArt(ctx, md.CoverImageID, w.StoragePath)
		if e != nil {
			err = e
		} else if url != "" {
			cover = &url
		}
	}
	var release *time.Time
	if md.ReleaseDate != nil {
		if date, e := time.Parse("2006-01-02", *md.ReleaseDate); e == nil {
			release = &date
		}
	}
	_, dbErr := w.DB.NewRaw(`UPDATE games AS g SET
 description=COALESCE(NULLIF(g.description,''),v.description,g.description),
 genre=COALESCE(NULLIF(g.genre,''),v.genre,g.genre),
 developer=COALESCE(NULLIF(g.developer,''),v.developer,g.developer),
 publisher=COALESCE(NULLIF(g.publisher,''),v.publisher,g.publisher),
 release_date=COALESCE(g.release_date,v.released),
 cover_art_url=COALESCE(NULLIF(g.cover_art_url,''),v.cover,g.cover_art_url),
 last_updated=now()
 FROM (VALUES (?::text,?::text,?::text,?::text,?::date,?::text)) v(description,genre,developer,publisher,released,cover)
 WHERE g.id=? AND (
 (NULLIF(g.description,'') IS NULL AND v.description IS NOT NULL) OR
 (NULLIF(g.genre,'') IS NULL AND v.genre IS NOT NULL) OR
 (NULLIF(g.developer,'') IS NULL AND v.developer IS NOT NULL) OR
 (NULLIF(g.publisher,'') IS NULL AND v.publisher IS NOT NULL) OR
 (g.release_date IS NULL AND v.released IS NOT NULL) OR
 (NULLIF(g.cover_art_url,'') IS NULL AND v.cover IS NOT NULL))`, metadataText(md.Description), metadataText(md.Genre), metadataText(md.Developer), metadataText(md.Publisher), release, cover, id).Exec(ctx)
	if dbErr != nil {
		return dbErr
	}
	return err
}
