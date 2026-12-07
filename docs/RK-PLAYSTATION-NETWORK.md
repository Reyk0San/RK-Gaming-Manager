# PlayStation Network dans RK Gaming Manager

## Connexion

Dans **Sync → PlayStation Store**, ouvrir la page Sony proposée pour obtenir le
NPSSO. Se connecter directement chez Sony et y effectuer toute vérification
demandée. Copier uniquement le code NPSSO dans le champ masqué de RK. Ce code
donne accès à la session Sony et doit rester privé. Utiliser RK derrière HTTPS.
Le nom PSN est affiché lorsque Sony autorise la lecture du profil.

RK chiffre le NPSSO avec la clé d’application existante. Les jetons d’accès et
de renouvellement issus de l’échange restent en mémoire pendant la requête ou la
tâche. Sur une réponse HTTP 401 pendant la synchronisation, RK peut renouveler le
jeton et réessayer la lecture une fois. Au prochain lancement, RK repart du NPSSO
chiffré. Une expiration détectée demande de reconnecter le compte dans le même
formulaire. La déconnexion retire le secret, rend les instantanés de cette
connexion inaccessibles via l’API du jeu et retire leurs valeurs automatiques de
la fiche. Les valeurs manuelles et les observations historiques restent en
base. Une synchro lancée avant un changement de connexion ne peut plus publier
de lots ou appliquer son balayage de disponibilité après ce changement. Une nouvelle connexion doit se
synchroniser pour obtenir ses observations.

Le flux d’autorisation s’arrête lorsque Sony demande une interaction. Garder la
clé de chiffrement, les sauvegardes et le fichier de configuration hors des
journaux, captures et tickets de support. Le mot de passe PlayStation reste
saisi exclusivement chez Sony.

## Données accessibles

| Console ou information | Périmètre de la PR |
| --- | --- |
| PS4 | Titres de la bibliothèque signalés par les achats et abonnements PSN, historique de jeu PS4 et ensembles de trophées liés à l’identifiant exact du titre via le service `trophy`. |
| PS5 | Titres PS5 de la bibliothèque, historique PS5 natif et ensembles liés à l’identifiant exact du titre via `trophy2`. |
| PS3 et PS Vita | Le client précédent savait nommer leurs services de trophées, mais la bibliothèque existante cible PS4 et PS5. Cette PR ne déduit aucune possession PS3 ou Vita à partir de trophées ou de l’activité. |
| Rétrocompatibilité | La version déclarée par Sony reste la référence. Un jeu PS4 exécuté sur PS5 ne devient pas un titre PS5. |
| Physique et numérique | Le service d’achats produit une bibliothèque numérique accessible. Il ne prouve pas qu’un jeu connu uniquement par son activité est possédé sur disque. Les statuts manuels restent prioritaires. |
| Groupes de trophées | La fiche sépare les ensembles par identifiant de communication. Le groupe `default` est le jeu de base. Les autres groupes peuvent correspondre à un DLC ou à un ajout ultérieur. |
| Temps de jeu | L’instantané préserve les secondes entières de Sony et une absence reste distincte d’un zéro mesuré. La projection conserve la précision et la présentation habituelles du champ d’heures de RK. |
| Confidentialité | Une définition verrouillée marquée cachée est masquée avant son stockage et son exposition. Les groupes ou titres que Sony ne renvoie pas restent indisponibles. Le taux mondial et la progression officielle s’affichent uniquement s’ils sont fournis. |

Le pourcentage officiel PSN est présenté séparément du ratio brut de trophées
débloqués. Les versions PS4 et PS5 peuvent partager une fiche IGDB, mais chaque
association de plateforme conserve son titre source et ses propres observations.
Une association de plateforme peut pointer vers une seule édition PSN à la fois
avec le modèle actuel. Le rapprochement IGDB et ses révisions manuelles
continuent d’utiliser le parcours existant.

## Synchronisation

La synchronisation manuelle et les fréquences horaire, quotidienne et
hebdomadaire conservent le moteur River du projet. Les téléchargements PSN
utilisent une file de dispatch dédiée à un seul worker par instance. L’import
et la résolution IGDB continuent dans la file habituelle. Le mécanisme River
existant contrôle la concurrence par utilisateur et source et conserve
l’historique des tâches.

Le client limite le débit à cinq demandes par seconde. Une réponse 429 déclenche
jusqu’à deux tentatives supplémentaires bornées, en tenant compte de
`Retry-After` jusqu’à 30 s. Un quota durable arrête l’enrichissement des trophées
pour le reste de ce passage. L’échec de la lecture des achats arrête l’import
pour protéger la bibliothèque locale. Un échec de l’historique ou d’un ensemble
de trophées préserve les métriques précédentes et laisse les achats utilisables.
Un ensemble absent d'une réponse partielle conserve ses données et sa date
d'observation. Sony peut signaler explicitement qu'un ensemble est caché, auquel
cas seul cet ensemble est retiré de l'affichage.
Les instantanés sont enregistrés progressivement. Après une interruption,
River reprend selon sa politique existante et les écritures idempotentes
protègent les données déjà persistées. Les appels Sony partiels restent
diagnostiquables dans les logs avec des erreurs sans corps de réponse.

### Temps de jeu cumulatif

Pour une même connexion PSN, un relèvement du compteur remplace le total
observé. Une mesure reçue plus tard mais inférieure conserve le maximum avec
`GREATEST` et avance la date de dernière observation réussie. Par exemple,
7 200 s à 10 h puis 3 600 s à 11 h donnent 7 200 s observées à 11 h. Une
réponse sans durée conserve le total et l'horodatage. Une mesure plus ancienne
que celle déjà enregistrée est ignorée. Une nouvelle connexion obtient son
propre compteur. Les surcharges manuelles sont indépendantes de ce maximum.

## Audit technique et risques

Avant cette PR, l’adaptateur Go utilisait `go-psn-api` v1.0.2 pour échanger le
NPSSO. Ses méthodes de trophées visaient des endpoints plus anciens et ne
fournissaient pas le contrat PS5 et les dates nécessaires. Son échange
d’autorisation demandait aussi une option liée au CAPTCHA. Le flux Go de cette
PR réutilise le parcours NPSSO sans cette option et remplace cette dépendance
par des appels HTTP natifs. Les achats GraphQL sur
`web.np.playstation.com`, l’historique et la résolution de concepts sur
`m.np.playstation.com`, ainsi que le profil Sony existant sont réutilisés.
L’ajout utilise les endpoints `/api/trophy/v1` pour associer les identifiants
exacts aux ensembles et lire leurs groupes, définitions et états de déblocage
sur le compte `me`.

Ces API ne constituent pas une API publique stable pour les applications tierces.
Sony peut modifier les routes, les schémas, le hash de requête GraphQL, les
quotas, les politiques d’authentification ou la visibilité d’une donnée. Aucun
service externe n’est ajouté. Les fixtures couvrent les formes de réponses
retenues. Voir la documentation communautaire pour le contrat de lecture.
[Référence PSN](https://github.com/achievements-app/psn-api/tree/main/src/trophy)

## Mise à jour et retour arrière sur TrueNAS/Dockge

### Sauvegarde pré-migration

Depuis le dossier de la stack Dockge, relever le digest de `RK_IMAGE` et
conserver une copie privée du fichier Compose, de son fichier d'environnement
et de la clé `DB_ENCRYPTION_KEY`. Ce jeu de fichiers et le dump permettent de
retrouver les connexions chiffrées. Garder la clé et le dump dans un emplacement
protégé, hors du dossier servi par l'application.

Pour le PostgreSQL local du Compose RK, mettre l'application en pause pendant
la prise de sauvegarde. Adapter `rk` si la stack utilise d'autres identifiants
de base et ne pas inclure de mot de passe dans la ligne de commande.

```sh
umask 077
docker compose stop app
docker compose exec -T db pg_dump -U rk -d rk -Fc > rk-pre-playstation.dump
docker compose exec -T db pg_restore --list < rk-pre-playstation.dump
```

Vérifier le code de sortie de chaque commande. Restaurer le dump sur une base
jetable distincte et contrôler quelques jeux Steam, leurs observations et une
surcharge manuelle à zéro avant la migration. Pour une base externe, prendre
le dump ou un instantané transactionnel avec l'outil d'administration de cette
base, puis effectuer le même essai de restauration. Garder la version PostgreSQL
et les volumes relevés avant l'opération.

### Migration et restauration

1. Sur la stack de test, pointer `RK_IMAGE` vers la révision revue, conserver
   les volumes et secrets, puis recréer le service applicatif. Appliquer les
   migrations depuis `/migrate` ou avec la commande `migrate` documentée.
   `20261029000003_playstation_progress` ajoute uniquement une table.
2. Vérifier les jeux Steam et les surcharges existantes avant d'activer des
   synchronisations. Avec un compte PSN autorisé, vérifier ensuite les variantes
   PS4/PS5, les permissions Sony, les dates et les DLC.
3. En cas de retour arrière, arrêter l'application. Conserver une sauvegarde
   post-migration si des observations PSN doivent être gardées. Restaurer le
   dump pré-migration dans une base vide séparée, avec un rôle compatible, en
   utilisant `pg_restore --exit-on-error --no-owner`. Vérifier les données
   restaurées avant de rediriger la stack vers cette base. Reprendre le digest
   d'origine et la clé d'origine, puis relancer l'application. Les autres
   modifications effectuées après la sauvegarde restent dans la base actuelle.
4. Si l'opérateur choisit une rétrogradation de schéma sur une copie de la base,
   la migration descendante supprime les instantanés PSN. L'essai de montée et
   de descente compare en PostgreSQL les observations et surcharges Steam
   existantes. Conserver le dump et l'ancienne base jusqu'à validation du
   redémarrage.

Les essais de cette branche utilisent des fixtures sans identifiants personnels.
Un test avec un compte réel autorisé, sur une stack de validation et avec les
conditions actuelles de Sony, reste nécessaire avant de déclarer la
compatibilité en production.
