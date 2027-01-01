package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/services/retro"
	ra "github.com/drzero42/nexorious/internal/services/retroachievements"
	"github.com/drzero42/nexorious/internal/worker/tasks"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
	"github.com/riverqueue/river"
)

func registerAchievements(group *echo.Group, service retro.Achievements, queue *river.Client[pgx.Tx]) {
	group.POST("/connect", func(c *echo.Context) error {
		var in struct {
			Account string `json:"account"`
			Key     string `json:"api_key"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			return echo.NewHTTPError(400, "Invalid RetroAchievements configuration")
		}
		var err error
		if c.QueryParam("test") == "true" {
			err = service.Test(c.Request().Context(), auth.UserIDFromContext(c), in.Account, in.Key)
		} else {
			err = service.Connect(c.Request().Context(), auth.UserIDFromContext(c), in.Account, in.Key)
		}
		var status *ra.HTTPError
		switch {
		case err == nil:
			return c.NoContent(http.StatusNoContent)
		case errors.Is(err, retro.ErrChanged):
			return echo.NewHTTPError(409, "RetroAchievements account changed")
		case errors.Is(err, ra.ErrAccount), errors.As(err, &status) && status.Status == 404:
			return echo.NewHTTPError(400, "Check RetroAchievements credentials and account")
		case status != nil && status.Status == 429:
			return echo.NewHTTPError(429, "RetroAchievements rate limit")
		default:
			return echo.NewHTTPError(503, "RetroAchievements unavailable")
		}
	})
	group.POST("/sync", func(c *echo.Context) error {
		user := auth.UserIDFromContext(c)
		var connected bool
		ctx := c.Request().Context()
		if queue == nil || service.DB.NewRaw("SELECT EXISTS(SELECT 1 FROM retro_connections WHERE user_id=? AND provider='retroachievements' AND credentials_cipher<>'')", user).Scan(ctx, &connected) != nil {
			return echo.NewHTTPError(503, "RetroAchievements queue unavailable")
		}
		if !connected {
			return echo.NewHTTPError(409, "Connect RetroAchievements first")
		}
		result, err := queue.Insert(ctx, tasks.AchievementsArgs{UserID: user}, nil)
		if err != nil {
			return echo.NewHTTPError(503, "RetroAchievements queue unavailable")
		}
		if result.Job.Kind != (tasks.AchievementsArgs{}).Kind() {
			return echo.NewHTTPError(409, "Another retro sync is active")
		}
		return c.JSON(202, map[string]string{"job_id": fmt.Sprintf("ra-%d", result.Job.ID)})
	})
}
