# 6.7.E1 — Identification des sources rétro

Base de qualification `09b0bd551dc2ced1d306d75a5da12244ba5f47db`. Les valeurs ci-dessous décrivent des tests isolés. Aucune opération sur Sanctuary n'est incluse.

## Catalogue et attribution (RET-INC-02)

La résolution précédente dépendait de la présence d'une ligne unique dans `platforms` et d'un petit dictionnaire de slugs. La migration de données `20261029000014_retro_platforms` complète les systèmes absents et ajoute la relation physique uniquement pour les lignes créées. Une plateforme personnalisée existante avec le même ID IGDB reste prioritaire. Un conflit de nom ou plusieurs cibles demandent une vérification.

| Slug | IGDB plateforme | Sources simulées | Dont ID jeu vérifiable |
|---|---:|---:|---:|
| sms | 64 | 12 | 12 |
| neo-geo-pocket-color | 120 | 12 | 9 |
| sfam | 58 | 7 | 5 |
| gamegear | 35 | 5 | 5 |
| neo-geo-pocket | 119 | 3 | 2 |
| genesis-slash-megadrive | 29 | 25 | 0 |
| NS2 | 508 | 5 | 0 |

Les deux alias sans ID de plateforme dans le relevé pointent vers Genesis et Switch 2. Vérifier la convention locale NS2 lors de la recette. Un ID IGDB explicite contradictoire bloque le rapprochement. Le jeu doit déclarer le système vérifié. Super Famicom (58) et SNES (19) restent distinctes, comme les deux Pocket malgré leur console RA commune. Le catalogue inclut aussi Saturn, 32X, Sega CD et Neo Geo AES. Ni un titre identique, ni une empreinte seule ne justifient un nouveau jeu.

## Sources et décisions

- **RET-INC-04** — L'absence de réponse exploitable pour Midori (8377) est simulée par un catalogue vide. Le diagnostic `igdb_unavailable` couvre aussi un client non configuré. Ne jamais substituer un autre identifiant à partir du nom. [Wikidata Q11942165](https://www.wikidata.org/wiki/Q11942165) signale le retrait de 8377, à confirmer auprès d'IGDB lors de la recette. Les ensembles RA avec parent ou marqueur explicite de Subset sont conservés à part. Le marqueur permet uniquement de suspendre l'automatisme. Lorsqu'ils sont connus, leurs identifiants ne servent plus d'alias RomM. Une décision explicite existante reste prioritaire.
- **RET-INC-10** — Un fichier de sauvegarde ou correctif identifié par son suffixe dans `fs_name` reste consultable avec ses identifiants et observations. La prochaine synchronisation RomM complète retire le lien automatique d'une annexe, sans supprimer la copie RK. Les décisions antérieures restent prioritaires. Les disques, variantes, noms sans extension et suffixes inconnus restent admissibles. Une entrée absente du nouvel inventaire ne peut pas être reclassée sur la seule foi d'un nom de jeu.
- **RET-INC-12** — Dans Sync → RomM → Review matches, vérifier l'identifiant de la source, puis Review association → Exclude link. L'exclusion est individuelle et locale. Elle retire la contribution de la source et la protège contre un rapprochement automatique ultérieur. La copie de bibliothèque, les fichiers et les collections RomM sont conservés. Une copie existante peut être reliée à nouveau par une décision explicite. Aucun traitement automatique des quatre PS5. Ne pas utiliser cette procédure sur Sanctuary sans décision utilisateur.
- **RET-INC-01** — Conserver le test de lecture UTC sans fuseau et les assertions de sessions de TestRomMImport. Les tests de convergence couvrent les corrections manuelles et les comptes distincts.

## Qualification et compatibilité

Exécuter les tests Go avec PostgreSQL 18 de test et les tests frontend de `retro.test.tsx`. TestRomMIdentification utilise les sept groupes synthétiques, quatre entrées physiques, une association historique de sauvegarde, une révision, un Subset, une session et une exclusion. Il rejoue les synchronisations et le catalogue. La qualification réelle devra comparer les identifiants, fichiers, sessions et décisions avant et après synchronisation, sans imposer que les 33 ID de jeux soient tous valides chez IGDB.

Le passage depuis 20261029000013 ajoute des données de catalogue, sans colonne ni vue nouvelle. Le retour de migration conserve les lignes afin de protéger les références, y compris les ajouts personnalisés. Une ancienne application peut recalculer les anciens liens pendant une synchronisation. Suspendre les imports avant tout retour applicatif, conserver une sauvegarde et contrôler la version de migration acceptée par le binaire précédent sur une copie isolée. Ne jamais lancer un retour de schéma aveugle. Le déploiement, la migration et la recette sur Sanctuary nécessitent une autorisation distincte.
