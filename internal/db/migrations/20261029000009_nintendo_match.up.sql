ALTER TABLE nintendo_activities ADD COLUMN igdb_id integer CHECK (igdb_id > 0);
