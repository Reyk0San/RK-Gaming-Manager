CREATE TABLE playstation_progress_snapshots (
    external_game_id text NOT NULL REFERENCES external_games(id) ON DELETE CASCADE,
    platform text NOT NULL REFERENCES platforms(name),
    credential_tag text NOT NULL,
    playtime_seconds bigint CHECK (playtime_seconds >= 0),
    playtime_at timestamptz,
    sets jsonb CHECK (jsonb_typeof(sets) = 'array'),
    trophies_at timestamptz,
    PRIMARY KEY (external_game_id, platform, credential_tag),
    CHECK ((playtime_seconds IS NULL) = (playtime_at IS NULL)),
    CHECK ((sets IS NULL) = (trophies_at IS NULL))
);
