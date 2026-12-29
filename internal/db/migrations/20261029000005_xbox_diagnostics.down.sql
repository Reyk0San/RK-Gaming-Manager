ALTER TABLE xbox_sync_runs DROP COLUMN summary, DROP COLUMN recoverable_errors;
ALTER TABLE xbox_sync_work DROP COLUMN outcome;
ALTER TABLE xbox_run_titles DROP COLUMN is_new;
ALTER TABLE xbox_titles DROP COLUMN candidates, DROP COLUMN match_level, DROP COLUMN category, DROP COLUMN raw_devices;
ALTER TABLE xbox_titles DROP COLUMN match_key, DROP COLUMN matched_at;
