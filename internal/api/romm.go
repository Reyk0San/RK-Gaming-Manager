package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/services/retro"
	"github.com/drzero42/nexorious/internal/services/romm"
	"github.com/drzero42/nexorious/internal/worker/tasks"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
	"github.com/riverqueue/river"
)

func registerRomM(group *echo.Group, service retro.Service, queue *river.Client[pgx.Tx]) {
	registerRetroUI(group, service)
	group.POST("/association", func(c *echo.Context) error {
		var decision retro.Decision
		dec := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&decision) != nil || dec.Decode(new(any)) != io.EOF {
			return echo.NewHTTPError(400, "Invalid association")
		}
		err := service.Decide(c.Request().Context(), auth.UserIDFromContext(c), decision)
		if errors.Is(err, retro.ErrAssociation) {
			return echo.NewHTTPError(409, "Incompatible association")
		}
		if err != nil {
			return echo.NewHTTPError(503, "Association unavailable")
		}
		return c.NoContent(http.StatusNoContent)
	})
	group.POST("/connect", func(c *echo.Context) error {
		user := auth.UserIDFromContext(c)
		var in struct {
			Token    string `json:"token"`
			Physical int    `json:"physical_collection_id"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			return echo.NewHTTPError(400, "Invalid RomM connection")
		}
		var err error
		if c.QueryParam("test") == "true" {
			err = service.Test(c.Request().Context(), user, in.Token, in.Physical)
		} else {
			err = service.Connect(c.Request().Context(), user, in.Token, in.Physical)
		}
		switch {
		case err == nil:
			return c.NoContent(204)
		case errors.Is(err, retro.ErrChanged):
			return echo.NewHTTPError(409, "RomM identity changed")
		case errors.Is(err, romm.ErrConfig), errors.Is(err, romm.HTTPError(401)), errors.Is(err, romm.HTTPError(403)):
			return echo.NewHTTPError(400, "Check RomM configuration and permissions")
		default:
			return echo.NewHTTPError(503, "RomM connection unavailable")
		}
	})
	group.POST("/sync", func(c *echo.Context) error {
		ctx := c.Request().Context()
		user := auth.UserIDFromContext(c)
		var connected bool
		if queue == nil || service.DB.NewRaw("SELECT EXISTS(SELECT 1 FROM retro_connections WHERE user_id=? AND provider='romm' AND credentials_cipher<>'')", user).Scan(ctx, &connected) != nil {
			return echo.NewHTTPError(503, "RomM queue unavailable")
		}
		if !connected {
			return echo.NewHTTPError(409, "Connect RomM first")
		}
		result, err := queue.Insert(ctx, tasks.RomMArgs{UserID: user}, nil)
		if err != nil {
			return echo.NewHTTPError(503, "RomM queue unavailable")
		}
		if result.Job.Kind != (tasks.RomMArgs{}).Kind() {
			return echo.NewHTTPError(409, "Another retro sync is active")
		}
		return c.JSON(202, map[string]string{"job_id": fmt.Sprintf("romm-%d", result.Job.ID)})
	})
}
