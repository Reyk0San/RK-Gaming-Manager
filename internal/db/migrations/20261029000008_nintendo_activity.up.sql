CREATE TABLE nintendo_activities (
    id uuid PRIMARY KEY,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    profile_key text NOT NULL,
    activity_key text NOT NULL,
    identity_data jsonb NOT NULL,
    UNIQUE (user_id, profile_key, activity_key)
);

-- The empty slot is the lifetime total. Other slots are ISO calendar dates.
CREATE TABLE nintendo_observations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    activity_id uuid NOT NULL REFERENCES nintendo_activities(id) ON DELETE CASCADE,
    slot text NOT NULL,
    payload jsonb NOT NULL,
    state text NOT NULL CHECK (state IN ('active','superseded','stale','conflict')),
    from_csv boolean NOT NULL,
    from_json boolean NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    CHECK (from_csv OR from_json)
);
CREATE UNIQUE INDEX nintendo_active_slot ON nintendo_observations(activity_id,slot) WHERE state='active';
CREATE INDEX nintendo_history ON nintendo_observations(activity_id,id);
