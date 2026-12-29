package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/services/nintendoimport"
	"github.com/labstack/echo/v5"
	"github.com/uptrace/bun"
)

func registerNintendo(g *echo.Group, db *bun.DB, catalog *igdb.Client, enqueue func(context.Context, int32) error) {
	service := nintendoimport.Service{DB: db, Enqueue: enqueue}
	if catalog != nil {
		service.Catalog = catalog
	}
	handle := func(fn func(*echo.Context, string) (any, error)) echo.HandlerFunc {
		return func(c *echo.Context) error {
			user := auth.UserIDFromContext(c)
			if user == "" {
				return echo.NewHTTPError(401, "unauthorized")
			}
			c.Response().Header().Set("Cache-Control", "no-store")
			result, err := fn(c, user)
			switch {
			case err == nil:
				return c.JSON(http.StatusOK, result)
			case errors.Is(err, nintendoimport.ErrInvalid):
				return echo.NewHTTPError(400, "Invalid activity export or selection")
			case errors.Is(err, nintendoimport.ErrConflict):
				return echo.NewHTTPError(409, "Activity or library link conflicts with saved data")
			default:
				slog.ErrorContext(c.Request().Context(), "Nintendo import unavailable", "error", err)
				return echo.NewHTTPError(503, "Nintendo import unavailable")
			}
		}
	}
	for path, confirm := range map[string]bool{"/preview": false, "/confirm": true} {
		g.POST(path, handle(func(c *echo.Context, user string) (any, error) {
			var in nintendoimport.Request
			dec := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 16<<20))
			dec.DisallowUnknownFields()
			if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
				return nil, nintendoimport.ErrInvalid
			}
			return service.Import(c.Request().Context(), user, in, confirm)
		}))
	}
	g.GET("/activities", handle(func(c *echo.Context, user string) (any, error) {
		return nintendoimport.History(c.Request().Context(), db, user, c.QueryParam("profile_key"), c.QueryParam("platform_id"))
	}))
	g.GET("/candidates", handle(func(c *echo.Context, _ string) (any, error) {
		return service.Candidates(c.Request().Context(), c.QueryParam("platform"), c.QueryParam("title"))
	}))
}
