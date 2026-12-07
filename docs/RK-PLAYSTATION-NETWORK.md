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
formulaire. La déconnexion retire le secret et rend les instantanés de cette
connexion inaccessibles via l’API du jeu. Une nouvelle connexion doit se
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
Les instantanés sont enregistrés progressivement. Après une interruption,
River reprend selon sa politique existante et les écritures idempotentes
protègent les données déjà persistées. Les appels Sony partiels restent
diagnostiquables dans les logs avec des erreurs sans corps de réponse.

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

1. Sauvegarder la base et la clé de chiffrement, puis noter le tag ou digest
   de l’image actuellement utilisée par Dockge.
2. Sur une stack de test, pointer `RK_IMAGE` vers une image issue de la révision
   revue, conserver les volumes et secrets, puis recréer le service applicatif.
   Utiliser TLS pour l’accès au formulaire NPSSO.
3. Appliquer les migrations depuis `/migrate` ou avec la commande `migrate`
   documentée. La migration `20261029000003_playstation_progress` ajoute une
   table d’instantanés. Elle laisse les entrées Steam, les heures et les
   surcharges historiques intactes, y compris les anciens zéros ambigus.
4. Valider une première synchronisation de test avant d’activer la fréquence
   périodique. Vérifier la connexion, les variantes PS4/PS5, les permissions
   Sony, les dates, les comptes avec DLC et le maintien des surcharges.
5. Pour revenir en arrière, repointer Dockge vers l’image précédente avec les
   mêmes volumes. Si la version précédente exige son schéma exact, restaurer
   la sauvegarde pré-migration selon la procédure existante. La migration
   descendante supprime les instantanés PSN de cette table. Garder une sauvegarde
   avant tout retour de schéma.

Les essais de cette branche utilisent des fixtures sans identifiants personnels.
Un test avec un compte réel autorisé, sur une stack de validation et avec les
conditions actuelles de Sony, reste nécessaire avant de déclarer la
compatibilité en production.
