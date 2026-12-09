package xboxnetwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/uptrace/bun"
)

const matchKeySQL = `(jsonb_build_array(e.title,t.category,t.platforms,t.platform_conflict,e.source_metadata->>'product_id',e.source_metadata->>'release_year') || CASE WHEN t.category='unknown' THEN '["review_unknown"]'::jsonb ELSE '[]'::jsonb END)::text`

var demoName = regexp.MustCompile(`(?i)\bdemo\b`)
var previewName = regexp.MustCompile(`(?i)\bgame preview\b`)

func titleCategory(kind, sub, name string) string {
	switch strings.ToLower(kind) {
	case "application", "app", "non-game", "nongame":
		return "application"
	}
	switch strings.ToLower(sub) {
	case "application", "app", "non-game", "nongame":
		return "application"
	case "demo", "gamedemo":
		return "demo"
	case "gamepreview", "game_preview", "game preview":
		return "game_preview"
	}
	if demoName.MatchString(name) {
		return "demo"
	}
	if previewName.MatchString(name) {
		return "game_preview"
	}
	if strings.EqualFold(kind, "game") || strings.EqualFold(sub, "game") {
		return "game"
	}
	return "unknown"
}

// releaseYear accepts explicit provider dates only. Activity and unlock dates
// cannot establish the release year of a particular edition.
func releaseYear(date string) string {
	for _, layout := range []string{"2006-01-02", time.RFC3339} {
		if parsed, err := time.Parse(layout, date); err == nil {
			return parsed.Format("2006")
		}
	}
	return ""
}

type candidate struct {
	PlatformCoverage   int    `json:"platform_coverage"`
	TitleEvidence      string `json:"title_evidence"`
	ReleaseYearMatches bool   `json:"release_year_matches"`
	VerifiedProduct    bool   `json:"verified_product"`
	GameType           string `json:"game_type,omitempty"`
	Year               string `json:"release_year,omitempty"`
	ID                 int    `json:"id"`
	Name               string `json:"name"`
	Platforms          []int  `json:"platform_ids"`
	Alias              string `json:"matched_alias,omitempty"`
}

func normalizedName(name string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), " ")
}

func compatibleProductType(category, gameType string) bool {
	switch normalizedName(gameType) {
	case "dlc addon", "dlc", "addon", "expansion", "standalone expansion", "mod", "update", "pack":
		return false
	case "demo":
		return category == "demo"
	default:
		return true
	}
}

func rankMatches(name, category, year string, platforms []string, hits []candidate, confirmed int) (string, []candidate) {
	result := []candidate{}
	ids := map[string]int{"xbox-one": 49, "xbox-series": 169, "pc-windows": 6}
	if category != "game" && category != "demo" && category != "game_preview" && category != "unknown" {
		return "none", result
	}
	for _, h := range hits {
		if h.ID <= 0 || !compatibleProductType(category, h.GameType) || (normalizedName(name) != normalizedName(h.Name) && (h.Alias == "" || normalizedName(name) != normalizedName(h.Alias))) || !slices.ContainsFunc(platforms, func(p string) bool { return slices.Contains(h.Platforms, ids[p]) }) {
			continue
		}
		for _, platform := range platforms {
			if slices.Contains(h.Platforms, ids[platform]) {
				h.PlatformCoverage++
			}
		}
		h.TitleEvidence = "normalized"
		if strings.EqualFold(name, h.Name) {
			h.TitleEvidence = "exact"
		} else if h.Alias != "" {
			h.TitleEvidence = "alias"
		}
		h.ReleaseYearMatches = year != "" && h.Year == year
		h.VerifiedProduct = confirmed == h.ID
		if !slices.ContainsFunc(result, func(c candidate) bool { return c.ID == h.ID }) {
			result = append(result, h)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.VerifiedProduct != b.VerifiedProduct {
			return a.VerifiedProduct
		}
		if a.PlatformCoverage != b.PlatformCoverage {
			return a.PlatformCoverage > b.PlatformCoverage
		}
		if a.ReleaseYearMatches != b.ReleaseYearMatches {
			return a.ReleaseYearMatches
		}
		rank := map[string]int{"exact": 3, "normalized": 2, "alias": 1}
		if a.TitleEvidence != b.TitleEvidence {
			return rank[a.TitleEvidence] > rank[b.TitleEvidence]
		}
		return a.ID < b.ID
	})
	switch len(result) {
	case 0:
		return "none", result
	case 1:
		h := result[0]
		exactEdition := h.Alias == "" && strings.EqualFold(name, h.Name)
		allPlatforms := len(platforms) > 0 && !slices.ContainsFunc(platforms, func(p string) bool { return !slices.Contains(h.Platforms, ids[p]) })
		sameRelease := year != "" && year == h.Year && exactEdition
		if category != "unknown" && allPlatforms && h.Alias == "" && (confirmed == h.ID || sameRelease) {
			return "certain", result
		}
		return "probable", result
	default:
		return "ambiguous", result
	}
}

func (b *Backend) match(ctx context.Context, tx bun.Tx, c activeConnection, w workItem) (int, string, time.Duration, error) {
	var title struct {
		Name, Category, Key, Year              string
		Platforms                              json.RawMessage
		Fresh, PlatformConflict, ManualHistory bool
		Confirmed                              int
	}
	err := tx.NewRaw(`SELECT e.title AS name,coalesce(e.source_metadata->>'release_year','') AS "year",t.category,t.platform_conflict,t.match_level='manual' manual_history,to_json(t.platforms) platforms,k.key,
 (t.manual_igdb_id IS NOT NULL OR e.resolved_igdb_id IS NOT NULL OR (t.match_key=k.key AND t.matched_at>now()-interval '7 days')) IS TRUE AS fresh,
 coalesce((SELECT CASE WHEN count(DISTINCT other.resolved_igdb_id)=1 THEN min(other.resolved_igdb_id) END FROM external_games other JOIN xbox_titles ot ON ot.external_game_id=other.id WHERE ot.account_id=t.account_id AND ot.match_level='manual' AND ot.store_diagnostic='verified_fr' AND other.store_link=other.source_metadata->>'product_id' AND other.id<>e.id AND other.source_metadata->>'product_id'=e.source_metadata->>'product_id'),0) confirmed
 FROM xbox_titles t JOIN external_games e ON e.id=t.external_game_id CROSS JOIN LATERAL (SELECT `+matchKeySQL+` AS key) k WHERE t.account_id=? AND t.title_id=?`, c.AccountID, w.TitleID).Scan(ctx, &title)
	if err != nil {
		return 0, "", 0, err
	}
	if title.Fresh {
		if err = guard(ctx, tx, c); err != nil {
			return 0, "", 0, err
		}
		return 200, "", 0, finishWork(ctx, tx, w, true)
	}
	var platforms []string
	if err = json.Unmarshal(title.Platforms, &platforms); err != nil {
		return 0, "", 0, err
	}
	hits := []candidate{}
	fullSearch := false
	if len(platforms) > 0 && title.Category != "application" {
		var rows []struct {
			ID        int
			Title     string
			Platforms string
			Year      string
		}
		err = tx.NewRaw(`SELECT id,title,coalesce(to_char(release_date,'YYYY'),'') AS "year",coalesce(igdb_platform_ids,'[]') platforms FROM games WHERE trim(regexp_replace(lower(title),'[^[:alnum:]]+',' ','g'))=? ORDER BY id`, normalizedName(title.Name)).Scan(ctx, &rows)
		if err != nil {
			return 0, "", 0, err
		}
		for _, row := range rows {
			var ps []int
			if json.Unmarshal([]byte(row.Platforms), &ps) == nil {
				hits = append(hits, candidate{ID: row.ID, Name: row.Title, Year: row.Year, Platforms: ps})
			}
		}
		if b.catalog != nil && b.catalog.Configured() {
			results, e := b.catalog.SearchGames(ctx, title.Name, 50, nil)
			if e != nil {
				if err = guard(ctx, tx, c); err != nil {
					return 0, "", 0, err
				}
				return 200, "igdb_unavailable", 0, nil
			}
			fullSearch = len(results) < 50
			for _, r := range results {
				hits = slices.DeleteFunc(hits, func(h candidate) bool { return h.ID == r.IgdbID })
				year := ""
				if r.ReleaseDate != nil {
					year = releaseYear(*r.ReleaseDate)
				}
				name := r.Title
				if normalizedName(name) != normalizedName(title.Name) && slices.ContainsFunc(r.AlternativeNames, func(alias string) bool { return normalizedName(alias) == normalizedName(title.Name) }) {
					// Retain the canonical IGDB name in the review list. An alias alone
					// cannot confirm a product identity.
					hits = append(hits, candidate{ID: r.IgdbID, Name: r.Title, GameType: r.GameType, Year: year, Platforms: r.PlatformIDs, Alias: title.Name})
				} else {
					hits = append(hits, candidate{ID: r.IgdbID, Name: r.Title, GameType: r.GameType, Year: year, Platforms: r.PlatformIDs})
				}
			}
		}
	}
	if err = guard(ctx, tx, c); err != nil {
		return 0, "", 0, err
	}
	level, choices := rankMatches(title.Name, title.Category, title.Year, platforms, hits, title.Confirmed)
	if level == "certain" && (title.ManualHistory || title.PlatformConflict || !fullSearch && title.Confirmed != choices[0].ID) {
		level = "probable"
	}
	data, _ := json.Marshal(choices)
	result, err := tx.NewRaw(`UPDATE xbox_titles SET match_key=?,matched_at=now(),match_level=CASE WHEN match_level='manual' THEN match_level ELSE ? END,candidates=?::jsonb WHERE account_id=? AND title_id=? AND manual_igdb_id IS NULL AND EXISTS (SELECT 1 FROM external_games e WHERE e.id=xbox_titles.external_game_id AND e.resolved_igdb_id IS NULL)`, title.Key, level, string(data), c.AccountID, w.TitleID).Exec(ctx)
	if err == nil && level == "certain" {
		n, e := result.RowsAffected()
		if e != nil {
			return 0, "", 0, e
		}
		if n == 0 {
			return 200, "", 0, finishWork(ctx, tx, w, true)
		}
		err = assignCandidate(ctx, tx, c.AccountID, w.TitleID, choices[0].ID, false)
	}
	if err != nil {
		return 0, "", 0, err
	}
	return 200, "", 0, finishWork(ctx, tx, w, true)
}

func assignCandidate(ctx context.Context, tx bun.Tx, account, title string, id int, manual bool) error {
	var item candidate
	var raw string
	err := tx.NewRaw(`SELECT item::text FROM xbox_titles t JOIN external_games e ON e.id=t.external_game_id CROSS JOIN LATERAL jsonb_array_elements(t.candidates) item WHERE t.match_key=`+matchKeySQL+` AND t.account_id=? AND t.title_id=? AND (item->>'id')::int=? AND (t.manual_igdb_id IS NULL OR t.manual_igdb_id=(item->>'id')::int) FOR UPDATE OF t`, account, title, id).Scan(ctx, &raw)
	if err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(raw), &item); err != nil {
		return err
	}
	platforms, _ := json.Marshal(item.Platforms)
	if _, err = tx.NewRaw("INSERT INTO games(id,title,igdb_platform_ids) VALUES(?,?,?) ON CONFLICT DO NOTHING", item.ID, item.Name, string(platforms)).Exec(ctx); err != nil {
		return err
	}
	result, err := tx.NewRaw(`UPDATE external_games e SET resolved_igdb_id=? FROM xbox_titles t WHERE t.external_game_id=e.id AND t.account_id=? AND t.title_id=? AND (e.resolved_igdb_id IS NULL OR e.resolved_igdb_id=?)`, id, account, title, id).Exec(ctx)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	if manual {
		_, err = tx.NewRaw("UPDATE xbox_titles SET match_level='manual',manual_igdb_id=? WHERE account_id=? AND title_id=?", id, account, title).Exec(ctx)
	}
	return err
}
func (b *Backend) Approve(ctx context.Context, user, title string, id int) error {
	return b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var account string
		if err := tx.NewRaw("SELECT account_id FROM xbox_connections WHERE user_id=? FOR SHARE", user).Scan(ctx, &account); err != nil {
			return err
		}
		return assignCandidate(ctx, tx, account, title, id, true)
	})
}
