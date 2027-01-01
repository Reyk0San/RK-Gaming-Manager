-- Keep observed time separate from dates. Credit only the portion of a
-- duration which cannot overlap an earlier interval. A group can never
-- contribute less than its largest reading, even with nested paused sessions.
CREATE VIEW retro_session_intervals AS
WITH sessions AS (
    SELECT c.user_id, c.id AS connection_id, p.id AS copy_id,p.game_id,p.platform,e.external_event_key,
           e.started_at, e.ended_at, e.duration_ms, max(e.ended_at) OVER (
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
)
SELECT user_id,connection_id,game_id,platform,slot,
       (array_agg(copy_id ORDER BY duration_ms DESC,external_event_key))[1] AS copy_id,
       min(started_at) AS started_at,max(ended_at) AS ended_at,
       greatest(max(duration_ms),sum(greatest(0,duration_ms -
          greatest(0,ceil(extract(epoch FROM (previous_end-started_at))*1000))))) AS ms,
       count(*)>1 AS overlapping
FROM numbered GROUP BY user_id,connection_id,game_id,platform,slot;

CREATE OR REPLACE VIEW retro_session_totals AS
SELECT user_id,connection_id,game_id,platform,copy_id,sum(ms) AS duration_ms,bool_or(overlapping) AS estimated
FROM retro_session_intervals GROUP BY user_id,connection_id,game_id,platform,copy_id;

-- One cumulative high-water mark per account, game and platform. Its
-- observation time is an upper bound, not an invented play session.
CREATE OR REPLACE VIEW retro_metrics AS
WITH intervals AS MATERIALIZED (SELECT * FROM retro_session_intervals),
measured AS (
    SELECT user_id,game_id,platform,copy_id,connection_id,sum(ms) AS duration_ms,
           min(started_at) AS first_session,max(ended_at) AS last_session,bool_or(overlapping) AS estimated
    FROM intervals GROUP BY user_id,game_id,platform,copy_id,connection_id
), awards AS (
    SELECT c.user_id,p.id AS copy_id,p.game_id,p.platform,c.id AS connection_id,
           s.external_id,s.earned,s.total,s.playtime_seconds,
           row_number() OVER (PARTITION BY c.user_id,p.game_id,p.platform
              ORDER BY s.playtime_seconds DESC NULLS LAST,s.external_id) AS priority,
           (SELECT min(o.observed_at) FROM retro_observations o WHERE o.connection_id=c.id
             AND o.external_id=s.external_id AND o.metric='ra_progress'
             AND o.value->'seconds'=to_jsonb(s.playtime_seconds)) AS captured_at
    FROM retro_links l
    JOIN retro_connections c ON c.id=l.connection_id AND c.provider='retroachievements'
    JOIN retro_ra_progress s ON s.connection_id=c.id AND s.external_id=l.external_id
    JOIN retro_copies p ON p.id=l.user_game_platform_id AND p.user_id=c.user_id AND p.game_id=l.igdb_id
    WHERE l.match_state='matched'
), coverage AS (
    SELECT a.*,x.measured_ms,x.before_ms,
           CASE WHEN a.priority=1 THEN a.playtime_seconds::numeric*1000-coalesce(x.before_ms,0) END AS extra
    FROM awards a LEFT JOIN LATERAL (
        SELECT sum(i.ms) measured_ms,
          sum(i.ms) FILTER (WHERE a.captured_at IS NULL OR i.started_at<a.captured_at) before_ms
        FROM intervals i WHERE i.user_id=a.user_id AND i.game_id=a.game_id AND i.platform=a.platform
    ) x ON true
)
SELECT coalesce(t.user_id,a.user_id) AS user_id,coalesce(t.copy_id,a.copy_id) AS copy_id,
       t.connection_id AS romm_connection, a.connection_id AS ra_connection,a.external_id AS ra_id,
       t.duration_ms AS session_ms,a.playtime_seconds AS cumulative_seconds,
       CASE WHEN a.extra>0 THEN coalesce(t.duration_ms,0)+a.extra
            WHEN a.extra=0 AND a.measured_ms IS NULL THEN 0
            ELSE t.duration_ms END AS selected_ms,
       CASE WHEN a.extra>0 AND a.measured_ms IS NOT NULL AND
                  (a.measured_ms>coalesce(a.before_ms,0) OR a.measured_ms>coalesce(t.duration_ms,0)) THEN 'retro_combined'
            WHEN a.extra>0 OR (a.extra=0 AND a.measured_ms IS NULL) THEN 'ra_cumulative'
            WHEN t.estimated THEN 'romm_estimated' WHEN t.duration_ms IS NOT NULL THEN 'romm_measured'
            ELSE 'unknown' END AS time_source,
       a.earned,a.total,t.first_session,t.last_session,a.captured_at,
       t.estimated AS session_estimated
FROM measured t FULL JOIN coverage a ON a.copy_id=t.copy_id AND a.user_id=t.user_id;
