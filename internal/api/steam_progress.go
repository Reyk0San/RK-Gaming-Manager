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
	"github.com/drzero42/nexorious/internal/services/steamprogress"
	"github.com/labstack/echo/v5"
)

// HandleSteamProgress serves bounded pages of provider observations. Effective
// manual counts remain on the existing platform API; this endpoint never writes.
func (h *UserGamesHandler) HandleSteamProgress(c *echo.Context) error {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	ctx := c.Request().Context()
	var externalID, platform string
	err := h.db.NewRaw(`SELECT p.external_game_id, COALESCE(pl.display_name, p.platform, '') FROM user_game_platforms p
  JOIN user_games ug ON ug.id=p.user_game_id
  LEFT JOIN platforms pl ON pl.name=p.platform
  WHERE ug.id=? AND ug.user_id=? AND p.storefront='steam' AND p.external_game_id IS NOT NULL
  ORDER BY p.id LIMIT 1`, c.Param("id"), userID).Scan(ctx, &externalID, &platform)
	if errors.Is(err, sql.ErrNoRows) {
		return echo.NewHTTPError(http.StatusNotFound, "Steam game not found")
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "database error")
	}
	offset, limit := 0, 50
	for key, target := range map[string]*int{"offset": &offset, "limit": &limit} {
		if raw := c.QueryParam(key); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 0 || (key == "limit" && (value == 0 || value > 100)) {
				return echo.NewHTTPError(http.StatusBadRequest, "invalid pagination")
			}
			*target = value
		}
	}
	status, order := c.QueryParam("status"), c.QueryParam("sort")
	switch status {
	case "", "all", "unlocked", "locked":
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "invalid achievement status")
	}
	switch order {
	case "", "name", "date", "status":
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "invalid achievement sort")
	}
	p, err := steamprogress.LoadCurrent(ctx, h.db, userID, externalID)
	if errors.Is(err, sql.ErrNoRows) {
		return c.JSON(http.StatusOK, map[string]any{"source": "steam", "platform": platform, "available": false, "achievements": []any{}})
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "database error")
	}
	unlocked, total := p.Counts()
	var percent *float64
	if total != nil && *total > 0 {
		n := 100 * float64(*unlocked) / float64(*total)
		percent = &n
	}
	filtered := filterSteamAchievements(p.Achievements, status, order, c.QueryParam("q"))
	start := min(offset, len(filtered))
	end := start + min(limit, len(filtered)-start)
	page := filtered[start:end]
	if page == nil {
		page = []steamprogress.Achievement{}
	}
	return c.JSON(http.StatusOK, map[string]any{
		"source": "steam", "platform": platform, "account_id": p.AccountID, "available": true,
		"observed_at": p.ObservedAt, "achievements_observed_at": p.AchievementsObservedAt,
		"hours_played": p.HoursPlayed, "achievements_unlocked": unlocked, "achievements_total": total,
		"completion_percent": percent, "achievements": page, "offset": offset, "limit": limit, "has_more": end < len(filtered), "filtered_total": len(filtered),
	})
}

// Apply the query to the whole saved snapshot before selecting the response page.
func filterSteamAchievements(achievements []steamprogress.Achievement, status, order, query string) []steamprogress.Achievement {
	query = strings.ToLower(strings.TrimSpace(query))
	filtered := make([]steamprogress.Achievement, 0, len(achievements))
	for _, achievement := range achievements {
		if (status == "unlocked" && !achievement.Unlocked) || (status == "locked" && achievement.Unlocked) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(achievement.Title), query) &&
			!strings.Contains(strings.ToLower(achievement.Description), query) {
			continue
		}
		filtered = append(filtered, achievement)
	}
	if order == "" {
		return filtered
	}
	slices.SortFunc(filtered, func(a, b steamprogress.Achievement) int {
		switch order {
		case "status":
			if a.Unlocked != b.Unlocked {
				if a.Unlocked {
					return -1
				}
				return 1
			}
		case "date":
			if a.UnlockedAt == nil && b.UnlockedAt != nil {
				return 1
			}
			if a.UnlockedAt != nil && b.UnlockedAt == nil {
				return -1
			}
			if a.UnlockedAt != nil && b.UnlockedAt != nil {
				if result := b.UnlockedAt.Compare(*a.UnlockedAt); result != 0 {
					return result
				}
			}
		}
		if result := cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); result != 0 {
			return result
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return filtered
}
