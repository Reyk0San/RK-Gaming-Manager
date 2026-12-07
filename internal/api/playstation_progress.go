package api

import (
	"cmp"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/services/playstationprogress"
	"github.com/labstack/echo/v5"
)

var trophyCategories = []string{"bronze", "silver", "gold", "platinum"}

type trophyCount struct {
	Category string `json:"category"`
	Unlocked int    `json:"unlocked"`
	Total    int    `json:"total"`
}

type trophyChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// HandlePlayStationProgress resolves a specific platform association, so
// neither the provider title ID nor the connected account is client-selectable.
func (h *UserGamesHandler) HandlePlayStationProgress(c *echo.Context) error {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	ctx := c.Request().Context()
	var externalID *string
	var platform, label string
	err := h.db.NewRaw(`SELECT p.external_game_id, p.platform, pl.display_name FROM user_game_platforms p
		JOIN user_games ug ON ug.id=p.user_game_id
		JOIN platforms pl ON pl.name=p.platform
		WHERE ug.id=? AND ug.user_id=? AND p.id=? AND p.storefront='playstation-store'`,
		c.Param("id"), userID, c.Param("platform_id")).Scan(ctx, &externalID, &platform, &label)
	if errors.Is(err, sql.ErrNoRows) {
		return echo.NewHTTPError(http.StatusNotFound, "PlayStation platform not found")
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "database error")
	}
	response := map[string]any{"platform": label, "available": false, "items": []any{}}
	if externalID == nil {
		return c.JSON(http.StatusOK, response)
	}
	offset, limit, err := achievementPagination(c)
	if err != nil {
		return err
	}
	status, order, category := c.QueryParam("status"), c.QueryParam("sort"), c.QueryParam("category")
	if status != "" && status != "all" && status != "unlocked" && status != "locked" {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid trophy status")
	}
	if order != "" && order != "name" && order != "date" && order != "status" && order != "category" {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid trophy sort")
	}
	if category != "" && !slices.Contains(trophyCategories, category) {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid trophy category")
	}
	snapshot, _, err := playstationprogress.LoadCurrent(ctx, h.db, userID, *externalID, platform, true)
	if errors.Is(err, sql.ErrNoRows) {
		return c.JSON(http.StatusOK, response)
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "database error")
	}
	if len(snapshot.Sets) == 0 {
		return c.JSON(http.StatusOK, response)
	}
	choices := make([]trophyChoice, 0, len(snapshot.Sets))
	set := snapshot.Sets[0]
	requested := c.QueryParam("set")
	for _, candidate := range snapshot.Sets {
		choices = append(choices, trophyChoice{ID: candidate.ID, Name: candidate.Name})
		if candidate.ID == requested {
			set = candidate
		}
	}
	// A user's view may still hold a set ID removed by a later sync. Return the
	// current list of choices and the first visible set in that case.
	group := c.QueryParam("group")
	if !slices.ContainsFunc(set.Groups, func(g playstationprogress.Group) bool { return g.ID == group }) {
		group = ""
	}
	query := strings.ToLower(strings.TrimSpace(c.QueryParam("q")))
	counts := make([]trophyCount, len(trophyCategories))
	for i, grade := range trophyCategories {
		counts[i].Category = grade
	}
	earned := 0
	filtered := make([]playstationprogress.Trophy, 0, len(set.Trophies))
	for _, trophy := range set.Trophies {
		if trophy.Hidden && !trophy.Earned {
			trophy.Name, trophy.Description, trophy.Icon = "Hidden trophy", "", ""
			trophy.EarnedAt, trophy.Rarity, trophy.GlobalRate = nil, nil, nil
		}
		if trophy.Earned {
			earned++
		}
		if index := slices.Index(trophyCategories, trophy.Category); index >= 0 {
			counts[index].Total++
			if trophy.Earned {
				counts[index].Unlocked++
			}
		}
		if (status == "unlocked" && !trophy.Earned) || (status == "locked" && trophy.Earned) ||
			(category != "" && trophy.Category != category) || (group != "" && trophy.Group != group) {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(trophy.Name), query) ||
			strings.Contains(strings.ToLower(trophy.Description), query) {
			filtered = append(filtered, trophy)
		}
	}
	slices.SortFunc(filtered, func(a, b playstationprogress.Trophy) int {
		switch order {
		case "status":
			if a.Earned != b.Earned {
				if a.Earned {
					return -1
				}
				return 1
			}
		case "date":
			if a.EarnedAt == nil && b.EarnedAt != nil {
				return 1
			}
			if a.EarnedAt != nil {
				if b.EarnedAt == nil {
					return -1
				}
				if date := b.EarnedAt.Compare(*a.EarnedAt); date != 0 {
					return date
				}
			}
		case "category":
			// Platinum, Gold, Silver and Bronze, followed by unknown grades.
			if grade := cmp.Compare(trophyCategoryRank(a.Category), trophyCategoryRank(b.Category)); grade != 0 {
				return grade
			}
		}
		if name := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); name != 0 {
			return name
		}
		return cmp.Compare(a.ID, b.ID)
	})
	start := min(offset, len(filtered))
	end := start + min(limit, len(filtered)-start)
	syncedAt := set.ObservedAt
	if syncedAt == nil {
		syncedAt = snapshot.TrophiesAt
	}
	return c.JSON(http.StatusOK, map[string]any{
		"platform": label, "available": true, "unlocked": earned, "total": len(set.Trophies),
		"synced_at": syncedAt, "official_percent": set.OfficialPercent, "counts": counts,
		"set": set.ID, "sets": choices, "groups": set.Groups, "items": filtered[start:end],
		"filtered_total": len(filtered), "has_more": end < len(filtered),
	})
}

func trophyCategoryRank(category string) int {
	index := slices.Index(trophyCategories, category)
	return len(trophyCategories) - 1 - index
}

func achievementPagination(c *echo.Context) (offset, limit int, err error) {
	offset, limit = 0, 50
	for key, target := range map[string]*int{"offset": &offset, "limit": &limit} {
		if raw := c.QueryParam(key); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 0 || (key == "limit" && (value == 0 || value > 100)) {
				return 0, 0, echo.NewHTTPError(http.StatusBadRequest, "invalid pagination")
			}
			*target = value
		}
	}
	return offset, limit, nil
}
