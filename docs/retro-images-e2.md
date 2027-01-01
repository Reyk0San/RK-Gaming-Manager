# 6.7.E2 — Métadonnées et images

## RET-INC-03

L'import RomM insère le titre et les plateformes. L'identification suivante réutilise cet enregistrement minimal. Il manquait la demande d'enrichissement des fiches associées à la fin de la synchronisation.

Après une synchronisation RomM complète, le worker sélectionne les copies courantes du compte, associées à un identifiant IGDB et une plateforme connus. Il demande une tâche River `metadata_fetch` en mode rétro par jeu incomplet. Les variantes partagent la tâche. Le catalogue des jeux est commun aux comptes. Les associations, notes et états personnels restent propres à chaque utilisateur. Aucune nouvelle correspondance n'est créée pour obtenir une image.

Le client IGDB existant limite le débit et gère les réponses 429. Le traitement vérifie l'identifiant et la plateforme, conserve le titre et complète uniquement les champs vides. Le premier genre, le premier développeur et le premier éditeur suivent le modèle IGDB actuel. La jaquette utilise le cache local `/static/cover_art/`. Une réponse vide est journalisée comme indisponible. Une panne technique déclenche les nouvelles tentatives River. Les autres métadonnées peuvent être enregistrées même en cas d'échec du téléchargement. Les informations manquantes pourront être redemandées après le délai de déduplication River. Une fiche complète ne déclenche aucune tâche.

## RET-INC-11 (P2)

L'API omettait la référence `badge` déjà présente en base. La fiche transmet désormais l'URL au composant de succès commun, avec chargement différé et trophée de remplacement. Le navigateur gère le cache HTTP. Les dates Softcore et Hardcore restent indépendantes. Les badges existants sont utilisables dès la lecture. L'icône facultative du jeu provient de `ImageIcon` lors de la prochaine récupération des détails RA, soumise au cache de synchronisation. Elle ne remplace pas la jaquette.

Voir les [champs officiels](https://api-docs.retroachievements.org/v1/get-game-info-and-user-progress) et la [construction des URL dans rcheevos](https://github.com/RetroAchievements/rcheevos/blob/master/src/rapi/rc_api_common.c#L1431-L1488). Seuls des identifiants numériques et des chemins d'icône contrôlés sont utilisés sur le domaine HTTPS de médias. Aucun secret d'API n'est transmis.

## Qualification et limites

- Tests PostgreSQL isolés avec 83 fiches synthétiques, reprise sans doublon, erreur 503, résultat vide, réponse incohérente, personnalisation et cache de jaquettes prérempli. Le volume de 2 543 références synthétiques est vérifié sur 102 pages, avec un second compte témoin.
- Contrôles Edge Windows des composants sur données simulées aux dimensions 1366 × 920, 390 × 844 et 844 × 390. Images RA publiques, jaquette locale simulée et erreur 404. La validation sur iPhone physique reste à faire.
- Aucune migration E2. Conserver la migration E1. Avant tout retour à une version antérieure, suspendre les imports et terminer les tâches rétro en attente pour éviter qu'un ancien worker ignore l'option `retro`.
- Après autorisation distincte, comparer sur une copie de qualification les identifiants et les valeurs personnalisées avant et après deux synchronisations. Relever les jeux enrichis, les données absentes chez IGDB et les erreurs techniques séparément. Vérifier le chargement des badges existants en portrait et paysage sur la PWA physique. Aucun chiffre issu des fixtures ne constitue une mesure de Sanctuary.
- RET-INC-04 reste ouvert pour Pocket Monsters Midori.
