package api

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/labstack/echo/v5"
)

func (h *UserGamesHandler) HandleXboxProgress(c *echo.Context) error {
	user := auth.UserIDFromContext(c)
	if user == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	offset, limit, err := achievementPagination(c)
	if err != nil {
		return err
	}
	q := xboxnetwork.AchievementQuery{Offset: offset, Limit: limit, Search: strings.TrimSpace(c.QueryParam("q")), Status: c.QueryParam("status"), Sort: c.QueryParam("sort")}
	if len(q.Search) > 400 || !slices.Contains([]string{"", "all", "unlocked", "locked", "secret"}, q.Status) ||
		!slices.Contains([]string{"", "provider", "name", "date", "gamerscore", "rarity"}, q.Sort) {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid Xbox achievement filters")
	}
	data, err := xboxnetwork.PlatformAchievements(c.Request().Context(), h.db, user, c.Param("id"), c.Param("platform_id"), q)
	if errors.Is(err, sql.ErrNoRows) {
		return echo.NewHTTPError(http.StatusNotFound, "Xbox platform not found")
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "Xbox achievements unavailable")
	}
	return c.JSON(http.StatusOK, data)
}
