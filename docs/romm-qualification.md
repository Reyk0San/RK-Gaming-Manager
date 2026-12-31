# Qualification RomM 5.5.2 sur Sanctuary

## RET-INC-01 — Dates des sessions

Le relevé anonymisé de Sanctuary contient 30 sessions, avec 90 valeurs
`start_time`, `end_time` et `updated_at` au format `YYYY-MM-DDTHH:MM:SS`.
Le décodage JSON standard de Go attend un décalage explicite pour ces
champs `time.Time`. Sur le checkpoint daf9e7c, une seule date sans décalage
invalide toute la page avant la transaction d’import. Le worker signale
alors « RomM sync failed ». Les dates `rom_user.last_played` ont un format
distinct et ne sont pas concernées.

Le client applique la convention UTC de [RomM 5.5.2](https://github.com/rommapp/romm/blob/5.5.2/backend/handler/database/play_sessions_handler.py)
et de [to_utc](https://github.com/rommapp/romm/blob/5.5.2/backend/utils/datetime.py)
aux trois champs de session sans fuseau. Un décalage explicite conserve
son instant. Une date invalide bloque toujours la page. Seul `duration_ms`
fournit la durée mesurée.

La fixture `internal/services/romm/testdata/play-sessions-5.5.2.json`
reproduit la structure observée avec des valeurs synthétiques. Sa durée
de 30 minutes diffère volontairement de l’intervalle d’une heure.
Les tests TestRomM552Session et TestRomMImport reproduisent l’échec
avant correction puis vérifient les instants UTC et la persistance.

Utiliser une instance **RK de qualification** avec sa propre base PostgreSQL, son worker River et ses clés de test. Utiliser uniquement des lectures sur Sanctuary. Consigner le SHA de la branche, la version RomM, le nombre de ROMs visibles et la date du contrôle. Garder les identifiants, les en-têtes et les fichiers de configuration locaux hors du rapport.

## Préparation

1. Configurer `RK_ROMM_URL` sur le serveur et le worker RK avec l'origine HTTPS approuvée de Sanctuary, préfixe du proxy inclus, sans suffixe `/api`. Vérifier le certificat, la résolution depuis le conteneur et l'accès direct sans redirection. Prévoir un catalogue IGDB RK configuré pour vérifier les jeux absents du cache local.
2. Utiliser un jeton client RomM existant associé au compte voulu. Les lectures demandent `me.read`, `platforms.read`, `roms.read`, `collections.read`, puis `roms.user.read` et `devices.read` pour les sessions de tous les appareils. Si le jeton manque, interrompre cette qualification et demander sa configuration au propriétaire via son gestionnaire de secrets.
3. Relever dans RomM un jeu avec variantes régionales, deux éditions distinctes, un jeu sans IGDB, un exemple avec RA ID et hash, une collection personnelle et, le cas échéant, la collection personnelle réservée aux supports physiques. Désigner cette dernière uniquement si toutes ses entrées représentent des exemplaires physiques. Vérifier l'existence de sessions Windows, Android et Switch déjà enregistrées.

## Exécution dans RK de qualification

Employer un client HTTP local authentifié par la session RK de test, sans historique de corps ni capture réseau. Injecter les valeurs sensibles via des variables secrètes. Les deux POST suivants ciblent RK uniquement.

1. Envoyer `POST /api/sync/romm/connect` en JSON avec le champ secret `token` et, si nécessaire, le nombre entier `physical_collection_id`. Attendre HTTP 204. Lors du renouvellement, transmettre à nouveau l'identifiant physique si applicable.
2. Envoyer `POST /api/sync/romm/sync`. Attendre HTTP 202. Suivre `GET /api/jobs/{job_id}` jusqu'à `completed`. La ligne de suivi apparaît à la prise en charge du job par River. Une nouvelle demande pendant le traitement doit retourner le même identifiant.
3. Comparer les résultats via les requêtes de lecture ci-dessous dans la base RK de qualification. Utiliser le paramètre psql `rk_user` du compte de test. Comparer les effectifs avec les ROMs visibles non regroupées. Les appartenances concernent les collections classiques du compte. Les lignes `pending` et `conflict` doivent rester sans nouvelle projection.
4. Relancer sur le même état source. Vérifier la stabilité des identifiants, des effectifs, des heures et des observations. Comparer avec un second utilisateur RK isolé. Vérifier la conservation d'une correction manuelle d'heures sur la base de test.
5. Pour chaque appareil, comparer les sessions par identifiant, date et durée mesurée. Une absence de session est à documenter comme couverture inconnue. Un refus 403 ou une route 404 sur les sessions donne `sessions_available=false`. Les heures projetées correspondent aux sessions reçues et conservées, avec la précision de la colonne RK. La valeur de complétion RomM 0 signifie « non renseignée ». Les valeurs JSON nulles restent distinctes des champs omis.

```sql
SELECT c.last_success_at, c.sessions_available, p.slug, p.platform,
       l.match_state, l.match_method, count(*) AS roms,
       count(DISTINCT l.user_game_platform_id) AS copies
FROM retro_connections c
JOIN retro_titles t ON t.connection_id=c.id AND t.available
JOIN retro_platforms p ON p.connection_id=c.id AND p.external_id=t.platform_id
JOIN retro_links l ON l.connection_id=c.id AND l.external_id=t.external_id
WHERE c.user_id=:'rk_user' AND c.provider='romm'
GROUP BY 1,2,3,4,5,6 ORDER BY 3,5,6;

SELECT m.collection_id, count(*) AS memberships
FROM retro_collection_memberships m JOIN retro_connections c ON c.id=m.connection_id
WHERE c.user_id=:'rk_user' AND c.provider='romm' GROUP BY 1;

SELECT e.external_rom_id, e.device_id, count(*) AS sessions,
       sum(e.duration_ms) AS measured_ms, max(e.ended_at) AS latest_end
FROM retro_events e JOIN retro_connections c ON c.id=e.connection_id
WHERE c.user_id=:'rk_user' AND c.provider='romm' GROUP BY 1,2;

SELECT o.external_id, o.metric, o.value, o.observed_at
FROM retro_observations o JOIN retro_connections c ON c.id=o.connection_id
WHERE c.user_id=:'rk_user' AND c.provider='romm' AND o.superseded_at IS NULL
ORDER BY 1,2;
```

En cas d'écart, conserver le code HTTP, les compteurs et les identifiants techniques nécessaires au diagnostic. Arrêter la qualification en cas de mélange entre utilisateurs, de création d'une copie à partir d'une association ambiguë ou de double comptage. Tester les pannes et les réponses malformées exclusivement sur fixtures.
