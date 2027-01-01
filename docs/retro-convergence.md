# Convergence RomM et RetroAchievements · Phase 6.7.E3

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
| create_igdb_id | Identifiant numérique IGDB vérifié pour une copie manquante |
| storefront | physical pour une possession physique confirmée, ou romm pour une ROM RomM |

Choisir une seule action par requête. Dans Review association, vérifier l'édition par son numéro IGDB puis confirmer explicitement le type de possession. Le serveur valide l'identité, la plateforme, la source et le compte. Il refuse les créations ambiguës, les annexes, les Subsets et les doublons. Les plateformes RA doivent avoir une correspondance RomM connue. Une création et son association sont atomiques. Le titre n'est jamais une clé. Un succès renvoie 204, une association incompatible renvoie 409. Un nouvel envoi de création déjà appliqué renvoie 409 sans doubler la copie. Les décisions explicites restent prioritaires lors des imports suivants.

Sur Nintendo DS, [HeartGold RA 7212](https://retroachievements.org/game/7212) et [SoulSilver RA 39076](https://retroachievements.org/game/39076) sont distincts. La combinaison HeartGold et IGDB 1520 (SoulSilver dans le relevé de qualification) est interdite. Ce veto ne prouve aucune autre identité. Les listes de hashes RA non vides qui contredisent la ROM imposent une revue. Une correction explicite compatible peut départager des preuves contradictoires. L'exclusion manuelle de HeartGold demeure prioritaire.

## Arbitrage et provenance

Les choix automatiques sont consultables dans `retro_metrics`. Les corrections de `progress_manual_overrides` restent prioritaires, y compris zéro. Les copies pilotées par une identité externe de boutique, une activité Nintendo ou une autre observation automatique sont protégées.

- **Succès** — RA fournit le compteur unique et le total. Les succès Hardcore appartiennent déjà au compteur général. Le pourcentage de complétion déclaré dans RomM reste une observation séparée. Le statut de jeu personnel et les notes restent sous contrôle de RK.
- **Sessions** — chaque session RomM garde sa clé, ses horodatages et ses millisecondes. Dans un groupe de sessions superposées, on soustrait à chaque durée la partie potentiellement couverte par les plages antérieures, avec un minimum de zéro. Le groupe conserve au moins sa plus longue mesure. Les pauses de durée inconnue rendent cette estimation prudente. Les bornes des plages ne constituent pas une mesure d'activité continue.
- **Cumul RA** — sur le même compte, jeu et système, conserver le maximum historique observé et la première date de collecte de cette valeur. Le total est le plus grand du cumul et des sessions potentiellement couvertes, augmenté des groupes de sessions commencés après la collecte. Sans date fiable, considérer tout recouvrement possible. Un groupe traversant la limite reste entièrement dans la partie potentiellement couverte. Seul l'excédent du cumul est crédité, une fois, même avec plusieurs copies. Les dates de succès ne délimitent pas le temps de jeu.
- **Exemple** — deux sessions de 60 minutes décalées de 30 minutes donnent 90 minutes. Si RA totalisait 120 minutes après ces sessions, une nouvelle session de 46 725 ms donne 7 246 725 ms. Les trois événements réels restent distincts.
- **Valeurs inconnues** — les observations RA distinguent absent, null, zéro et durée positive. L'absence ultérieure ne supprime pas le maximum déjà mesuré. Une durée obligatoire manquante invalide la réponse RomM. Une progression RomM à zéro est ambiguë car [le modèle RomM](https://github.com/rommapp/romm/blob/master/backend/models/rom.py) utilise zéro par défaut. Conserver la valeur brute et afficher une progression inconnue. Un compteur RA de zéro sur un total positif reste une progression mesurée de 0 %. Les heures de bibliothèque restent au centième, les événements gardent leur précision initiale.
- **Migration** — `20261029000015_retro_coverage` ajoute une vue d'intervalles et remplace deux vues, sans réécriture des événements. Le prochain import réussi recalcule les projections du compte. Le retour SQL restaure les vues antérieures. Resynchroniser ensuite pour recalculer les projections. Toute application sur Sanctuary demande une autorisation distincte.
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
