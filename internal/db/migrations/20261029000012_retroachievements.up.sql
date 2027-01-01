ALTER TABLE retro_connections
    ADD COLUMN account_ulid text,
    ADD COLUMN display_name text,
    ADD COLUMN hardcore_points bigint,
    ADD COLUMN softcore_points bigint;

CREATE TABLE retro_ra_progress (
    connection_id uuid NOT NULL,
    external_id bigint NOT NULL,
    total integer NOT NULL,
    earned integer NOT NULL,
    hardcore integer NOT NULL,
    softcore_only integer GENERATED ALWAYS AS (earned-hardcore) STORED,
    completion text,
    completion_hardcore text,
    award text,
    award_at timestamptz,
    last_played timestamptz,
    last_unlock timestamptz,
    playtime_seconds bigint CHECK (playtime_seconds >= 0),
    fingerprint jsonb NOT NULL,
    fetched_at timestamptz NOT NULL DEFAULT now(),
    hashes text[],
    PRIMARY KEY (connection_id,external_id),
    FOREIGN KEY (connection_id,external_id) REFERENCES retro_titles ON DELETE CASCADE,
    CHECK (total >= earned AND earned >= hardcore AND hardcore >= 0)
);

CREATE TABLE retro_achievements (
    connection_id uuid NOT NULL,
    external_id bigint NOT NULL,
    achievement_id bigint NOT NULL,
    title text NOT NULL,
    description text NOT NULL,
    badge text NOT NULL,
    points integer NOT NULL CHECK (points >= 0),
    earned_at timestamptz,
    hardcore_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    PRIMARY KEY (connection_id,external_id,achievement_id),
    FOREIGN KEY (connection_id,external_id) REFERENCES retro_ra_progress ON DELETE CASCADE
);

-- Events are derived from the same unique achievement. A simultaneous
-- hardcore unlock is a single event. A later upgrade keeps both dates.
CREATE VIEW retro_ra_events AS
 SELECT connection_id,external_id,achievement_id,'softcore'::text AS kind,earned_at AS occurred_at
 FROM retro_achievements WHERE earned_at IS NOT NULL AND (hardcore_at IS NULL OR earned_at < hardcore_at)
 UNION ALL
 SELECT connection_id,external_id,achievement_id,'hardcore',hardcore_at
 FROM retro_achievements WHERE hardcore_at IS NOT NULL
 UNION ALL
 SELECT connection_id,external_id,NULL::bigint,award,award_at
 FROM retro_ra_progress WHERE award IS NOT NULL AND award_at IS NOT NULL;

-- Candidates only. Keep the ROM identity and provider claims separate.
CREATE VIEW retro_ra_candidates AS
 SELECT ra.user_id, a.connection_id, a.external_id AS ra_id, r.connection_id AS romm_connection_id,
        r.external_id AS rom_id, r.igdb_id AS rom_igdb_id,
        CASE WHEN l.match_state='matched' THEN l.igdb_id END AS verified_igdb_id,
        CASE WHEN r.ra_id=a.external_id THEN 'ra_id' ELSE 'ra_hash' END AS evidence,
        (r.ra_id IS NOT NULL AND r.ra_id<>a.external_id)
          OR (p.ra_id IS NOT NULL AND p.ra_id<>a.platform_id)
          OR COALESCE(l.match_state='conflict',false) AS conflict
 FROM retro_connections ra
 JOIN retro_titles a ON a.connection_id=ra.id
 JOIN retro_ra_progress s ON s.connection_id=a.connection_id AND s.external_id=a.external_id
 JOIN retro_connections romm ON romm.user_id=ra.user_id AND romm.provider='romm'
 JOIN retro_titles r ON r.connection_id=romm.id AND r.available
   AND (r.ra_id=a.external_id OR lower(r.ra_hash)=ANY(s.hashes))
 JOIN retro_platforms p ON p.connection_id=r.connection_id AND p.external_id=r.platform_id
 LEFT JOIN retro_links l ON l.connection_id=r.connection_id AND l.external_id=r.external_id
 WHERE ra.provider='retroachievements';
CREATE INDEX retro_romm_candidate_id ON retro_titles(connection_id,ra_id);
CREATE INDEX retro_romm_candidate_hash ON retro_titles(connection_id,lower(ra_hash));
