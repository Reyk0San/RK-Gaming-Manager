# Qualification 6.7.E4 · registre technique provisoire

Point de départ E3 d3a0367. Les 18 lignes ci-dessous concernent des incidents, distincts des 18 scénarios de recette. Les numéros marqués * sont des repères reconstruits en l’absence du registre E.0 original. Les cinq dernières lignes regroupent les symptômes observés sur iPhone et les exigences E4. Elles ne prouvent pas cinq défauts indépendants. Confirmer les libellés et la correspondance avant clôture. Les statuts techniques ne valent pas validation sur Sanctuary.

| RET-INC | Lot | Cause ou risque | Critère de contrôle | État technique |
|---|---|---|---|---|
|01|C1|Dates RomM sans fuseau|Conserver l’instant UTC et les sessions|Résolu antérieurement|
|02|E1|Catalogue incomplet|Vérifier les correspondances sur les 69 ROM sans rapprochement par titre|Corrigé|
|03|E2|Enrichissement IGDB absent|Compléter les champs disponibles sans écraser les personnalisations des 83 fiches|Corrigé|
|04|E1|Midori 8377 sans réponse exploitable|Exiger une preuve fournisseur fiable, conserver en attente|Ouvert|
|05|E3|Arrondis divergents|Même durée pour Donkey Kong en grille, liste et fiche|Corrigé|
|06|E3|Zéro implicite RomM|Inconnu distinct d’un zéro mesuré|Corrigé|
|07|C2|Identification du client RA|Connexion et import avec client identifié|Résolu antérieurement|
|08*|E3|Cumul RA écarté et sessions superposées|Préserver le maximum historique et les plages nouvelles sans double compte|Corrigé|
|09*|E3|Conflit d’éditions DS|HeartGold 7212 exclu, SoulSilver distinct et variantes préservées|Corrigé|
|10|E1|Annexes prises pour des ROM|Aucune possession automatique issue d’un .sav|Corrigé|
|11 P2|E2|Badges RA génériques|Comparer les 2 543 références, états verrouillés, déverrouillés et remplacement|Corrigé|
|12|E1|Anciennes copies physiques|Exclusion locale persistante sans suppression fournisseur|Corrigé|
|13*|E3|Cible manquante|Création contrôlée par IGDB et plateforme, doublon refusé|Corrigé|
|14*|E4|La bibliothèque transformait une réponse absente en liste vide|Une coupure avec filtre montre une erreur et Retry, zéro résultat exige une réponse valide|Corrigé|
|15*|E4|Passage Wi-Fi vers 5G sans changement de statut Internet|La sonde de santé détecte la perte du serveur même sans événement offline|Corrigé|
|16*|E4|Écran Safari au redémarrage et absence de reprise|Après activation du service worker, relance hors réseau puis reprise sans nouvelle saisie si session valide|Corrigé sous Edge|
|17*|E4|En-tête serré et titres tronqués entre deux éditions|Retour à la ligne en grille et liste, contrôles accessibles dans les deux orientations|Corrigé sous Edge|
|18*|E4|Verrous séparés par fournisseur|Deux actions concurrentes donnent un seul travail actif par compte, deuxième compte libre|Corrigé|

Avant E4, six lignes ouvertes selon cette reconstruction. Après tests, une réserve fournisseur et cinq lignes E4 à requalifier en réel. Les validations isolées des douze autres corrections E1 à E3 ou antérieures restent soumises au protocole réel approprié.

## Réseau et concurrence

- Une sonde GET /health au premier plan toutes les 30 secondes passe à 5 secondes en erreur. Délai de réponse maximal de la sonde de 6 secondes. La bibliothèque réessaie les erreurs réseau et délais dépassés toutes les 8 secondes. L’utilisateur peut réessayer immédiatement. Les filtres restent en place. Aucun renvoi automatique de formulaire par ce mécanisme.
- La navigation GET de même origine utilise le réseau. En cas d’échec de transport, le service worker fournit une page autonome qui vérifie la santé puis recharge. Aucun cache de données privées ajouté. Les API, les opérations de maintenance et les écritures sont exclues. Premier démarrage sans installation préalable du worker et suspension iOS hors premier plan non garantis. Vérifier la première visite HTTPS réussie avant coupure. Après rollback en C.2, désinscrire le worker E4 sur le profil de test si nécessaire.
- La clé d’unicité River repose sur le compte, indépendamment du fournisseur rétro. Une demande sur l’autre fournisseur reçoit 409. Attendre la fin des anciens travaux avant la mise à niveau. Aucun changement de schéma E4.

## Contrôles isolés reproductibles

Exécuter les suites Go avec PostgreSQL 18 et outils pg_dump et psql compatibles, puis les scripts npm test, check, knip et build. Vérifier explicitement que TestRestoreBackup est exécuté. Il modifie après sauvegarde une jaquette et un secret chiffré synthétique, puis contrôle leur restitution et le déchiffrement avec la même clé ainsi que les couches de progression. TestAccountRetroSyncExclusion couvre les demandes concurrentes et la libération du verrou. Les tests LibraryResults et RetroSettings couvrent erreur, pause, chargement, reprise, formulaire et verrou partagé.

Dans un navigateur isolé, charger /games avec une API de test vide et un compte fictif. Attendre l’activation du worker. Interrompre les réponses du serveur local en laissant le navigateur en ligne. Filtrer sur Yellow puis vérifier l’erreur et l’absence de faux résultat vide. Rétablir les réponses et attendre le résultat sans manipulation. Couper à nouveau pendant une navigation complète, vérifier le document de secours puis la reprise automatique. Répéter en 1440 × 900, 390 × 844 et 844 × 390. Ne jamais couper le serveur de qualification partagé.
