-- Stable keys for successive observations, even when a value returns to zero.
ALTER TABLE retro_observations ADD COLUMN observation_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY;
ALTER TABLE retro_links ADD COLUMN decided_at timestamptz;
CREATE INDEX retro_links_by_copy ON retro_links(user_game_platform_id);
CREATE INDEX retro_events_by_time ON retro_events(connection_id,started_at);

-- A copy is eligible only inside its owner's library. Keep an existing
-- storefront's external identity and reject a contradictory catalogue link.
CREATE VIEW retro_copies AS
SELECT g.user_id, g.game_id, p.id, p.platform, p.storefront, p.external_game_id, p.created_at
FROM user_games g JOIN user_game_platforms p ON p.user_game_id=g.id
LEFT JOIN external_games e ON e.id=p.external_game_id AND e.user_id=g.user_id AND e.storefront=p.storefront
WHERE p.external_game_id IS NULL OR (e.id IS NOT NULL AND
    (e.resolved_igdb_id IS NULL OR e.resolved_igdb_id=g.game_id));

-- Collapse overlapping reports into connected intervals. The largest measured
-- duration in an interval is a conservative estimate, never the wall-clock span.
CREATE VIEW retro_session_totals AS
WITH sessions AS (
    SELECT c.user_id, c.id AS connection_id, p.id AS copy_id,p.game_id,p.platform,e.external_event_key,
           e.started_at, e.duration_ms, max(e.ended_at) OVER (
             PARTITION BY c.id,p.game_id,p.platform ORDER BY e.started_at,e.external_event_key
             ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS previous_end
    FROM retro_events e
    JOIN retro_connections c ON c.id=e.connection_id AND c.provider='romm'
    JOIN retro_links l ON l.connection_id=c.id AND l.external_id=e.external_rom_id AND l.match_state='matched'
    JOIN retro_titles t ON t.connection_id=c.id AND t.external_id=l.external_id
    JOIN retro_platforms rp ON rp.connection_id=c.id AND rp.external_id=t.platform_id
    JOIN retro_copies p ON p.id=l.user_game_platform_id AND p.user_id=c.user_id
         AND p.game_id=l.igdb_id AND p.platform=rp.platform
), numbered AS (
    SELECT *, count(*) FILTER (WHERE previous_end IS NULL OR previous_end<=started_at)
           OVER (PARTITION BY connection_id,game_id,platform ORDER BY started_at,external_event_key) AS slot
    FROM sessions
), intervals AS (
    SELECT user_id,connection_id,game_id,platform,slot,
           (array_agg(copy_id ORDER BY duration_ms DESC,external_event_key))[1] AS copy_id,
           max(duration_ms) AS ms,count(*)>1 AS overlapping
    FROM numbered GROUP BY user_id,connection_id,game_id,platform,slot
)
SELECT user_id,connection_id,game_id,platform,copy_id,sum(ms) AS duration_ms,bool_or(overlapping) AS estimated
FROM intervals GROUP BY user_id,connection_id,game_id,platform,copy_id;

-- One RA set can supply a single copy. Multiple competing sets remain
-- unprojected until an explicit decision resolves them.
CREATE VIEW retro_metrics AS
WITH measured AS MATERIALIZED (SELECT * FROM retro_session_totals),
awards AS (
    SELECT c.user_id,p.id AS copy_id,c.id AS connection_id,
           s.external_id,s.earned,s.total,s.playtime_seconds,
           s.playtime_seconds>0 AND NOT EXISTS (
               SELECT 1 FROM measured other WHERE other.user_id=c.user_id
               AND other.game_id=p.game_id AND other.platform=p.platform
           ) AS use_cumulative
    FROM retro_links l
    JOIN retro_connections c ON c.id=l.connection_id AND c.provider='retroachievements'
    JOIN retro_ra_progress s ON s.connection_id=c.id AND s.external_id=l.external_id
    JOIN retro_copies p ON p.id=l.user_game_platform_id AND p.user_id=c.user_id AND p.game_id=l.igdb_id
    WHERE l.match_state='matched'
)
SELECT coalesce(t.user_id,a.user_id) AS user_id,coalesce(t.copy_id,a.copy_id) AS copy_id,
       t.connection_id AS romm_connection, a.connection_id AS ra_connection,a.external_id AS ra_id,
       t.duration_ms AS session_ms,a.playtime_seconds AS cumulative_seconds,
       CASE WHEN t.duration_ms IS NOT NULL THEN t.duration_ms
            WHEN a.use_cumulative THEN a.playtime_seconds::numeric*1000 END AS selected_ms,
       CASE WHEN t.estimated THEN 'romm_estimated' WHEN t.duration_ms IS NOT NULL THEN 'romm_measured'
            WHEN a.use_cumulative THEN 'ra_cumulative' ELSE 'unknown' END AS time_source,
       a.earned,a.total
FROM measured t FULL JOIN awards a ON a.copy_id=t.copy_id AND a.user_id=t.user_id;
