INSERT INTO storefronts(name, display_name) VALUES ('romm','RomM') ON CONFLICT DO NOTHING;

CREATE TABLE retro_connections (
    id uuid PRIMARY KEY,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider text NOT NULL,
    base_url text NOT NULL,
    external_account_id bigint NOT NULL,
    credentials_cipher text NOT NULL,
    physical_collection_id bigint,
    revision bigint NOT NULL DEFAULT 1,
    last_success_at timestamptz,
    sessions_available boolean,
    UNIQUE (user_id, provider)
);

CREATE TABLE retro_platforms (
    connection_id uuid NOT NULL REFERENCES retro_connections ON DELETE CASCADE,
    external_id bigint NOT NULL,
    slug text NOT NULL,
    igdb_id integer,
    ra_id bigint,
    platform text REFERENCES platforms(name) ON DELETE SET NULL,
    PRIMARY KEY (connection_id, external_id)
);

CREATE TABLE retro_titles (
    connection_id uuid NOT NULL,
    external_id bigint NOT NULL,
    platform_id bigint NOT NULL,
    title text NOT NULL,
    igdb_id integer,
    ra_id bigint,
    ra_hash text,
    variant_data jsonb NOT NULL,
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    available boolean NOT NULL DEFAULT true,
    PRIMARY KEY (connection_id, external_id),
    FOREIGN KEY (connection_id, platform_id) REFERENCES retro_platforms ON DELETE CASCADE
);

CREATE TABLE retro_links (
    connection_id uuid NOT NULL,
    external_id bigint NOT NULL,
    igdb_id integer,
    user_game_platform_id text REFERENCES user_game_platforms ON DELETE SET NULL,
    match_state text NOT NULL CHECK (match_state IN ('pending','matched','conflict')),
    match_method text NOT NULL,
    PRIMARY KEY (connection_id, external_id),
    FOREIGN KEY (connection_id, external_id) REFERENCES retro_titles ON DELETE CASCADE
);

CREATE TABLE retro_collection_memberships (
    connection_id uuid NOT NULL,
    collection_id bigint NOT NULL,
    collection_name text NOT NULL,
    external_id bigint NOT NULL,
    PRIMARY KEY (connection_id, collection_id, external_id),
    FOREIGN KEY (connection_id, external_id) REFERENCES retro_titles ON DELETE CASCADE
);

CREATE TABLE retro_observations (
    connection_id uuid NOT NULL,
    external_id bigint NOT NULL,
    metric text NOT NULL,
    value jsonb NOT NULL,
    observed_at timestamptz NOT NULL DEFAULT now(),
    superseded_at timestamptz,
    FOREIGN KEY (connection_id, external_id) REFERENCES retro_titles ON DELETE CASCADE
);
CREATE UNIQUE INDEX retro_current_metric ON retro_observations(connection_id,external_id,metric)
    WHERE superseded_at IS NULL;

CREATE TABLE retro_events (
    connection_id uuid NOT NULL REFERENCES retro_connections ON DELETE CASCADE,
    external_event_key text NOT NULL,
    external_rom_id bigint,
    device_id text,
    started_at timestamptz NOT NULL,
    ended_at timestamptz NOT NULL,
    duration_ms bigint NOT NULL CHECK (duration_ms >= 0),
    source_updated_at timestamptz NOT NULL,
    PRIMARY KEY (connection_id, external_event_key)
);
CREATE INDEX retro_events_rom ON retro_events(connection_id,external_rom_id);
