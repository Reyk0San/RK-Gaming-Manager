package nintendoimport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/uptrace/bun"
)

type Catalog interface {
	SearchGames(context.Context, string, int, []int) ([]igdb.GameMetadata, error)
	GetGameByID(context.Context, int) (*igdb.GameMetadata, error)
}

var igdbPlatforms = map[string]int{"nintendo-3ds": 37, "nintendo-wii-u": 41, "nintendo-switch": 130, "nintendo-switch-2": 508}

type Service struct {
	DB      *bun.DB
	Catalog Catalog
	Enqueue func(context.Context, int32) error
}

type Choice struct {
	Include *bool `json:"include,omitempty"`
	IGDB    int   `json:"igdb_id,omitempty"`
	// An explicit storefront is required for library acquisition.
	Storefront string `json:"storefront,omitempty"`
}
type Request struct {
	Document json.RawMessage   `json:"document,omitempty"`
	Games    string            `json:"games_csv,omitempty"`
	Daily    string            `json:"daily_csv,omitempty"`
	Choices  map[string]Choice `json:"choices,omitempty"`
}
type Item struct {
	Record
	Included bool   `json:"included"`
	Slug     string `json:"platform"`
	Blocked  string `json:"projection_blocked,omitempty"`
}
type Result struct {
	Profile string         `json:"profile_key"`
	Items   []Item         `json:"activities"`
	Counts  map[string]int `json:"counts"`
	Pending []int          `json:"metadata_pending,omitempty"`
}

func (s Service) Candidates(ctx context.Context, slug, title string) ([]igdb.GameMetadata, error) {
	platform := igdbPlatforms[slug]
	if platform == 0 || strings.TrimSpace(title) == "" || len(title) > 500 {
		return nil, ErrInvalid
	}
	if s.Catalog == nil {
		return nil, igdb.ErrIGDBNotConfigured
	}
	hits, err := s.Catalog.SearchGames(ctx, title, 10, []int{platform})
	if err != nil {
		return nil, err
	}
	out := []igdb.GameMetadata{}
	for _, h := range hits {
		if slices.Contains(h.PlatformIDs, platform) {
			out = append(out, h)
		}
	}
	return out, nil
}

// Verify selected IDs against the catalog before taking transaction locks.
// Importing activities alone works without IGDB credentials.
func (s Service) verify(ctx context.Context, doc Document, choices map[string]Choice) (map[int]string, error) {
	titles := map[int]string{}
	seen := 0
	for _, a := range doc.Activities {
		c, ok := choices[a.Key]
		if !ok {
			continue
		}
		seen++
		if c.Storefront != "" && (c.IGDB == 0 || c.Storefront != "physical" && (c.Storefront != "nintendo-eshop" || a.Slug() == "nintendo-3ds")) {
			return nil, ErrInvalid
		}
		if c.IGDB == 0 {
			continue
		}
		if c.IGDB < 0 || c.IGDB > math.MaxInt32 || a.Kind != "game" || c.Include != nil && !*c.Include {
			return nil, ErrInvalid
		}
		if s.Catalog == nil {
			return nil, igdb.ErrIGDBNotConfigured
		}
		game, err := s.Catalog.GetGameByID(ctx, c.IGDB)
		if errors.Is(err, igdb.ErrGameNotFound) {
			return nil, ErrInvalid
		}
		if err != nil {
			return nil, err
		}
		if game == nil || game.IgdbID != c.IGDB || !slices.Contains(game.PlatformIDs, igdbPlatforms[a.Slug()]) {
			return nil, ErrInvalid
		}
		titles[c.IGDB] = game.Title
	}
	if seen != len(choices) {
		return nil, ErrInvalid
	}
	return titles, nil
}

func (s Service) Import(ctx context.Context, user string, in Request, confirm bool) (Result, error) {
	doc, err := Read(in.Document, in.Games, in.Daily)
	if err != nil {
		return Result{}, err
	}
	titles, err := s.verify(ctx, doc, in.Choices)
	if err != nil {
		return Result{}, err
	}
	out := Result{Profile: doc.Profile, Counts: map[string]int{}}
	enrich := map[int]bool{}
	err = s.DB.RunInTx(ctx, &sql.TxOptions{ReadOnly: !confirm}, func(ctx context.Context, tx bun.Tx) error {
		// Serialize even the first two confirmations of an unseen profile.
		if confirm {
			var owner string
			if err := tx.NewRaw("SELECT id FROM users WHERE id=? FOR NO KEY UPDATE", user).Scan(ctx, &owner); err != nil {
				return err
			}
		}
		history, err := History(ctx, tx, user, doc.Profile, "")
		if err != nil {
			return err
		}
		saved := map[string]Record{}
		for _, r := range history {
			saved[r.Key] = r
		}
		for _, a := range doc.Activities {
			choice := in.Choices[a.Key]
			old := saved[a.Key]
			item := Item{Record: Record{Identity: a.Identity, Profile: doc.Profile}, Included: a.Kind == "game", Slug: a.Slug()}
			if choice.Include != nil {
				item.Included = *choice.Include
			}
			if !item.Included {
				out.Counts["excluded"]++
				out.Items = append(out.Items, item)
				continue
			}
			if old.ID != "" {
				if old.Slug() != a.Slug() || old.Kind != a.Kind || old.Platform != a.Platform || old.Group != a.Group || old.External != a.External || old.Original != a.Original || old.PlayedOn != a.PlayedOn ||
					(choice.IGDB != 0 && old.IGDB != 0 && choice.IGDB != old.IGDB) {
					return ErrConflict
				}
				item.Record = old
				item.Revisions = nil
			}
			if choice.IGDB != 0 {
				item.IGDB = choice.IGDB
			}
			hours := item.plan(a, old, len(in.Document) == 0, out.Counts)
			if choice.Storefront != "" {
				if err := item.reviewLink(ctx, tx, user, choice.Storefront); err != nil {
					return err
				}
			}
			if confirm {
				if err := item.apply(ctx, tx, user, old, choice, titles[item.IGDB], hours, enrich); err != nil {
					return err
				}
			}
			out.Items = append(out.Items, item)
		}
		return nil
	})
	if errors.Is(err, usergame.ErrConflict) {
		return Result{}, ErrConflict
	}
	if err != nil {
		return Result{}, err
	}
	for id := range enrich {
		if id <= 0 || id > math.MaxInt32 || s.Enqueue == nil || s.Enqueue(ctx, int32(id)) != nil {
			out.Pending = append(out.Pending, id)
		}
	}
	return out, nil
}

// plan is shared by preview and confirmation. Daily observations are never
// summed into an effective total, including when a partial file omits it.
func (item *Item) plan(a Activity, old Record, csv bool, counts map[string]int) *float64 {
	var total *Observation
	prior := map[string][]Revision{}
	for _, v := range old.Revisions {
		o := v.Observation
		prior[o.Day] = append(prior[o.Day], v)
		if o.Day == "" && v.State == "active" {
			total = &o
		}
	}
	observations := a.Daily
	if a.Total != nil {
		observations = append([]Observation{*a.Total}, a.Daily...)
	}
	for _, o := range observations {
		v := classify(prior[o.Day], o, csv)
		if o.Day == "" && v.State == "active" {
			total = &o
		}
		item.Revisions = append(item.Revisions, v)
		counts[v.Outcome]++
	}
	var hours *float64
	switch {
	case a.Group != "" || a.Game != "" && a.Game != a.Platform || a.Original != "" && a.Original != a.Platform || a.PlayedOn != "" && a.PlayedOn != a.Platform:
		item.Blocked = "continuity"
	case total == nil || total.Duration.Precision != "exact":
		item.Blocked = "no_exact_total"
	default:
		h := float64(*total.Duration.Minutes) / 60
		hours = &h
	}

	return hours
}

// Check the requested copy even on the first preview, before a Nintendo
// record exists. An existing manual zero must be visible to the caller.
func (item *Item) reviewLink(ctx context.Context, tx bun.Tx, user, store string) error {
	var id, other string
	err := tx.NewRaw(`SELECT p.id, COALESCE(a.id::text,''), m.hours_played, p.hours_played
 FROM user_games g JOIN user_game_platforms p ON p.user_game_id=g.id
 LEFT JOIN nintendo_activities a ON a.platform_id=p.id
 LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=p.id
 WHERE g.user_id=? AND g.game_id=? AND p.platform=? AND p.storefront=?`, user, item.IGDB, item.Slug, store).Scan(ctx, &id, &other, &item.Manual, &item.Effective)
	if errors.Is(err, sql.ErrNoRows) {
		if item.PlatformID != "" {
			return ErrConflict
		}
		return nil
	}
	if err != nil {
		return err
	}
	if other != "" && other != item.ID || item.PlatformID != "" && item.PlatformID != id {
		return ErrConflict
	}
	return nil
}

func (item *Item) apply(ctx context.Context, tx bun.Tx, user string, old Record, choice Choice, title string, hours *float64, enrich map[int]bool) error {
	var err error
	if err = saveRecord(ctx, tx, user, &item.Record); err != nil {
		return err
	}
	if choice.Storefront != "" && item.PlatformID == "" {
		if _, err = tx.NewRaw("INSERT INTO games(id,title) VALUES(?,?) ON CONFLICT(id) DO NOTHING", item.IGDB, title).Exec(ctx); err != nil {
			return err
		}
		item.PlatformID, _, err = usergame.PreparePlatformLink(ctx, tx, user, item.IGDB, item.Slug, choice.Storefront, "owned")
		if err != nil {
			return err
		}
		enrich[item.IGDB] = true
	}
	if item.IGDB != old.IGDB || item.PlatformID != old.PlatformID {
		var taken bool
		if err = tx.NewRaw("SELECT EXISTS(SELECT 1 FROM nintendo_activities WHERE platform_id=? AND id<>?)", item.PlatformID, item.ID).Scan(ctx, &taken); err != nil {
			return err
		}
		if taken {
			return ErrConflict
		}
		if _, err = tx.NewRaw("UPDATE nintendo_activities SET igdb_id=?,platform_id=NULLIF(?,'') WHERE id=?", item.IGDB, item.PlatformID, item.ID).Exec(ctx); err != nil {
			return err
		}
	}
	if item.PlatformID != "" {
		if err = usergame.ProjectNintendo(ctx, tx, user, item.ID, item.PlatformID, item.Slug, item.IGDB, hours); err != nil {
			return err
		}
		if err = tx.NewRaw(`SELECT m.hours_played,p.hours_played FROM user_game_platforms p LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=p.id WHERE p.id=?`, item.PlatformID).Scan(ctx, &item.Manual, &item.Effective); err != nil {
			return err
		}
	}

	return nil
}
