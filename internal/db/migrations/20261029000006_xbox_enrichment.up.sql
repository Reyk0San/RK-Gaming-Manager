ALTER TABLE progress_observations ADD COLUMN projected_at timestamptz;
ALTER TABLE xbox_titles ADD COLUMN platform_conflict boolean NOT NULL DEFAULT false,
 ADD COLUMN store_diagnostic text,
 ADD COLUMN store_checked_at timestamptz,
 ADD COLUMN store_checked_product text,
 ADD COLUMN last_attempt_at timestamptz;
ALTER TABLE xbox_sync_runs ADD COLUMN catalog_requests integer NOT NULL DEFAULT 0;
UPDATE xbox_titles SET platforms = ARRAY(
 SELECT DISTINCT unnest(platforms || ARRAY['xbox-one']) ORDER BY 1
) WHERE EXISTS (SELECT 1 FROM unnest(raw_devices) d WHERE lower(trim(d)) = 'durango');
