DROP VIEW retro_ra_candidates, retro_ra_events;
DROP INDEX retro_romm_candidate_id, retro_romm_candidate_hash;
DROP TABLE retro_achievements, retro_ra_progress;
DELETE FROM retro_connections WHERE provider='retroachievements';
ALTER TABLE retro_connections DROP COLUMN account_ulid, DROP COLUMN display_name,
    DROP COLUMN hardcore_points, DROP COLUMN softcore_points;
