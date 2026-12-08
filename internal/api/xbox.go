package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/labstack/echo/v5"
)

func registerXbox(g *echo.Group, b *xboxnetwork.Backend) {
	type action func(*echo.Context, string) (any, error)
	handle := func(status int, fn action) echo.HandlerFunc {
		return func(c *echo.Context) error {
			user := auth.UserIDFromContext(c)
			if user == "" {
				return echo.NewHTTPError(401, "unauthorized")
			}
			c.Response().Header().Set("Cache-Control", "no-store")
			data, err := fn(c, user)
			if errors.Is(err, sql.ErrNoRows) {
				return echo.NewHTTPError(404, "Xbox resource unavailable")
			}
			var httpErr *echo.HTTPError
			if errors.As(err, &httpErr) {
				return httpErr
			}
			if err != nil {
				return echo.NewHTTPError(503, "Xbox operation unavailable")
			}
			if status == 204 {
				return c.NoContent(status)
			}
			return c.JSON(status, data)
		}
	}
	g.POST("/authorization", handle(201, func(c *echo.Context, u string) (any, error) { return b.Start(c.Request().Context(), u) }))
	g.GET("/authorization/:session", handle(200, func(c *echo.Context, u string) (any, error) {
		state, e := b.Authorization(c.Request().Context(), u, c.Param("session"))
		return map[string]string{"state": state}, e
	}))
	g.DELETE("/authorization/:session", handle(204, func(c *echo.Context, u string) (any, error) {
		return nil, b.Cancel(c.Request().Context(), u, c.Param("session"))
	}))
	g.GET("/connection", handle(200, func(c *echo.Context, u string) (any, error) { return b.State(c.Request().Context(), u) }))
	g.GET("/profile", handle(200, func(c *echo.Context, u string) (any, error) {
		s, err := b.State(c.Request().Context(), u)
		if err == nil && s.Profile == nil {
			return nil, sql.ErrNoRows
		}
		return s.Profile, err
	}))
	g.DELETE("/connection", handle(204, func(c *echo.Context, u string) (any, error) { return nil, b.Disconnect(c.Request().Context(), u) }))
	g.POST("/sync", handle(http.StatusAccepted, func(c *echo.Context, u string) (any, error) {
		return map[string]string{"status": "scheduled"}, b.Queue(c.Request().Context(), u)
	}))
	g.GET("/sync", handle(200, func(c *echo.Context, u string) (any, error) { return b.Runs(c.Request().Context(), u) }))
	g.GET("/titles", handle(200, func(c *echo.Context, u string) (any, error) {
		o, l, e := achievementPagination(c)
		if e != nil {
			return nil, e
		}
		category := c.QueryParam("category")
		switch category {
		case "", "game", "demo", "game_preview", "application", "unknown":
		default:
			return nil, echo.NewHTTPError(400, "invalid title category")
		}
		level := c.QueryParam("review")
		switch level {
		case "", "none", "ambiguous", "probable":
		default:
			return nil, echo.NewHTTPError(400, "invalid review filter")
		}
		return b.Titles(c.Request().Context(), u, o, l, category, level)
	}))
	g.GET("/titles/:title", handle(200, func(c *echo.Context, u string) (any, error) {
		return b.Title(c.Request().Context(), u, c.Param("title"))
	}))
	g.GET("/titles/:title/achievements", handle(200, func(c *echo.Context, u string) (any, error) {
		o, l, e := achievementPagination(c)
		if e != nil {
			return nil, e
		}
		return b.Achievements(c.Request().Context(), u, c.Param("title"), o, l)
	}))
	g.PUT("/titles/:title/match", handle(204, func(c *echo.Context, u string) (any, error) {
		var in struct {
			ID int `json:"igdb_id"`
		}
		if err := c.Bind(&in); err != nil || in.ID <= 0 {
			return nil, echo.NewHTTPError(400, "invalid IGDB candidate")
		}
		return nil, b.Approve(c.Request().Context(), u, c.Param("title"), in.ID)
	}))
	g.PUT("/titles/:title/platforms/:platform", handle(204, func(c *echo.Context, u string) (any, error) {
		var in struct {
			Enabled *bool `json:"sync_from_source"`
		}
		if c.Request().ContentLength != 0 {
			if err := c.Bind(&in); err != nil {
				return nil, echo.NewHTTPError(400, "invalid projection preference")
			}
		}
		return nil, b.Link(c.Request().Context(), u, c.Param("title"), c.Param("platform"), in.Enabled)
	}))
}
