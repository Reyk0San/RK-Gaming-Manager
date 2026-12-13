ALTER TABLE xbox_titles ADD COLUMN raw_devices text[] NOT NULL DEFAULT '{}',
 ADD COLUMN category text NOT NULL DEFAULT 'unknown',
 ADD COLUMN match_level text NOT NULL DEFAULT 'none',
 ADD COLUMN candidates jsonb NOT NULL DEFAULT '[]';
ALTER TABLE xbox_run_titles ADD COLUMN is_new boolean;
ALTER TABLE xbox_sync_work ADD COLUMN outcome text;
ALTER TABLE xbox_sync_runs ADD COLUMN summary jsonb, ADD COLUMN recoverable_errors integer NOT NULL DEFAULT 0;
ALTER TABLE xbox_titles ADD COLUMN match_key text, ADD COLUMN matched_at timestamptz;
