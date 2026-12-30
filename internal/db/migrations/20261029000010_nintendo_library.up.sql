-- Only one activity may supply a platform's effective playtime.
ALTER TABLE nintendo_activities ADD COLUMN platform_id text UNIQUE
    REFERENCES user_game_platforms(id) ON DELETE SET NULL;
