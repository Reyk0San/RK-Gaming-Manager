# RetroAchievements · qualification réelle 6.7

Utiliser un serveur RK de qualification, sa base PostgreSQL isolée et son worker River. Consigner le SHA de la branche, l'heure UTC et les effectifs observés. Exécuter les essais de panne uniquement sur fixtures.

## RET-INC-07 · identification du client

Sur Sanctuary, le test de profil remontait une erreur de compte. Le client traduit un refus HTTP 403 en erreur d’authentification. Depuis le conteneur, le même profil et la même clé Web ont donné les résultats suivants sur `API_GetUserProfile.php`.

| En-tête User-Agent du diagnostic Python | Ordre des paramètres | HTTP |
|---|---|---|
| Défaut de http.client | y, u | 200 |
| Go-http-client/1.1 | u, y puis y, u | 403 dans les deux cas |
| RK-Gaming-Manager/6.7.0-qual.c1 | y, u | 200 |

Le refus lié à l’identification générique a été reproduit en HTTP/1.1. Ces essais ne déterminent ni la politique du fournisseur ni la version HTTP négociée par Go. RK omettait son identification explicite. Le client commun envoie désormais `RK-Gaming-Manager/<version>` pour le profil et toutes les lectures du worker. Les refus 403 restent des erreurs. Aucun changement de quota, de clé ou de données.

La fixture ret-inc-07.json reconstitue les cinq champs et types observés avec des valeurs fictives. Le test simule le refus 403 sans conserver de corps d’erreur. Les tests de synchronisation vérifient aussi l’en-tête sur les autres endpoints. Après autorisation, reprendre sur Test connection dans le profil de qualification, synchronisation automatique décochée. Attendre la confirmation avant enregistrement. Ne jamais copier d’URL de requête, de clé ou de réponse brute.

## Connexion et synchronisation

1. Obtenir la Web API Key via les paramètres du compte RA. La stocker dans un coffre local. Dans un client HTTP sans historique ni journal des corps, injecter le secret au moment de la requête. Utiliser une session RK authentifiée en HTTPS. Exclure les URL sortantes des traces HTTP car RA transporte la clé dans la requête.
2. Envoyer à RK `POST /api/sync/retroachievements/connect` avec les champs JSON `account` (nom public ou ULID) et `api_key` (variable secrète). Attendre 204. Vérifier la résolution du profil public et la conservation de son ULID. Une clé valide autorise aussi la lecture d'autres profils publics. Le profil cible doit être choisi explicitement.
3. Envoyer `POST /api/sync/retroachievements/sync`. Attendre 202 et suivre `GET /api/jobs/{job_id}` après prise en charge par River. Relancer pendant le traitement et comparer les identifiants. Le même travail actif doit être retourné. Vérifier ensuite l'état completed et la date de réussite.
4. Comparer les résultats avec le profil RA et un échantillon de jeux. Inclure un jeu sans succès si disponible, un déblocage Softcore seul, un déblocage Hardcore direct, une amélioration ultérieure, un jeu terminé et un jeu maîtrisé. Comparer les points par succès et les totaux du profil séparément. Le compteur général comprend les succès Hardcore.
5. Contrôler les dates UTC et le cumul en secondes transmis par RA. Un zéro peut être une valeur de repli du fournisseur. Une durée absente reste inconnue en l'absence de valeur antérieure. Le cumul retenu conserve la plus grande valeur reçue sur le même compte et le même jeu. Documenter les écarts si RA corrige ce cumul à la baisse. Aucune session horaire ne peut être déduite des points, des déblocages ou de cette durée.
6. Rejouer sans changement, puis contrôler avec un autre utilisateur RK. Vérifier les mêmes effectifs par compte, la séparation des candidats RomM et la stabilité de la bibliothèque RK. Les titres absents de RomM doivent rester dans RA. Contrôler une variante régionale, un hash seul et une divergence de console. Le rapprochement définitif relève de 6.5.

## Vérification PostgreSQL en lecture seule

Définir la variable psql `rk_user` avec l'identité RK de qualification. Garder les résultats individuels dans l'environnement de test.

```sql
SELECT c.last_success_at, c.hardcore_points, c.softcore_points, t.external_id, t.title,
       t.platform_id, p.total, p.earned, p.hardcore, p.softcore_only, p.completion,
       p.completion_hardcore, p.award, p.award_at, p.last_played, p.last_unlock, p.playtime_seconds
FROM retro_connections c JOIN retro_titles t ON t.connection_id=c.id
JOIN retro_ra_progress p USING (connection_id,external_id)
WHERE c.user_id=:'rk_user' AND c.provider='retroachievements' ORDER BY t.external_id;

SELECT a.external_id, count(*) AS published,
       count(*) FILTER (WHERE a.earned_at IS NOT NULL OR a.hardcore_at IS NOT NULL) AS unlocked,
       count(*) FILTER (WHERE a.hardcore_at IS NOT NULL) AS hardcore,
       sum(a.points) FILTER (WHERE a.earned_at IS NOT NULL OR a.hardcore_at IS NOT NULL) AS points_once
FROM retro_achievements a JOIN retro_connections c ON c.id=a.connection_id
WHERE c.user_id=:'rk_user' AND a.active GROUP BY a.external_id;

SELECT e.external_id, e.achievement_id, e.kind, e.occurred_at
FROM retro_ra_events e JOIN retro_connections c ON c.id=e.connection_id
WHERE c.user_id=:'rk_user' ORDER BY e.occurred_at DESC LIMIT 50;

SELECT ra_id, rom_id, evidence, rom_igdb_id, verified_igdb_id, conflict
FROM retro_ra_candidates WHERE user_id=:'rk_user' ORDER BY ra_id, rom_id;
```

## Limites à relever

Les lectures utilisent [les endpoints officiels](https://api-docs.retroachievements.org/) de profil, progression globale, jeux récemment joués, détails de jeu et fichiers reconnus. La liste est limitée aux jeux renvoyés par ces sources. Le client demande au maximum 500 progressions et 50 jeux récents par page. RK partage un budget local d'une requête par seconde. Les détails sont relus si le résumé change, si des hashes sont nécessaires ou lors d'une synchronisation après sept jours. Le worker diffère les réponses 429 et 503 selon Retry-After avec un minimum de 60 secondes et trois reports maximum. Contrôler les jeux déjà validés après une reprise. Un écart de compte, un doublon de succès, une modification de possession ou une fuite de données entre utilisateurs bloque la qualification.
