package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/services/retro"
	"github.com/drzero42/nexorious/internal/services/romm"
	"github.com/labstack/echo/v5"
)

// Explicit projections only. Neither credentials nor raw job errors belong in the UI.
func registerRetroUI(group *echo.Group, s retro.Service) {
	group.GET("/overview", func(c *echo.Context) error {
		user := auth.UserIDFromContext(c)
		c.Response().Header().Set("Cache-Control", "private, no-store")
		send := func(query string, args ...any) error {
			var body string
			err := s.DB.NewRaw("SELECT coalesce(json_agg(row_data),'[]')::text FROM ("+query+") row_data", args...).Scan(c.Request().Context(), &body)
			if err != nil {
				return echo.NewHTTPError(503, "Retro data unavailable")
			}
			return c.JSONBlob(http.StatusOK, []byte(body))
		}
		offset := 0
		if raw := c.QueryParam("offset"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				return echo.NewHTTPError(http.StatusBadRequest, "Invalid offset")
			}
			offset = n
		}
		switch c.QueryParam("view") {
		case "status":
			base := strings.TrimRight(s.Base, "/")
			if !romm.ValidBase(base) {
				base = ""
			}
			return send(`SELECT v.provider, coalesce(c.credentials_cipher<>'',false) connected,
 CASE WHEN v.provider='romm' THEN ?::text END server, c.display_name,c.physical_collection_id,
 c.last_success_at,c.sessions_available,c.hardcore_points,c.softcore_points,j.id job_id,j.status,j.completed_at,
 CASE WHEN j.error_message ILIKE '%429%' THEN 'quota'
 WHEN j.error_message ILIKE '%partial%' OR j.error_message ILIKE '%incomplete%' THEN 'partial'
 WHEN j.error_message ILIKE 'Check %' THEN 'credentials' END problem
 FROM (VALUES ('romm'),('retroachievements')) v(provider)
 LEFT JOIN retro_connections c ON c.user_id=? AND c.provider=v.provider
 LEFT JOIN LATERAL (SELECT id,status,completed_at,error_message FROM jobs WHERE user_id=c.user_id AND source=v.provider AND job_type='sync' ORDER BY started_at DESC LIMIT 1) j ON true`, base, user)
		case "copies":
			return send(`SELECT p.id,p.game_id,g.title,p.platform,p.storefront FROM retro_copies p
 JOIN games g ON g.id=p.game_id JOIN retro_connections c ON c.user_id=p.user_id AND c.provider=?
 JOIN retro_titles t ON t.connection_id=c.id AND t.external_id=?
 JOIN retro_platforms rp ON rp.connection_id=c.id AND rp.external_id=t.platform_id
 WHERE p.user_id=? AND strpos(lower(g.title),lower(?))>0
 AND NOT (c.provider='retroachievements' AND t.external_id=7212 AND p.game_id=1520)
 AND (c.provider<>'romm' OR t.igdb_id IS NULL OR t.igdb_id=p.game_id) AND
 ((c.provider='romm' AND rp.platform=p.platform) OR (c.provider='retroachievements' AND EXISTS(
 SELECT 1 FROM retro_connections m JOIN retro_platforms mp ON mp.connection_id=m.id
 WHERE m.user_id=c.user_id AND m.provider='romm' AND mp.platform=p.platform AND mp.ra_id=t.platform_id)))
 ORDER BY g.title,p.id LIMIT 26 OFFSET ?`, c.QueryParam("provider"), c.QueryParam("id"), user, c.QueryParam("search"), offset)
		case "achievements":
			return send(`SELECT a.achievement_id,a.title,a.description,a.badge,a.points,a.earned_at,a.hardcore_at
 FROM retro_connections c JOIN retro_achievements a ON a.connection_id=c.id
 WHERE c.user_id=? AND c.provider='retroachievements' AND a.external_id=? AND a.active
 ORDER BY greatest(a.earned_at,a.hardcore_at) DESC NULLS LAST,a.achievement_id LIMIT 26 OFFSET ?`, user, c.QueryParam("id"), offset)
		case "titles":
			query := `SELECT c.provider,t.external_id,t.title,t.available,t.variant_data,coalesce(rp.platform,rp.slug) platform,
 l.match_state,l.match_method,t.igdb_id source_igdb,p.id copy_id,g.title target,p.storefront,p.game_id,
 s.total,s.earned,s.hardcore,s.softcore_only,s.award,s.award_at,s.last_unlock,s.fetched_at,
 greatest(s.last_played,(SELECT max(e.ended_at) FROM retro_events e WHERE e.connection_id=c.id AND e.external_rom_id=t.external_id),
 (SELECT (o.value#>>'{}')::timestamptz FROM retro_observations o WHERE o.connection_id=c.id AND o.external_id=t.external_id AND o.metric='last_played' AND o.superseded_at IS NULL)) last_played,
 (SELECT o.value FROM retro_observations o WHERE o.connection_id=c.id AND o.external_id=t.external_id AND o.metric='completion' AND o.superseded_at IS NULL) completion,
 m.selected_ms,m.time_source,m.session_ms,m.cumulative_seconds,m.first_session,m.last_session,
 m.captured_at,m.session_estimated,t.ra_id,t.ra_hash,
 (SELECT o.value->>'duration_state' FROM retro_observations o WHERE o.connection_id=m.ra_connection
  AND o.external_id=m.ra_id AND o.metric='ra_progress' AND o.superseded_at IS NULL) duration_state
 FROM retro_connections c JOIN retro_titles t ON t.connection_id=c.id
 JOIN retro_platforms rp ON rp.connection_id=c.id AND rp.external_id=t.platform_id
 LEFT JOIN retro_links l ON l.connection_id=c.id AND l.external_id=t.external_id
 LEFT JOIN retro_copies p ON p.user_id=c.user_id AND p.id=l.user_game_platform_id AND l.match_state='matched' AND p.game_id=l.igdb_id
 LEFT JOIN games g ON g.id=p.game_id
 LEFT JOIN retro_ra_progress s ON s.connection_id=c.id AND s.external_id=t.external_id
 LEFT JOIN retro_metrics m ON m.user_id=c.user_id AND m.copy_id=p.id
 WHERE c.user_id=?`
			if game := c.QueryParam("game"); game != "" {
				return send(query+` AND p.id IN (SELECT id FROM user_game_platforms WHERE user_game_id=?) ORDER BY p.id,c.provider,t.external_id`, user, game)
			}
			return send(query+` AND c.provider=? AND strpos(lower(t.title),lower(?))>0
 ORDER BY CASE WHEN l.match_method='excluded' THEN 3 WHEN l.match_state='conflict' THEN 0 WHEN p.id IS NULL THEN 1 ELSE 2 END,t.title,t.external_id LIMIT 26 OFFSET ?`, user, c.QueryParam("provider"), c.QueryParam("search"), offset)
		default:
			return echo.NewHTTPError(400, "Unknown view")
		}
	})
	group.POST("/disconnect", func(c *echo.Context) error {
		provider := c.QueryParam("provider")
		if provider != "romm" && provider != "retroachievements" {
			return echo.NewHTTPError(400, "Unknown provider")
		}
		_, err := s.DB.NewRaw("UPDATE retro_connections SET credentials_cipher='',revision=revision+1 WHERE user_id=? AND provider=?", auth.UserIDFromContext(c), provider).Exec(c.Request().Context())
		if err != nil {
			return echo.NewHTTPError(503, "Disconnect unavailable")
		}
		return c.NoContent(204)
	})
}
