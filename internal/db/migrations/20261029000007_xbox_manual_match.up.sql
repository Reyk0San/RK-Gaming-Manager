-- Record the user's decision separately from the prunable metadata reference.
ALTER TABLE xbox_titles ADD COLUMN manual_igdb_id integer CHECK (manual_igdb_id > 0);
UPDATE xbox_titles t SET manual_igdb_id=e.resolved_igdb_id
FROM external_games e WHERE e.id=t.external_game_id AND t.match_level='manual' AND e.resolved_igdb_id IS NOT NULL;
CREATE INDEX xbox_titles_manual_igdb_idx ON xbox_titles(manual_igdb_id) WHERE manual_igdb_id IS NOT NULL;
