ALTER TABLE xbox_titles DROP COLUMN store_checked_product, DROP COLUMN store_checked_at,
 DROP COLUMN store_diagnostic, DROP COLUMN platform_conflict, DROP COLUMN last_attempt_at;
ALTER TABLE xbox_sync_runs DROP COLUMN catalog_requests;
ALTER TABLE progress_observations DROP COLUMN projected_at;
