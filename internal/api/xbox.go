package api

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/labstack/echo/v5"
)

func registerXbox(g *echo.Group, b *xboxnetwork.Backend, enqueueMetadata func(context.Context, int32) error) {
	schedule := func(ctx context.Context, id int) error {
		if enqueueMetadata == nil {
			return echo.NewHTTPError(503, "IGDB metadata refresh unavailable")
		}
		if id <= 0 || id > math.MaxInt32 {
			return xboxnetwork.ErrInvalidSelection
		}
		return enqueueMetadata(ctx, int32(id))
	}
	scheduleAfterCommit := func(ctx context.Context, id int) {
		if enqueueMetadata != nil {
			if err := schedule(ctx, id); err != nil {
				slog.WarnContext(ctx, "queue Xbox catalog enrichment failed", "game_id", id, "err", err)
			}
		}
	}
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
			if errors.Is(err, xboxnetwork.ErrInvalidSelection) {
				return echo.NewHTTPError(400, "The selected game, platform or ownership is incompatible")
			}
			if errors.Is(err, xboxnetwork.ErrSelectionChanged) {
				return echo.NewHTTPError(409, "The Xbox connection or title changed. Refresh and review your selection.")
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
	g.GET("/discovery", handle(200, func(c *echo.Context, u string) (any, error) {
		offset, limit, err := achievementPagination(c)
		if err != nil {
			return nil, err
		}
		q := xboxnetwork.DiscoveryQuery{Offset: offset, Limit: limit, Search: strings.TrimSpace(c.QueryParam("search")),
			Platform: c.QueryParam("platform"), Category: c.QueryParam("category"), Match: c.QueryParam("match"),
			Linked: c.QueryParam("linked"), Conflict: c.QueryParam("conflict"), Sort: c.QueryParam("sort")}
		if len(q.Search) > 400 || !slices.Contains([]string{"", "xbox-one", "xbox-series", "pc-windows"}, q.Platform) ||
			!slices.Contains([]string{"", "game", "demo", "game_preview", "application", "unknown"}, q.Category) ||
			!slices.Contains([]string{"", "confirmed", "probable", "ambiguous", "none"}, q.Match) ||
			!slices.Contains([]string{"", "yes", "no"}, q.Linked) || !slices.Contains([]string{"", "yes", "no"}, q.Conflict) ||
			!slices.Contains([]string{"", "name", "playtime", "achievements"}, q.Sort) {
			return nil, echo.NewHTTPError(400, "invalid Xbox discovery filters")
		}
		return b.Discovery(c.Request().Context(), u, q)
	}))
	g.POST("/titles/:title/import", handle(200, func(c *echo.Context, u string) (any, error) {
		var in xboxnetwork.ImportSelection
		if err := c.Bind(&in); err != nil {
			return nil, echo.NewHTTPError(400, "invalid Xbox import selection")
		}
		ctx := c.Request().Context()
		result, err := b.Import(ctx, u, c.Param("title"), in)
		if err == nil && result.MetadataNeedsEnrichment {
			scheduleAfterCommit(ctx, in.IGDB)
		}
		return result, err
	}))
	g.POST("/titles/:title/metadata", handle(http.StatusAccepted, func(c *echo.Context, u string) (any, error) {
		var in struct {
			Epoch string `json:"epoch"`
		}
		if err := c.Bind(&in); err != nil || in.Epoch == "" {
			return nil, echo.NewHTTPError(400, "an Xbox connection epoch is required")
		}
		ctx := c.Request().Context()
		id, _, err := b.MetadataTarget(ctx, u, c.Param("title"), in.Epoch)
		if err != nil {
			return nil, err
		}
		if err = schedule(ctx, id); err != nil {
			return nil, err
		}
		return map[string]string{"status": "accepted"}, nil
	}))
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
			ID     int    `json:"igdb_id"`
			Epoch  string `json:"epoch"`
			Manual bool   `json:"manual"`
		}
		if err := c.Bind(&in); err != nil || in.ID <= 0 {
			return nil, echo.NewHTTPError(400, "invalid IGDB candidate")
		}
		ctx, title := c.Request().Context(), c.Param("title")
		var err error
		if in.Epoch != "" || in.Manual {
			err = b.ApproveSelection(ctx, u, title, in.Epoch, in.ID, in.Manual)
		} else {
			err = b.Approve(ctx, u, title, in.ID)
		}
		if err == nil && enqueueMetadata != nil {
			id, needed, lookupErr := b.MetadataTarget(ctx, u, title, in.Epoch)
			if lookupErr == nil && needed && id == in.ID {
				scheduleAfterCommit(ctx, id)
			}
		}
		return nil, err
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
