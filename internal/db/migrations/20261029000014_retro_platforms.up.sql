-- Do not duplicate an existing custom catalogue entry for the same IGDB system.
WITH catalog(name,display_name,igdb_platform_id) AS (VALUES
 ('sega-master-system','Sega Master System',64),
 ('sega-game-gear','Sega Game Gear',35),
 ('sega-saturn','Sega Saturn',32),
 ('sega-32x','Sega 32X',30),
 ('sega-cd','Sega CD',78),
 ('nintendo-super-famicom','Super Famicom',58),
 ('snk-neo-geo-aes','Neo Geo AES',80),
 ('snk-neo-geo-pocket','Neo Geo Pocket',119),
 ('snk-neo-geo-pocket-color','Neo Geo Pocket Color',120)
), added AS (
 INSERT INTO platforms(name,display_name,igdb_platform_id,default_storefront)
 SELECT name,display_name,igdb_platform_id,'physical' FROM catalog c
 WHERE NOT EXISTS (SELECT 1 FROM platforms p WHERE p.igdb_platform_id=c.igdb_platform_id)
 ON CONFLICT DO NOTHING RETURNING name
)
INSERT INTO platform_storefronts(platform,storefront)
SELECT name,'physical' FROM added ON CONFLICT DO NOTHING;
