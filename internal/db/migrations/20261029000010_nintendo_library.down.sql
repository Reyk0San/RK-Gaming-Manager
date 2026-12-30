UPDATE user_game_platforms p SET hours_played=m.hours_played
FROM nintendo_activities a
LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=a.platform_id
JOIN progress_observations o ON o.user_game_platform_id=a.platform_id AND o.source_account_id='nintendo:'||a.id::text
WHERE p.id=a.platform_id;
DELETE FROM progress_observations o USING nintendo_activities a
WHERE o.user_game_platform_id=a.platform_id AND o.source_account_id='nintendo:'||a.id::text;
ALTER TABLE nintendo_activities DROP COLUMN platform_id;
