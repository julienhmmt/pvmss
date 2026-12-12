# Constitution PVMSS

PVMSS (Proxmox VM Self-Service) est un portail permettant à un utilisateur de gérer ses
machines virtuelles Proxmox sans accès à l'interface Proxmox. Cette constitution encadre
la réécriture intégrale livrée avec **1.0.0** (backend Go, frontend SvelteKit / Svelte 5 runes /
TypeScript).

Elle encode des décisions **déjà arbitrées** : aucune tranche ne les rediscute sans
amendement.

## Core Principles

### I. Vocabulaire imposé

Trois concepts distincts, jamais confondus :

- **gabarit** - taille maximale d'une VM (vCPU, mémoire, disque) ;
- **quota** - nombre de VMs autorisé par utilisateur ;
- **capacité** - agrégat de ressources par nœud.

Le code, les identifiants et les specs emploient toujours l'un de ces trois termes. Dans
l'interface, « limites » reste admis comme mot générique pour l'utilisateur, quand il
ne désigne pas une notion précise.

_Rationale : ces trois notions ont été confondues dans le code v0.3, produisant des règles
appliquées au mauvais endroit. Un vocabulaire distinct rend l'erreur visible à la lecture._

### II. API-first

Aucun endpoint n'est réservé à l'interface web. La SPA est **un client de l'API publique
parmi d'autres**. Le navigateur s'authentifie par cookie de session ; toute automatisation
passe par la **même** surface d'API, avec les mêmes droits.

Toute fonctionnalité accessible dans l'interface DOIT être accessible par API.

_Rationale : les utilisateurs experts doivent pouvoir automatiser leur usage avec leur
propre compte et leurs propres droits._

### III. Resolve() est l'unique accès en écriture (NON NÉGOCIABLE)

Une seule fonction, `Resolve(actor, cluster, vmid)`, donne accès à une VM en écriture.
Elle vérifie le tag `pvmss` **ET** l'appartenance au pool de l'appelant.

- Aucun handler ne résout une VM autrement.
- Aucun handler n'accepte un nœud (`node`) fourni par le client - il est toujours résolu
  côté serveur.
- Tout nouveau chemin d'écriture passe par `Resolve()` ou n'est pas fusionné.

_Rationale : correctif structurel de la faille S01. En v0.3, cinq routes vérifiaient
correctement la propriété et une l'avait oubliée, permettant à tout utilisateur
authentifié de piloter n'importe quelle VM du cluster. Un point de passage unique rend
cet oubli impossible plutôt qu'improbable._

### IV. Chemins de lecture et d'écriture séparés

- **Lecture** : ne touche jamais Proxmox. Elle sert une projection en mémoire, alimentée
  par un worker depuis `GET /cluster/resources`.
- **Écriture** : passe toujours par Proxmox, puis invalide la projection.

_Rationale : la v0.3 interrogeait Proxmox nœud par nœud à chaque requête de liste. La
projection rend une lecture quasi gratuite et supprime la dépendance du temps de réponse
à la taille du cluster._

### V. Multi-cluster par construction

L'identité d'une VM est l'identifiant composite `<cluster>:<vmid>`. Il est décodé en
**un seul endroit**, jamais concaténé ni analysé à la main ailleurs. Chaque cluster
Proxmox a son **propre** compte de service ; aucun compte n'est partagé entre clusters.

Le multi-cluster n'est pas une option ajoutée après coup : le modèle de données et les
signatures le portent dès la première tranche, même si une seule instance est configurée.

_Rationale : rétrofitter une identité composite dans un code qui suppose un `vmid` global
impose de toucher chaque route. Le coût est nul au départ, élevé ensuite._

### VI. Le serveur est la seule frontière (NON NÉGOCIABLE)

La validation côté client est un **confort** : elle évite un aller-retour, jamais elle ne
garantit quoi que ce soit.

- Aucune règle métier n'existe uniquement côté client.
- Les bornes (gabarits, quotas, capacités) sont **chargées depuis le serveur**, jamais
  codées en dur dans le frontend.
- Toute entrée est validée à la frontière du système, côté serveur, avant traitement.

### VII. Svelte 5 runes uniquement

- Interdits : `svelte/store`, `$app/stores`, mode legacy, `export let`, `<slot>`,
  `on:click`, directive `class:`, `use:action`.
- `$effect` est une **trappe de secours** : préférer `load` (données de route),
  `$derived` (calculs), `<svelte:window>` / `<svelte:document>` (événements globaux),
  `{@attach}` (intégration DOM).
- L'état partagé s'écrit en **classes à champs `$state`** exposées via `createContext`,
  pas en singletons de module.
- `$state.raw` est **obligatoire** pour toute réponse d'API : ces données sont réassignées,
  jamais mutées en place.

### VIII. Le plus simple qui marche

- Aucune abstraction sans **deuxième appelant** réel.
- Aucune option de configuration que personne ne règle.
- Bibliothèque standard avant toute dépendance ; fonctionnalité native de la plateforme
  avant du code.
- Le code v0.3 fournit des **idées** (algorithmes, pièges résolus, cas de test), jamais du
  copier-coller.

_Rationale : la v0.3 contient 798 lignes d'abstraction testée sans aucun appelant, et
2 762 lignes réparties sur quatre pages pour une seule fonction. Les deux symptômes ont la
même cause._

### IX. Tranches verticales, démontrables à la main

Chaque tranche traverse **base de données → API → interface** et se termine par quelque
chose d'utilisable. Jamais « backend d'abord, frontend ensuite ».

**Toute tranche se termine par une démonstration cliquable**, décrite dans son
`quickstart.md` : une suite de gestes que le responsable du projet peut exécuter lui-même
dans un navigateur, sans Proxmox, sans identifiants, sans données préparées à la main. Une
tranche dont la « démonstration » se réduit à `curl` ou à une suite de tests verte est
**incomplète** - elle n'a pas prouvé qu'un humain peut s'en servir.

Une tranche qui ne produit rien d'essayable est mal découpée.

### X. Design figé

- Le jeu de jetons de couleur **OKLCH** de la v0.3 est conservé tel quel, thème clair et
  sombre. Aucune couleur n'est ajoutée ni modifiée sans décision explicite.
- Le kit UI est **maison** (`src/lib/shared/ui/`) : aucune bibliothèque de composants
  vendorée (ni shadcn ni bits-ui). Tout composant partagé y vit, avec son
  accessibilité, plutôt qu'une dépendance de plus.
- Icônes : composants SVG maison (`src/lib/shared/ui/icons/`), un fichier par icône.
- Internationalisation via **Paraglide** : clés typées, absence détectée à la compilation.

### XI. Aucun Proxmox requis (NON NÉGOCIABLE)

L'application DOIT démarrer, se naviguer et se démontrer **intégralement sans aucun
serveur Proxmox joignable**. C'est le mode par défaut en intégration continue, en
développement, et pour toute démonstration.

- L'accès à Proxmox passe par une **interface** (`cluster.Client`) qui a **deux
  implémentations de production** : le client Proxmox réel et un client **factice** servant
  un jeu de données cohérent (nœuds, VMs, stockages, pools, tâches).
- Le choix entre les deux se fait **une seule fois, au câblage**, dans `main.go`. Aucun
  autre fichier ne demande jamais « suis-je hors-ligne ? ».
- **Interdit** : `if offline { … } else { … }` dans un handler, un service ou un composant.
  Le legacy v0.3 compte **110 occurrences** de `Offline` dispersées dans son code - c'est
  précisément l'anti-motif que cette règle proscrit.
- Le client factice n'est pas un bouchon de test : c'est du code de production, tenu au
  même niveau d'exigence, versionné avec le reste, et il fait foi pour les tests E2E.
- Tout endpoint ajouté par une tranche DOIT fonctionner sous le client factice avant
  d'être considéré comme terminé.

_Rationale : sans cela, ni la CI ni une démonstration ne peuvent tourner, et chaque
tranche resterait bloquée derrière la disponibilité d'un cluster. Deux implémentations
réelles justifient pleinement l'interface au regard du principe VIII._

### XII. Accessibilité (NON NÉGOCIABLE)

- Navigation clavier complète sur tout parcours.
- Focus toujours visible.
- L'attribut `lang` du document **suit la locale active**.
- Les changements d'état asynchrones (fin de tâche, perte de service, résultat d'action
  groupée) sont annoncés par une région live.
- `prefers-reduced-motion` respecté.
- Un `select`, un `dialog` ou un menu déroulant n'est **jamais** réécrit à la main.

### XIII. Erreurs explicites

- Aucune erreur avalée en silence, nulle part.
- Côté Go : erreurs enveloppées, sentinelles pour les cas testables.
- Côté client : un **modèle d'erreur unique**, un seul point d'entrée réseau. Aucun appel
  ne contourne le client d'API.
- Message clair pour l'utilisateur, contexte détaillé dans les journaux serveur. Un message
  d'erreur ne divulgue jamais d'information sensible.

## Contraintes techniques

**Plafonds de taille** - dépassement = revue refusée :

| Élément        | Plafond                                                                |
| -------------- | ---------------------------------------------------------------------- |
| `+page.svelte` | 150 lignes (câblage seulement : `load` → composant de feature → rendu) |
| Tout fichier   | 400 lignes                                                             |
| Toute fonction | 50 lignes                                                              |
| Imbrication    | 4 niveaux                                                              |

**Structure** - le code de la version 1.0 vit dans `server/` (Go) et `web/` (SvelteKit). Le legacy
v0.3 (`backend/`, `frontend/`) a été supprimé à la bascule T16 (commit `a7a26f7a`) ;
il ne subsiste que comme référence historique dans les _rationale_ ci-dessous.

- Go : découpage par domaine (`inventory/`, `policy/`, `catalog/`, `vm/`, `auth/`,
  `cluster/`, `store/`, `httpapi/`), pas par couche technique.
- Frontend : découpage par fonctionnalité (`lib/features/<domaine>/`), pas par type de
  fichier.
- **Interdits** : `utils.go`, `helpers.ts`, et tout fichier fourre-tout. Un fichier porte le
  nom de ce qu'il fait.

**Immutabilité** - les structures de données ne sont pas mutées en place ; une modification
produit une nouvelle valeur.

**Persistance** - SQLite en mode WAL. Aucun état mutable global dans le processus.

## Qualité et workflow

**Discipline de test** :

- La logique métier DOIT être testable **sans HTTP et sans Proxmox**. Si un test exige de
  monter un serveur ou d'appeler Proxmox, la logique est au mauvais endroit.
- Go : tests en tables, exécutés avec `-race`. Les tests hors-ligne ne requièrent aucun
  Proxmox joignable.
- Frontend : les modules `.svelte.ts` (état de liste, assistants, filtres) se testent
  **sans DOM**. C'est la raison d'être de leur séparation d'avec les composants.
- `svelte-check` : **zéro erreur, zéro avertissement** en intégration continue.
- Tout correctif de sécurité arrive accompagné d'un test qui échoue avant lui.

**Tests de bout en bout (E2E)** :

- **Playwright**, exécuté contre le binaire réel servant la SPA réelle, avec le client
  Proxmox **factice** (principe XI). La suite complète n'utilise aucun Proxmox, aucun
  identifiant réel, aucune donnée préparée à la main.
- La suite E2E est mise en place à la **première tranche produisant un parcours cliquable**
  et grandit ensuite d'une tranche à l'autre : **chaque tranche ajoute le scénario E2E de
  sa propre démonstration**. Une tranche qui n'ajoute aucun scénario E2E n'est pas terminée.
- Les E2E ne tournent pas en intégration continue : ils se lancent localement contre le
  client factice. Un smoke test distinct, en lecture seule, peut vérifier le raccordement
  à l'hôte Proxmox réel sans remplacer la suite factice.
- Portée : les parcours réels d'un utilisateur, pas la couverture exhaustive. Les cas
  limites appartiennent aux tests unitaires, qui sont moins chers et plus rapides.

**Portes de validation** - une tranche n'est fusionnée que si :

1. les principes ci-dessus sont respectés, ou la dérogation est justifiée dans la
   pull request ;
2. les plafonds de taille sont tenus ;
3. la couverture de test de la logique métier est effective.

## Governance

Cette constitution **prévaut** sur toute autre pratique, habitude ou préférence exprimée
dans une spec, un ticket ou une revue.

**Amendement** - toute modification exige : (1) la décision explicite du responsable du
projet, (2) la mise à jour de ce fichier avec incrément de version.

**Versionnement sémantique** :

- **MAJOR** - suppression ou redéfinition incompatible d'un principe ;
- **MINOR** - ajout d'un principe ou d'une section, ou extension matérielle d'une règle ;
- **PATCH** - clarification, reformulation, correction sans effet sémantique.

**Conformité** - toute violation assumée est signalée dans la pull request, avec la raison
et l'alternative plus simple écartée.

**Version**: 2.0.0 | **Ratified**: 2026-08-01 | **Last Amended**: 2026-11-04
