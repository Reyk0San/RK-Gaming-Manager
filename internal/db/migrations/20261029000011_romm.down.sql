DROP TABLE retro_events, retro_observations, retro_collection_memberships, retro_links, retro_titles, retro_platforms, retro_connections;
-- Imported library copies survive rollback.
DELETE FROM storefronts WHERE name='romm' AND NOT EXISTS
    (SELECT 1 FROM user_game_platforms WHERE storefront='romm');
