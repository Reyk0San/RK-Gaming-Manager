package retro

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/services/romm"
)

type match struct {
	Systems                               []int
	Game                                  int
	Platform, Title, Store, State, Method string
}

type plan struct {
	Platforms map[int]string
	Matches   map[int]match
}

var systems = map[string]int{
	"nes": 18, "snes": 19, "gb": 33, "gbc": 22, "gba": 24, "n64": 4, "ngc": 21, "nds": 20, "n3ds": 37,
	"wii": 5, "wiiu": 41, "switch": 130, "genesis": 29, "megadrive": 29, "dc": 23, "ps": 7, "ps2": 8,
	"sms": 64, "gamegear": 35, "saturn": 32, "sega32": 30, "segacd": 78, "sfam": 58,
	"neo-geo-pocket": 119, "neo-geo-pocket-color": 120, "neogeoaes": 80,
	"genesis-slash-megadrive": 29, "ns2": 508, "switch-2": 508, "3ds": 37,
	"psx": 7, "ps3": 9, "ps4": 48, "ps5": 167, "psp": 38, "psvita": 46,
	"xbox": 11, "xbox360": 12, "xboxone": 49, "series-x-s": 169,
}

func platformID(p romm.Platform) int {
	slug := strings.ToLower(strings.TrimSpace(p.Slug))
	switch slug {
	case "firmware", "roms", "emulation":
		return 0
	}
	fallback := systems[slug]
	if p.IGDB <= 0 {
		return fallback
	}
	if fallback != 0 && fallback != p.IGDB {
		return 0
	}
	return p.IGDB
}

// Only known sidecars are withheld. A directory, a disc image or an unknown
// suffix is not evidence that a title is unplayable.
func ancillary(file string) bool {
	switch strings.ToLower(path.Ext(strings.TrimSpace(file))) {
	case ".sav", ".srm", ".rtc", ".state", ".ss0", ".ips", ".bps", ".ups":
		return true
	}
	return false
}

// A provider parent is authoritative. A labelled subset without parent
// metadata is also held for review, never used to infer a positive identity.
const subsetSQL = `(coalesce(t.variant_data->>'parent_game_id','') ~ '^[1-9][0-9]*$'
 OR t.title ~* '\[subset([[:space:]]|[-:])')`

func (s Service) game(ctx context.Context, id int) (*igdb.GameMetadata, error) {
	var title, encoded string
	err := s.DB.NewRaw("SELECT title,COALESCE(igdb_platform_ids,'') FROM games WHERE id=?", id).Scan(ctx, &title, &encoded)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if ids, e := igdb.DecodePlatformIDs(encoded); e == nil && len(ids) > 0 {
		return &igdb.GameMetadata{IgdbID: id, Title: title, PlatformIDs: ids}, nil
	}
	if s.Catalog == nil || !s.Catalog.Configured() {
		return nil, nil
	}
	game, err := s.Catalog.GetGameByID(ctx, id)
	if errors.Is(err, igdb.ErrGameNotFound) {
		return nil, nil
	}
	return game, err
}

func (s Service) resolve(ctx context.Context, c connection, snap romm.Snapshot) (plan, error) {
	p := plan{Platforms: map[int]string{}, Matches: map[int]match{}}
	var known []struct {
		Name string
		IGDB int `bun:"igdb"`
	}
	if err := s.DB.NewRaw("SELECT name,igdb_platform_id AS igdb FROM platforms WHERE igdb_platform_id IS NOT NULL").Scan(ctx, &known); err != nil {
		return p, err
	}
	systemsByID := map[int][]string{}
	for _, v := range known {
		systemsByID[v.IGDB] = append(systemsByID[v.IGDB], v.Name)
	}
	ids := map[int]int{}
	for _, v := range snap.Platforms {
		id := platformID(v)
		ids[v.ID] = id
		if names := systemsByID[id]; id > 0 && len(names) == 1 {
			p.Platforms[v.ID] = names[0]
		}
	}
	physical := map[int]bool{}
	physicalFound := c.PhysicalCollectionID == 0
	for _, v := range snap.Collections {
		if v.Owner == c.ExternalAccountID && v.ID == c.PhysicalCollectionID {
			physicalFound = true
			for _, id := range v.ROMs {
				physical[id] = true
			}
		}
	}
	if !physicalFound {
		return p, romm.ErrPartial
	}
	// Do not let a local correction supply automatic evidence for a sibling.
	var decisions, subsets []int
	if err := s.DB.NewRaw("SELECT external_id FROM retro_links WHERE connection_id=? AND decided_at IS NOT NULL", c.ID).Scan(ctx, &decisions); err != nil {
		return p, err
	}
	if err := s.DB.NewRaw(`SELECT t.external_id FROM retro_titles t JOIN retro_connections c ON c.id=t.connection_id
 WHERE c.user_id=? AND c.provider='retroachievements' AND `+subsetSQL, c.UserID).Scan(ctx, &subsets); err != nil {
		return p, err
	}
	held, subsetIDs := map[int]bool{}, map[int]bool{}
	for _, id := range decisions {
		held[id] = true
	}
	for _, id := range subsets {
		subsetIDs[id] = true
	}

	// RA aliases are scoped to a system and this snapshot. Only verified IGDB
	// matches can supply evidence. A hash alone cannot identify a game.
	type alias struct{ System, RA int }
	type fingerprint struct {
		System int
		Hash   string
	}
	games := map[int]*igdb.GameMetadata{}
	byRA := map[alias]int{}
	hashes := map[fingerprint]int{}
	for _, r := range snap.ROMs {
		system := ids[r.Platform]
		m := match{Platform: p.Platforms[r.Platform], State: "pending", Method: "none", Store: "romm"}
		if physical[r.ID] {
			m.Store = "physical"
		}
		if ancillary(r.File) {
			m.Method = "ancillary"
		}
		if m.Method == "ancillary" || held[r.ID] {
			p.Matches[r.ID] = m
			continue
		}
		if r.RA > 0 && !subsetIDs[r.RA] && r.Hash != "" {
			record(hashes, fingerprint{system, strings.ToLower(r.Hash)}, r.RA)
		}
		if m.Platform != "" && r.IGDB > 0 {
			g, ok := games[r.IGDB]
			if !ok {
				var err error
				g, err = s.game(ctx, r.IGDB)
				if err != nil {
					return p, err
				}
				games[r.IGDB] = g
			}
			if g == nil {
				m.Method = "igdb_unavailable"
			} else {
				if g.IgdbID != r.IGDB || !slices.Contains(g.PlatformIDs, system) {
					m.State = "conflict"
				} else {
					m.Game, m.Title, m.Method, m.State = r.IGDB, g.Title, "igdb", "matched"
					// A stale HeartGold RA id on a verified SoulSilver ROM must
					// never become evidence for other variants.
					if r.RA > 0 && !subsetIDs[r.RA] && (r.RA != 7212 || r.IGDB != 1520) {
						record(byRA, alias{system, r.RA}, m.Game)
					}
				}
			}
		}
		p.Matches[r.ID] = m
	}
	type edition struct {
		Game     int
		Platform string
	}
	boxed := map[edition]bool{}
	for _, r := range snap.ROMs {
		m := p.Matches[r.ID]
		if m.Method == "ancillary" || held[r.ID] {
			continue
		}
		system := ids[r.Platform]
		ra := r.RA
		linked := hashes[fingerprint{system, strings.ToLower(r.Hash)}]
		if ra == 0 {
			ra = linked
		}
		game := byRA[alias{system, ra}]
		switch {
		case linked < 0 || game < 0 || (game > 0 && r.IGDB > 0 && r.IGDB != game):
			m.State = "conflict"
		case game > 0 && r.IGDB == 0 && m.Platform != "":
			m.Game, m.Title, m.State, m.Method = game, games[game].Title, "matched", "ra_id"
			if r.RA == 0 {
				m.Method = "ra_hash+ra_id"
			}
		}
		if m.State == "matched" {
			m.Systems = games[m.Game].PlatformIDs
			if m.Store == "physical" {
				boxed[edition{m.Game, m.Platform}] = true
			}
		}
		p.Matches[r.ID] = m
	}
	// If another variant is explicitly physical, leave the unmarked copy
	// for review instead of creating a second copy based on page order.
	for id, m := range p.Matches {
		if m.Store != "physical" && boxed[edition{m.Game, m.Platform}] {
			m.State = "conflict"
			p.Matches[id] = m
		}
	}
	return p, nil
}

// A conflicting identifier remains ambiguous regardless of traversal order.
func record[K comparable](index map[K]int, key K, value int) {
	if old, ok := index[key]; ok && old != value {
		index[key] = -1
		return
	}
	index[key] = value
}
