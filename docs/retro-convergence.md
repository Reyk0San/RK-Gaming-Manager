# Convergence RomM et RetroAchievements · Phase 6.5

## Identités et corrections

La clé logique du jeu dans RK associe utilisateur, jeu IGDB et plateforme RK. Les exemplaires conservent leurs identifiants propres, y compris les exemplaires physiques et numériques. Les identités sources restent sous la clé (connexion, identifiant externe). Une association RomM vérifiée nécessite un jeu IGDB compatible avec la plateforme. Une attribution à une copie RK déjà liée à une boutique vérifie aussi le propriétaire, la boutique et l'identifiant IGDB résolu du jeu externe.

Le rapprochement RA exploite les RA ID et les hashes de fichiers pris en charge, à l'intérieur du compte RK. Les hashes sont mis en cache dès la lecture des jeux avec succès pour permettre l'import de RA avant RomM. Une correspondance automatique exige une console RA confirmée par la plateforme RomM et une seule copie compatible parmi les liens vérifiés. Les variantes conservent leurs régions, langues, révisions et identités. Le titre sert uniquement à l'affichage. Une preuve manquante donne `pending`. Une contradiction ou plusieurs cibles donnent `conflict`. Un jeu RA isolé reste consultable dans les tables sources sans création d'exemplaire.

La route authentifiée `POST /api/sync/romm/association` accepte les champs JSON suivants.

| Champ | Valeur |
|---|---|
| provider | romm ou retroachievements |
| external_id | Identifiant numérique de la ROM ou du jeu RA |
| user_game_platform_id | Identifiant d'une copie existante du compte, compatible avec le système |
| exclude | true pour suspendre le lien, en omettant la cible |

Une décision explicite peut corriger un mauvais identifiant source vers une autre édition compatible. Le serveur vérifie la propriété de la copie et la plateforme. Un succès renvoie 204, une association incompatible renvoie 409. Renvoyer une cible valide pour remplacer une décision ou annuler une exclusion. La décision reste prioritaire aux synchronisations ultérieures. Un changement de cible recalcule aussi l'ancienne copie. Aucun jeu de bibliothèque n'est supprimé.

## Arbitrage et provenance

Les choix automatiques sont consultables dans `retro_metrics`. Les corrections de `progress_manual_overrides` restent prioritaires, y compris zéro. Les copies pilotées par une identité externe de boutique, une activité Nintendo ou une autre observation automatique sont protégées.

- **Succès** — RA fournit le compteur unique et le total. Les succès Hardcore appartiennent déjà au compteur général. Le pourcentage de complétion déclaré dans RomM reste une observation séparée. Le statut de jeu personnel et les notes restent sous contrôle de RK.
- **Sessions mesurées** — chaque session RomM est identifiée par connexion et identifiant de session. Les intervalles disjoints utilisent la durée déclarée en millisecondes. Les dates ne servent jamais à calculer la durée.
- **Chevauchement** — pour le même compte, jeu et système, chaque groupe d'intervalles qui se chevauchent conserve uniquement sa durée déclarée la plus longue dans le total. Une égalité est départagée par la clé de session. Cette estimation prudente peut sous-évaluer des activités légitimes simultanées ou partiellement superposées. Les rapports bruts restent dans `retro_events`.
- **Cumul RA** — en l'absence de session exploitable pour le même jeu et système, une copie associée peut utiliser le cumul positif RA en secondes. Celui-ci ne s'ajoute jamais aux sessions. Une baisse du compteur est conservée dans les observations, la valeur cumulative de référence conserve le maximum historique. Les points et les dates de succès restent indépendants des durées.
- **Valeurs inconnues** — la mesure RA brute distingue champ absent, null, zéro fournisseur et valeur positive. Le zéro RA peut être une valeur de repli, tandis qu'une session RomM mesurée à zéro reste valide. Une durée de session obligatoire manquante invalide la réponse. Une panne ou un accès refusé aux sessions conserve les mesures précédentes.
- **RetroArch** — la synchronisation des sauvegardes WebDAV ne garantit pas la remontée des sessions Windows, Android ou Switch. Une session enregistrée peut donc être précise avec une couverture historique incomplète. Vérifier cette couverture lors de la qualification réelle.

## Données pour le journal

| Fait | Source et clé stable | Date |
|---|---|---|
| Première session observée | Plus ancienne session connue du jeu et de la plateforme, clé source conservée | started_at |
| Session | retro_events, connexion et external_event_key | started_at et ended_at |
| Succès | retro_ra_events, connexion, jeu, succès et mode | occurred_at |
| Progression | retro_observations, observation_id et identifiants sources | observed_at, date de collecte |
| Complétion ou maîtrise | retro_ra_events et historique ra_progress, connexion, jeu et type | date du fournisseur si présente |
| Ajout à la bibliothèque | user_games.id et user_game_platforms.id | created_at de chaque ligne |

Une première session connue ne prouve pas une date de début historique. Un déblocage direct Hardcore produit un seul événement. Une amélioration ultérieure conserve les deux dates. Les variations de progression et les récompenses successives observées sont historisées au changement de contenu. Une date de collecte ne remplace jamais une date de jeu absente.

La sauvegarde PostgreSQL de RK contient les identités, décisions, observations et événements. Conserver séparément la configuration de chiffrement RK pour réutiliser les connexions après restauration.
