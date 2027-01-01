DROP VIEW retro_metrics, retro_session_totals, retro_copies;
DROP INDEX retro_events_by_time, retro_links_by_copy;
DELETE FROM retro_links l USING retro_connections c
 WHERE l.connection_id=c.id AND c.provider='retroachievements';
ALTER TABLE retro_links DROP COLUMN decided_at;
ALTER TABLE retro_observations DROP COLUMN observation_id;
