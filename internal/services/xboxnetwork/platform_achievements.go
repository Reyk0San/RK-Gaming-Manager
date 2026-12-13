package xboxnetwork

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"
)

type AchievementQuery struct {
	Search, Status, Sort string
	Offset, Limit        int
}

type AchievementItem struct {
	ID             int        `json:"id"`
	Name           string     `json:"name"`
	Description    string     `json:"description,omitempty"`
	Unlocked       bool       `json:"unlocked"`
	Secret         bool       `json:"secret"`
	UnlockedAt     *time.Time `json:"unlocked_at,omitempty"`
	Gamerscore     *int       `json:"gamerscore,omitempty"`
	ImageURL       string     `json:"image_url,omitempty"`
	Rarity         *float64   `json:"rarity,omitempty"`
	RarityCategory string     `json:"rarity_category,omitempty"`
}

type AchievementPage struct {
	Platform          string            `json:"platform"`
	SyncFromSource    bool              `json:"sync_from_source"`
	Available         bool              `json:"available"`
	Historical        bool              `json:"historical"`
	ObservationAt     *time.Time        `json:"observed_at"`
	Unlocked          *int              `json:"unlocked"`
	Total             *int              `json:"total"`
	EarnedScore       *int64            `json:"earned_gamerscore"`
	TotalScore        *int64            `json:"total_gamerscore"`
	ManualUnlocked    *int              `json:"manual_unlocked"`
	ManualTotal       *int              `json:"manual_total"`
	EffectiveUnlocked *int              `json:"effective_unlocked"`
	EffectiveTotal    *int              `json:"effective_total"`
	HasRarity         bool              `json:"has_rarity"`
	Items             []AchievementItem `json:"items"`
	FilteredTotal     int               `json:"filtered_total"`
	HasMore           bool              `json:"has_more"`
}

// PlatformAchievements reads only the currently authorized account's exact
// collection association. One statement keeps link, account and snapshot in
// the same database view while sync or account switching is in progress.
func PlatformAchievements(ctx context.Context, db *bun.DB, user, game, platform string, q AchievementQuery) (AchievementPage, error) {
	out := AchievementPage{Items: []AchievementItem{}}
	var snapshot json.RawMessage
	var coverage *string
	var observed *time.Time
	var unlocked, total *int
	err := db.NewRaw(`SELECT pl.display_name,p.sync_from_source,m.achievements_unlocked,m.achievements_total,
		CASE WHEN o.source_account_id IS NOT NULL AND t.account_id::text IS DISTINCT FROM o.source_account_id
			THEN m.achievements_unlocked ELSE p.achievements_unlocked END,
		CASE WHEN o.source_account_id IS NOT NULL AND t.account_id::text IS DISTINCT FROM o.source_account_id
			THEN m.achievements_total ELSE p.achievements_total END,
		t.achievements_at,t.achievement_status,t.earned,t.possible,t.achievements
	FROM user_game_platforms p
	JOIN user_games ug ON ug.id=p.user_game_id
	JOIN platforms pl ON pl.name=p.platform
	LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=p.id
	LEFT JOIN progress_observations o ON o.user_game_platform_id=p.id
	LEFT JOIN xbox_connections c ON c.user_id=ug.user_id AND c.refresh_cipher IS NOT NULL
	LEFT JOIN external_games e ON e.id=p.external_game_id AND e.user_id=ug.user_id AND e.storefront='microsoft-store'
		AND e.resolved_igdb_id=ug.game_id
	LEFT JOIN xbox_titles t ON t.account_id=c.account_id AND t.external_game_id=e.id
	WHERE ug.user_id=? AND ug.id=? AND p.id=? AND p.storefront='microsoft-store'`, user, game, platform).
		Scan(ctx, &out.Platform, &out.SyncFromSource, &out.ManualUnlocked, &out.ManualTotal, &out.EffectiveUnlocked, &out.EffectiveTotal,
			&observed, &coverage, &unlocked, &total, &snapshot)
	if err != nil {
		return out, err
	}
	var rows []observation
	if observed == nil || unlocked == nil || total == nil || len(snapshot) == 0 ||
		json.Unmarshal(snapshot, &rows) != nil || rows == nil || len(rows) != *total {
		return out, nil
	}
	out.setSnapshot(rows, *unlocked, observed, coverage, q)
	return out, nil
}

func (out *AchievementPage) setSnapshot(rows []observation, expectedUnlocked int, observed *time.Time, coverage *string, q AchievementQuery) {
	var unlocked int
	var earnedScore, totalScore int64
	earnedKnown, totalKnown := true, true
	filtered := make([]AchievementItem, 0, len(rows))
	search := strings.ToLower(q.Search)
	for i, row := range rows {
		if row.Unlocked {
			unlocked++
		}
		item := publicAchievement(row, i+1)
		if item.Gamerscore == nil {
			totalKnown = false
			earnedKnown = earnedKnown && !item.Unlocked
		} else {
			totalScore += int64(*item.Gamerscore)
			if item.Unlocked {
				earnedScore += int64(*item.Gamerscore)
			}
		}
		out.HasRarity = out.HasRarity || item.Rarity != nil
		if (q.Status == "unlocked" && !item.Unlocked) || (q.Status == "locked" && item.Unlocked) ||
			(q.Status == "secret" && !item.Secret) {
			continue
		}
		if search == "" || strings.Contains(strings.ToLower(item.Name), search) || strings.Contains(strings.ToLower(item.Description), search) {
			filtered = append(filtered, item)
		}
	}
	if unlocked != expectedUnlocked {
		out.HasRarity = false
		return
	}
	out.Available = true
	out.Historical = coverage == nil || *coverage != "complete"
	out.ObservationAt = observed
	total := len(rows)
	out.Unlocked, out.Total = &unlocked, &total
	if earnedKnown {
		out.EarnedScore = &earnedScore
	}
	if totalKnown {
		out.TotalScore = &totalScore
	}
	slices.SortStableFunc(filtered, func(a, b AchievementItem) int {
		switch q.Sort {
		case "name":
			return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		case "date":
			return compareOptional(a.UnlockedAt, b.UnlockedAt, time.Time.Compare, true)
		case "gamerscore":
			return compareOptional(a.Gamerscore, b.Gamerscore, cmp.Compare[int], true)
		case "rarity":
			return compareOptional(a.Rarity, b.Rarity, cmp.Compare[float64], false)
		}
		return 0
	})
	out.FilteredTotal = len(filtered)
	start := min(q.Offset, len(filtered))
	end := start + min(q.Limit, len(filtered)-start)
	out.Items = filtered[start:end]
	out.HasMore = end < len(filtered)
}

// compareOptional keeps missing values last in either direction.
func compareOptional[T any](a, b *T, compare func(T, T) int, descending bool) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	case descending:
		return compare(*b, *a)
	default:
		return compare(*a, *b)
	}
}

func publicAchievement(row observation, id int) AchievementItem {
	out := AchievementItem{ID: id, Name: row.Name, Description: row.Description, Unlocked: row.Unlocked, Secret: row.Secret}
	// Prior versions wrote a synthetic zero for absent rewards. Only a
	// positive legacy value or an explicitly recorded zero is trustworthy.
	if row.Points != nil && (*row.Points > 0 || (*row.Points == 0 && row.PointsKnown)) {
		out.Gamerscore = row.Points
	}
	if row.Secret && !row.Unlocked {
		out.Name = "Secret achievement"
		out.Description = ""
		return out
	}
	if row.Unlocked {
		out.UnlockedAt = row.At
	}
	if row.Rarity != nil && *row.Rarity >= 0 && *row.Rarity <= 100 {
		out.Rarity = row.Rarity
	}
	if row.RarityCategory == "common" || row.RarityCategory == "rare" {
		out.RarityCategory = row.RarityCategory
	}
	if row.ImageURL != "" {
		out.ImageURL, _ = inspectAchievementURL(row.ImageURL, nil)
	}
	return out
}
