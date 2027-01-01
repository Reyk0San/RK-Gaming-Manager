package retro

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/services/romm"
	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/uptrace/bun"
)

func persist(ctx context.Context, tx bun.Tx, c connection, s romm.Snapshot, p plan) error {
	for _, v := range s.Platforms {
		if _, err := tx.NewRaw(`INSERT INTO retro_platforms(connection_id,external_id,slug,igdb_id,ra_id,platform)
 VALUES(?,?,?,NULLIF(?,0),NULLIF(?,0),NULLIF(?,''))
 ON CONFLICT(connection_id,external_id) DO UPDATE SET slug=EXCLUDED.slug,igdb_id=EXCLUDED.igdb_id,
 ra_id=CASE WHEN retro_platforms.platform=EXCLUDED.platform THEN coalesce(EXCLUDED.ra_id,retro_platforms.ra_id) ELSE EXCLUDED.ra_id END,
 platform=EXCLUDED.platform`,
			c.ID, v.ID, v.Slug, v.IGDB, v.RA, p.Platforms[v.ID]).Exec(ctx); err != nil {
			return err
		}
	}
	// Empty responses are not proof that the user removed their library.
	if len(s.ROMs) == 0 {
		var previous bool
		if err := tx.NewRaw("SELECT EXISTS(SELECT 1 FROM retro_titles WHERE connection_id=?)", c.ID).Scan(ctx, &previous); err != nil {
			return err
		}
		if previous {
			return romm.ErrPartial
		}
	}
	for _, r := range s.ROMs {
		if err := saveTitle(ctx, tx, c, r, p.Matches[r.ID]); err != nil {
			return err
		}
	}
	if _, err := tx.NewRaw("UPDATE retro_titles SET available=false WHERE connection_id=? AND last_seen_at<now() AND available", c.ID).Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.NewRaw("DELETE FROM retro_collection_memberships WHERE connection_id=?", c.ID).Exec(ctx); err != nil {
		return err
	}
	for _, collection := range s.Collections {
		if collection.Owner != c.ExternalAccountID {
			continue
		}
		for _, id := range collection.ROMs {
			if _, ok := p.Matches[id]; !ok {
				continue
			}
			if _, err := tx.NewRaw(`INSERT INTO retro_collection_memberships VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, c.ID, collection.ID, collection.Name, id).Exec(ctx); err != nil {
				return err
			}
		}
	}
	if !s.SessionsAvailable {
		return reconcile(ctx, tx, c.UserID)
	}
	for _, v := range s.Sessions {
		if _, err := tx.NewRaw(`INSERT INTO retro_events(connection_id,external_event_key,external_rom_id,device_id,started_at,ended_at,duration_ms,source_updated_at)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(connection_id,external_event_key) DO UPDATE SET
 external_rom_id=EXCLUDED.external_rom_id,device_id=EXCLUDED.device_id,started_at=EXCLUDED.started_at,
 ended_at=EXCLUDED.ended_at,duration_ms=EXCLUDED.duration_ms,source_updated_at=EXCLUDED.source_updated_at
 WHERE retro_events.source_updated_at<EXCLUDED.source_updated_at`, c.ID, fmt.Sprintf("session:%d", v.ID), v.ROM, v.Device, v.Start, v.End, v.Milliseconds, v.Updated).Exec(ctx); err != nil {
			return err
		}
	}
	return reconcile(ctx, tx, c.UserID)
}

func saveTitle(ctx context.Context, tx bun.Tx, c connection, r romm.ROM, m match) error {
	name := r.Name
	if name == "" {
		name = r.File
	}
	// RomM defaults completion to zero even without a progress entry.
	// Keep the original value in observations. Classify this snapshot separately.
	state := "absent"
	if r.User != nil && r.User.Completion != nil {
		state = "reported"
		switch string(r.User.Completion) {
		case "null":
			state = "null"
		case "0":
			state = "ambiguous_zero"
			// No provider flag distinguishes a deliberate zero from the default.
		}
	}
	variant, err := json.Marshal(map[string]any{"completion_state": state, "file": r.File, "regions": r.Regions, "languages": r.Languages, "revision": r.Revision, "version": r.Version})
	if err != nil {
		return err
	}
	_, err = tx.NewRaw(`INSERT INTO retro_titles(connection_id,external_id,platform_id,title,igdb_id,ra_id,ra_hash,variant_data)
 VALUES(?,?,?,?,NULLIF(?,0),NULLIF(?,0),NULLIF(?,''),?::jsonb)
 ON CONFLICT(connection_id,external_id) DO UPDATE SET title=EXCLUDED.title,platform_id=EXCLUDED.platform_id,
 igdb_id=EXCLUDED.igdb_id,ra_id=EXCLUDED.ra_id,ra_hash=EXCLUDED.ra_hash,variant_data=EXCLUDED.variant_data,
 available=true,last_seen_at=now()`, c.ID, r.ID, r.Platform, name, r.IGDB, r.RA, r.Hash, string(variant)).Exec(ctx)
	if err != nil {
		return err
	}
	if err = link(ctx, tx, c, r, m); err != nil {
		return err
	}
	if r.User == nil {
		return nil
	}
	for metric, value := range map[string]json.RawMessage{"completion": r.User.Completion, "last_played": r.User.LastPlayed, "status": r.User.Status} {
		if value == nil {
			continue
		}
		if string(value) != "null" {
			switch metric {
			case "completion":
				var n int
				if json.Unmarshal(value, &n) != nil || n < 0 || n > 100 {
					return romm.ErrPartial
				}
			case "last_played":
				var instant time.Time
				if json.Unmarshal(value, &instant) != nil {
					return romm.ErrPartial
				}
			}
		}
		if err = observe(ctx, tx, c.ID, r.ID, metric, value); err != nil {
			return err
		}
	}
	return nil
}

func observe(ctx context.Context, tx bun.Tx, connection string, title int, metric string, value []byte) error {
	if _, err := tx.NewRaw(`UPDATE retro_observations SET superseded_at=now()
 WHERE connection_id=? AND external_id=? AND metric=? AND superseded_at IS NULL AND value<>?::jsonb`, connection, title, metric, string(value)).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewRaw(`INSERT INTO retro_observations(connection_id,external_id,metric,value)
 VALUES(?,?,?,?::jsonb) ON CONFLICT DO NOTHING`, connection, title, metric, string(value)).Exec(ctx)
	return err
}

func link(ctx context.Context, tx bun.Tx, c connection, r romm.ROM, m match) error {
	var oldGame int
	var oldCopy string
	var decided bool
	err := tx.NewRaw(`SELECT COALESCE(igdb_id,0),COALESCE(user_game_platform_id,''),decided_at IS NOT NULL FROM retro_links
 WHERE connection_id=? AND external_id=?`, c.ID, r.ID).Scan(ctx, &oldGame, &oldCopy, &decided)
	if err == nil && decided {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if m.Method == "ancillary" {
		// Retire legacy automatic links, keeping the raw file and observations.
		oldCopy, oldGame = "", 0
	}
	if oldGame > 0 && oldGame != m.Game {
		m.State = "conflict"
	}
	var copyID string
	if m.State == "matched" {
		var copies []struct {
			ID, Store  string
			Compatible bool
		}
		if err = tx.NewRaw(`SELECT p.id,COALESCE(p.storefront,'') AS store,
 EXISTS(SELECT 1 FROM retro_copies rc WHERE rc.id=p.id) AS compatible
 FROM user_game_platforms p JOIN user_games g ON g.id=p.user_game_id
 WHERE g.user_id=? AND g.game_id=? AND p.platform=? ORDER BY p.id FOR UPDATE OF g,p`, c.UserID, m.Game, m.Platform).Scan(ctx, &copies); err != nil {
			return err
		}
		for _, v := range copies {
			if v.Store == m.Store {
				if copyID != "" || !v.Compatible {
					m.State = "conflict"
					break
				}
				copyID = v.ID
			}
		}
		if copyID == "" && len(copies) == 1 && copies[0].Compatible && m.Store == "romm" && copies[0].Store != "physical" {
			copyID = copies[0].ID
		}
		if oldCopy != "" && copyID != oldCopy {
			m.State = "conflict"
		}
		if copyID == "" && len(copies) > 0 && m.Store != "physical" {
			m.State = "conflict"
		}
		if m.State == "matched" && copyID == "" {
			if _, err = tx.NewRaw("INSERT INTO games(id,title,igdb_platform_ids) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", m.Game, m.Title, igdb.EncodePlatformIDs(m.Systems)).Exec(ctx); err != nil {
				return err
			}
			copyID, _, err = usergame.PreparePlatformLink(ctx, tx, c.UserID, m.Game, m.Platform, m.Store, "owned")
			if err != nil {
				return err
			}
		}
	}
	if m.State != "matched" {
		copyID = oldCopy
		m.Game = oldGame
	}
	_, err = tx.NewRaw(`INSERT INTO retro_links(connection_id,external_id,igdb_id,user_game_platform_id,match_state,match_method)
 VALUES(?,?,NULLIF(?,0),NULLIF(?,''),?,?)
 ON CONFLICT(connection_id,external_id) DO UPDATE SET igdb_id=EXCLUDED.igdb_id,user_game_platform_id=EXCLUDED.user_game_platform_id,
 match_state=EXCLUDED.match_state,match_method=EXCLUDED.match_method`, c.ID, r.ID, m.Game, copyID, m.State, m.Method).Exec(ctx)
	return err
}
