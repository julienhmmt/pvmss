# Guide administrateur

PVMSS (Proxmox Virtual
Machine Self-Service) est un portail en libre-service qui permet à vos
utilisateurs de créer, exploiter et dépanner des machines virtuelles Proxmox
VE sans exposer l'interface Proxmox.

Les rôles locaux s'appliquent à tous les clusters. Dans **Paramètres > Comptes**,
le propriétaire choisit le rôle à la création du compte. Pour le modifier,
sélectionnez le rôle dans la ligne du compte et enregistrez. Cette modification
ferme les sessions sur tous les appareils. Les comptes existants conservent le rôle `admin`.

- `admin` gère le portail. Seul le propriétaire gère les comptes locaux.
- `operator` assure le support des VM existantes (alimentation, consoles, matériel, instantanés et migration), modifie les templates et traite les demandes de quota. Il ne peut ni créer, ni cloner, ni supprimer une VM, ni approuver ou supprimer un template.
- `auditor` consulte les VM et les données d'administration et exporte le journal d'audit. Les consoles, les détails des templates, l'export de la base et les secrets restent inaccessibles.

## Premiers pas

1. Ouvrez le panneau d'administration sur `/admin` (compte administrateur requis).
2. Vérifiez **Infos application** (`/admin/appinfo`) pour confirmer que l'instance est connectée au bon environnement Proxmox.
3. Ajoutez ou vérifiez vos **Clusters** (`/admin/clusters`) et lancez le **Test** de connexion.
4. Approuvez les ressources utilisables : **Nœuds**, **Stockages**, **ISO**, **Templates de VM** et **Bridges**. Préparez les accès de chaque template (voir **Templates de VM et accès** plus bas).
5. Optionnel mais recommandé : créez des **profils de VM** pour proposer des gabarits matériels pré-approuvés et définissez des **Tags**.
6. Réglez la **Politique** (gabarit et quota par cluster) et la **Capacité des nœuds**.
7. Créez autant d'**utilisateurs PVMSS** que nécessaire depuis `/admin/pools`.
8. Informez vos utilisateurs que le portail est disponible.
9. Surveillez le **journal d'audit** (`/admin/settings`) pour retracer chaque écriture jusqu'à l'utilisateur qui l'a faite.

## Tableau de bord

`/admin` résume le cluster : un bloc « nécessite attention » (cluster
injoignable, nœud hors ligne, CPU/RAM élevés, stockage presque plein, pools
à leur quota, demandes de quota en attente), l'état et la charge des nœuds,
le nombre de VM par état, la version en cours et l'heure du dernier
rafraîchissement d'inventaire.

## Informations de l'application (App info)

`/admin/appinfo` est une vue en lecture seule de l'instance :

- **Informations de build** : version de l'application, version de Go, système d'exploitation et architecture.
- **État du cluster Proxmox** : nom du cluster et nombre de nœuds, ou mode autonome pour un nœud seul.
- **Variables d'environnement (sous-ensemble sûr)** : configuration non sensible comme `PROXMOX_URL`, `PVMSS_PORT`, `PVMSS_DB_PATH`.

Utilisez cette page pour confirmer la connectivité après un déploiement ou un changement de configuration. Si l'instance ne joint pas Proxmox, consultez les logs du serveur et les variables ci-dessous.

## Configuration (variables d'environnement)

PVMSS se configure entièrement par variables d'environnement, validées au démarrage. Le serveur refuse de démarrer si une valeur requise manque ou est mal formée.

Requises :

- `SESSION_SECRET` - 32 octets minimum, sert aux sessions et chiffre les jetons Proxmox enregistrés. Gardez-en une copie.
- `PVMSS_DB_PATH` - chemin du fichier SQLite. L'image officielle le définit déjà à `/data/pvmss.db`.

Optionnelles (toutes ou aucune) :

- `PROXMOX_URL` - par exemple `https://hote:8006/api2/json`.
- `PROXMOX_API_TOKEN_NAME` - identifiant du token d'API Proxmox (`user@pve!token`).
- `PROXMOX_API_TOKEN_VALUE` - le secret correspondant.

Les trois renseignées : elles créent le cluster `default` au premier démarrage
uniquement. Les trois vides : le serveur démarre sans cluster et sert la
configuration initiale sur `/setup` jusqu'à ce qu'un administrateur en
enregistre un. Pour créer le premier administrateur, elle demande le code de
configuration affiché dans la sortie du serveur au démarrage. Un renseignement partiel refuse le démarrage.
Les clusters supplémentaires s'ajoutent depuis `/admin/clusters`.

Optionnelles :

- `PVMSS_PORT` - port TCP d'écoute (défaut `50000`).
- `LOG_LEVEL` - `debug`, `info`, `warn` ou `error`, en minuscules uniquement (défaut `info`).
- `LOG_FORMAT` - `json` ou `console` (défaut `json`).
- `LOG_OUTPUT` - `stdout`, `stderr` ou un chemin de fichier (défaut `stdout`).
- `PVMSS_HOST` - adresse d'écoute (l'image met `0.0.0.0`).
- `PVMSS_WEB_DIR` - emplacement de la SPA compilée (par défaut relatif à l'exécutable).
- `ADMIN_PASSWORD_HASH` - si défini, doit être un hash bcrypt (`$2…`) ; initialise l'administrateur bootstrap de PVMSS, le seul compte autorisé à gérer les autres administrateurs locaux. Son mot de passe se change en modifiant cette valeur puis en redémarrant.
- `PVMSS_COOKIE_SECURE` - `true` par défaut ; `false` uniquement derrière du HTTP en clair pour un essai local.
- `PVMSS_TRUSTED_PROXY_HOPS` - nombre de reverse proxies devant PVMSS, pour déduire l'IP client (limitation de débit, audit) - défaut `0` (le chart Helm met `1`).
- `PVMSS_INVENTORY_REFRESH_INTERVAL` - période de rafraîchissement d'inventaire (défaut `30s`).
- `PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL` - délai minimal entre deux rafraîchissements manuels (défaut `5s`).
- `PVMSS_INVENTORY_REFRESH_TIMEOUT` - délai maximal d'un rafraîchissement (défaut `25s`).
- `PVMSS_MAX_LIST_PAGE_SIZE` - taille de page maximale des listes (défaut `100`).
- `PVMSS_MAX_LOCAL_ADMINS` - nombre maximal de comptes administrateurs locaux en base, de 1 à 50 (défaut `5`). L'administrateur bootstrap n'est pas compté.
- `PVMSS_MAINTENANCE_DISABLED` - `true` laisse entrer les utilisateurs pendant une maintenance (défaut `false`). À utiliser quand aucun administrateur ne peut se connecter pour la désactiver.

Pour les instructions de déploiement complètes (Docker, Kubernetes, Helm), voir le README du projet.

## Administrateurs et comptes locaux

Trois modes de connexion donnent accès à l'administration.

- **Administrateur Proxmox** - connectez-vous avec un compte Proxmox dont l'ACL accorde `Permissions.Modify` sur `/` (utilisez le rôle dédié `PVMSS_Admin` ; le rôle intégré `PVEAdmin` ne l'accorde pas). Choisissez le realm `pve` ou `pam`, ou saisissez `user@realm` - le formulaire par mot de passe refuse les realms OIDC (`realm_unsupported`), mais un compte privilégié peut aussi se connecter en SSO quand le cluster a un realm SSO. Le privilège est lu une fois à la connexion : accordez-le avant que l'utilisateur se connecte.
- **Administrateur local bootstrap** - le compte `admin` initialisé par `ADMIN_PASSWORD_HASH`. Il est immuable, n'est jamais verrouillé et n'entre pas dans `PVMSS_MAX_LOCAL_ADMINS`.
- **Administrateurs locaux en base** - comptes stockés dans PVMSS et créés par le propriétaire dans **Paramètres > Comptes**. Ils fonctionnent sans aucune connexion à Proxmox.

Seul le propriétaire gère les comptes locaux. Utilisez `PUT /api/v1/admin/accounts/{id}/role` avec `{"role":"auditor"}` pour changer un rôle. Ce changement révoque les sessions du compte. Depuis l'onglet Comptes, vous pouvez créer un compte (3 à 32 caractères minuscules, chiffres, point, tiret bas ou tiret), réinitialiser son mot de passe, le désactiver ou l'activer, et le supprimer. La réinitialisation, la désactivation et la suppression révoquent les sessions du compte. Les mots de passe doivent contenir au moins 8 caractères et au plus 72 octets (limite bcrypt). Cinq échecs consécutifs verrouillent un compte pendant 15 minutes ; une connexion réussie, une réinitialisation ou une désactivation lève le verrou. Chaque modification est écrite dans le journal d'audit.

Les administrateurs locaux en base changent leur propre mot de passe sur `/profile`, comme les utilisateurs Proxmox. Le compte bootstrap ne le peut pas : changez `ADMIN_PASSWORD_HASH` puis redémarrez.

### Mot de passe administrateur perdu

PVMSS n'a pas de flux « mot de passe oublié » en libre-service : la
récupération passe toujours par un propriétaire existant ou par le
déploiement lui-même.

- **Un administrateur local en base** demande au propriétaire, qui
  réinitialise le mot de passe depuis **Paramètres > Comptes**. La
  réinitialisation lève aussi le verrou et révoque les sessions du compte :
  l'utilisateur doit se reconnecter partout.
- **Le compte bootstrap `admin`** n'a pas de réinitialisation intégrée :
  générez un nouveau hash bcrypt
  (`htpasswd -bnBC 10 "" "NouveauMotDePasse" | tr -d ':\n'`), placez-le dans
  `ADMIN_PASSWORD_HASH` et redémarrez.
- **Le compte créé par le setup de première exécution**, tant qu'aucun
  `ADMIN_PASSWORD_HASH` n'existe, est le seul propriétaire : il ne peut être
  ni désactivé ni supprimé dans ce rôle (`protected_owner`). Pour retrouver
  l'accès, définissez `ADMIN_PASSWORD_HASH` et redémarrez : `admin` devient
  le propriétaire et le compte setup perd ce rôle - réinitialisez ensuite
  son mot de passe ou recréez-le depuis **Paramètres > Comptes**.

En dernier recours, un opérateur ayant accès au fichier SQLite peut remplacer
`password_hash` dans `local_accounts` par un hash bcrypt frais et vider
`failed_attempts` et `locked_until`. Le mot de passe d'un administrateur
Proxmox se récupère dans Proxmox, pas dans PVMSS.

## Clusters (multi-cluster)

PVMSS peut se connecter à plusieurs environnements Proxmox simultanément. Chaque connexion est un **cluster** avec son URL, son token d'API et ses options.

- Ouvrez **Infrastructure > Clusters** (`/admin/clusters`) pour ajouter, modifier, tester et retirer des connexions.
- Un cluster est identifié par un nom ; les VM sont toujours adressées par `cluster` + `VMID`, deux clusters peuvent donc réutiliser les mêmes VMID sans conflit.
- Le formulaire d'édition peut **renommer l'identifiant du cluster** : une seule transaction réécrit toutes les lignes concernées, historique d'audit compris, et les liens sous l'ancien identifiant cessent de fonctionner. Le libellé d'affichage se modifie librement.
- Le **Test** vérifie la connectivité et les identifiants avant d'exposer le cluster ; il rapporte la version de Proxmox et le nombre de nœuds et de VM.
- La **vérification TLS** se règle par cluster. Gardez-la active en production : ajoutez le certificat CA du cluster (`/etc/pve/pve-root-ca.pem`) ou épinglez les empreintes SHA-256 des nœuds dans la section « Certificats TLS » du cluster, puis lancez **Test** pour voir l'état TLS. Ne la désactivez que pour un labo auto-signé. Un certificat client et sa clé (mTLS) peuvent aussi être enregistrés ; la clé est chiffrée et n'est plus jamais affichée.
- Nœuds, stockages, ISO, templates, bridges et politique sont gérés par cluster.

## Nœuds

`/admin/nodes` liste chaque hôte Proxmox VE par cluster avec la consommation CPU et mémoire en direct, le nombre de VM et l'état en ligne / hors ligne. Recherchez, filtrez par état ou activation, triez la table. Basculez un nœud pour l'approuver ou le masquer à la création de VM ; désactiver un nœud qui héberge des VM demande confirmation et ne touche jamais ces VM. Un travail de fond rafraîchit les métriques selon `PVMSS_INVENTORY_REFRESH_INTERVAL` ; les pages admin lisent ce cache et n'attendent donc pas Proxmox.

## Ressources et provisionnement : ce que les utilisateurs peuvent choisir

Les groupes **Ressources** et **Provisionnement** du menu admin contrôlent ce que la création de VM peut référencer. Les ressources découvertes apparaissent automatiquement ; l'interrupteur « activé » contrôle ce que voient les utilisateurs. Chaque page du catalogue a un sélecteur de cluster, une recherche, des filtres et des colonnes triables.

- **Stockages** (`/admin/storages`) - approuver les stockages pouvant héberger des disques de VM, regroupés par nœud, avec barres d'usage. Un stockage partagé (Ceph, NFS, CephFS) est approuvé une seule fois par cluster.
- **ISO** (`/admin/isos`) - approuver les images ISO de démarrage.
- **Templates de VM** (`/admin/templates`) - approuver les templates Proxmox clonables et modifier leur nom, CPU, mémoire et description. Les changements sont faits dans Proxmox et ne concernent que les nouvelles VM. Un administrateur peut aussi supprimer un template de Proxmox, définitivement ; les VM issues d'une image cloud, ou de tout template avec un lecteur cloud-init, ont leur propre copie complète du disque et n'en dépendent pas. Les VM issues d'un autre template sur le même stockage partagent son disque (clones liés), et Proxmox refuse la suppression tant qu'elles existent. Sur un autre stockage, la VM est une copie complète et l'assistant le signale. Un clone reste sur le nœud du template. Les utilisateurs définissent leurs propres accès quand le template a un lecteur cloud-init.
- **Bridges** (`/admin/bridges`) - approuver les bridges réseau (VMBR) pour les cartes réseau. Les bridges Open vSwitch ne sont pas listés.
- **Profils** (`/admin/profiles`) - définir des profils matériels pré-approuvés (sockets, cœurs, mémoire, disque, bus). La fenêtre de création ou d'édition propose un bouton **mode expert** qui remplace le formulaire par un éditeur JSON validé pour un seul profil ; les noms de champs correspondent au fichier d'export et l'activation reste dans la liste.
- **Tags** (`/admin/tags`) - gérer les étiquettes attachables aux VM, chacune avec une couleur. Un tag est immuable une fois créé (seule sa couleur change) ; le tag `pvmss` est réservé et ne peut pas être supprimé.

### Approbations obsolètes

Les approbations sont réconciliées avec la découverte en direct. Quand une ressource (nœud, stockage, ISO, image, template, bridge) disparaît de Proxmox, sa ligne est signalée comme manquante et propose une action **Retirer**, pour que le catalogue ne référence jamais quelque chose qui n'existe plus.

### Stockages et snapshots

Une machine ne peut avoir de snapshot que si tous ses disques le permettent, EFI et
TPM compris. Le guide utilisateur indique ce que permet chaque type de stockage.

- **LVM** demande Proxmox VE 9, l'option `snapshot-as-volume-chain` activée sur le
  stockage et des disques qcow2. L'option n'agit que sur les disques créés ensuite.
- **Répertoire, NFS et CIFS** demandent des disques qcow2. PVMSS les crée en qcow2 :
  nouvelles machines, disques ajoutés, templates construits depuis une image et
  copies complètes. Les disques créés avant PVMSS 1.2.1 peuvent être en raw. Un
  disque TPM en qcow2 demande Proxmox VE 9.1.
- Pour convertir un disque, utilisez **Disk Action > Move Storage** dans Proxmox avec
  le format qcow2, ou `qm disk move <vmid> <disque> <stockage> --format qcow2`.
  Éteignez d'abord la machine s'il s'agit du disque TPM.

## Considérations réseau

À la création, les utilisateurs choisissent un bridge et un modèle de carte par NIC ; le pare-feu Proxmox par VM est toujours activé. Après création, ils peuvent modifier chaque NIC dans l'onglet Réseau de la VM :

- **Débit** (`rate` Proxmox, en Mbit/s) : vide = illimité.
- **Tag VLAN** (1-4094) : ajouté à l'interface en `,tag=X`. Assurez-vous que vos commutateurs physiques et bridges Proxmox acceptent les VLAN autorisés.

Le **tag VLAN d'isolation** de la politique applique un VLAN à chaque NIC créée via PVMSS sur ce cluster ; laissez 0 pour désactiver.

## Utilisateurs PVMSS

**Utilisateurs PVMSS** (`/admin/pools`) crée les utilisateurs self-service. Chaque pool provisionne :

- un utilisateur Proxmox dédié,
- un pool Proxmox dédié à cet utilisateur,
- une ACL liant l'utilisateur au rôle partagé `PVMSSUser` sur ce pool.

Vous saisissez un nom court (1 à 32 caractères alphanumériques minuscules avec tirets internes) ; PVMSS le préfixe en `pvmss-`, donc le pool Proxmox est `pvmss-<nom>` et l'utilisateur `pvmss-<nom>@pve`. Le mot de passe de connexion est généré, affiché une seule fois dans la réponse de création, et jamais stocké - communiquez-le à l'utilisateur de façon sécurisée. Un mot de passe perdu ou compromis se remplace depuis la page de détail de l'utilisateur (`/admin/pools/<nom>`) : généré par défaut ou saisi à la main, affiché une seule fois ; il déconnecte toutes les sessions ouvertes de l'utilisateur et recrée l'utilisateur Proxmox et son ACL s'ils ont été supprimés hors de PVMSS. Les utilisateurs ne voient que les VM de leur propre pool.

**Supprimer un pool géré supprime aussi les VM qu’il contient.** Vérifiez le
cluster et la liste des VM avant de confirmer. PVMSS arrête et supprime les VM
avant de retirer le pool. Il ferme les sessions du propriétaire sur le portail
et conserve le compte SSO externe. Si PVMSS a créé le compte Proxmox associé
au pool, il tente aussi de le supprimer. PVMSS refuse de supprimer les pools
non gérés.

**Accorder l’accès** (même page) donne à un compte Proxmox existant (`pve`, `pam`, LDAP, AD ou OpenID) son propre pool : choisissez le realm puis le compte, ou enregistrez un nom externe. PVMSS ne touche jamais à son mot de passe, supprimer le pool conserve le compte, et l'utilisateur se connecte avec `nom@realm`.

## Double authentification (TOTP)

### Quoi et pourquoi

Le TOTP ajoute un code à usage unique, généré par une application d'authentification, à la connexion par mot de passe. Proxmox enregistre le second facteur et vérifie les codes. PVMSS relaie les demandes et ne stocke ni secret ni code.

### Exiger TOTP

L'option se trouve dans **Clusters**, à la modification d'un cluster. Elle est désactivée par défaut.

- Compte avec TOTP : le code est demandé, que l'option soit activée ou non.
- Compte sans TOTP, option désactivée : mot de passe seul.
- Compte sans TOTP, option activée : PVMSS fait configurer le TOTP avant la première session.

L'option vaut pour tout le cluster, administrateurs Proxmox compris, et ne peut pas viser un seul utilisateur. Avant de l'activer, vérifiez l'accès local via [/admin/login](/admin/login). Elle prend effet à la connexion suivante. Les sessions en cours, le SSO et les administrateurs locaux ne changent pas.

### Certificat Proxmox obligatoire

PVMSS refuse **Exiger TOTP**, l'enrôlement et la réinitialisation si le cluster ignore la vérification du certificat TLS : le secret et les mots de passe pourraient être interceptés. Fournissez l'autorité de certification ou l'empreinte dans les réglages du cluster.

### Enrôler un utilisateur

L'utilisateur n'a pas besoin d'accéder à Proxmox. Avec **Exiger TOTP**, PVMSS affiche un QR code après le mot de passe. Sans l'option, l'utilisateur peut l'activer depuis son **Profil**. Après l'enrôlement, il se connecte avec le code suivant de son application.

Qui connaît le mot de passe d'un compte sans TOTP peut y enrôler son propre téléphone : transmettez les mots de passe par un canal sûr.

### Téléphone perdu

Dans **Utilisateurs PVMSS**, ouvrez le pool et choisissez **Réinitialiser le TOTP**. Saisissez les identifiants d'un administrateur Proxmox (`root@pam`, ou un compte avec `User.Modify` sur `/access/groups`). PVMSS supprime tous les seconds facteurs du compte et ne conserve pas ces identifiants. Le mot de passe de l'utilisateur ne change pas.

Autres solutions :

- **Réinitialiser le mot de passe** du pool recrée l'utilisateur Proxmox, ce qui supprime aussi son TOTP.
- Pour un compte qui n'est pas géré par PVMSS, supprimez l'entrée dans **Datacenter > Permissions > Two Factor** de Proxmox.

### Limites

- Les codes TOTP et les clés de récupération sont pris en charge. Un compte avec WebAuthn seul est refusé.
- L'enrôlement dans PVMSS donne dix clés de récupération, affichées une seule fois. Chacune remplace le code une seule fois. L'utilisateur en génère de nouvelles depuis son **Profil**, ce qui annule les anciennes.
- L'utilisateur a deux minutes pour saisir le code de connexion. La demande est gardée en mémoire : après un redémarrage, il faut recommencer.
- Un compte avec second facteur ne peut pas changer son mot de passe lui-même dans PVMSS. L'administrateur utilise **Réinitialiser le mot de passe** sur le pool, ce qui supprime aussi le TOTP.

### Dépannage

- Code juste refusé : vérifiez l'heure du nœud et du téléphone.
- Téléphone perdu ou TOTP verrouillé : une clé de récupération permet toujours de se connecter, et lève le verrou Proxmox.
- Second facteur verrouillé après trop d'échecs : **Réinitialiser le TOTP** le déverrouille. Pour garder le TOTP actuel, lancez `pveum user tfa unlock <utilisateur>@pve` sur un nœud.
- Le journal d'audit enregistre les enrôlements, les codes vérifiés et refusés, et les réinitialisations.

## Politique (limites)

`/admin/policy` est par cluster et comporte deux parties :

- **Gabarit** - le plafond d'une VM : sockets, cœurs, mémoire, taille maximale par disque, nombre de disques par VM, cartes réseau, snapshots, et tag VLAN d'isolation. Un nouveau cluster démarre avec 1 socket, 4 cœurs, 16 Go de mémoire, 256 Go par disque, 2 disques et 2 cartes réseau par VM ; les clusters existants gardent leurs valeurs.
- **Quota** - nombre maximal de VM par pool par défaut. Une **surcharge par pool** donne à un pool sa propre limite sans toucher le plafond du cluster : définissez-la ou retirez-la sur la page de détail du pool (`/admin/pools/<nom>`), et relisez toutes les surcharges listées sur cette page.
- **Baux** - durée de vie des nouvelles VM si leur propriétaire ne les prolonge pas (0 = désactivé), nombre de jours avant l'expiration pour le premier avertissement, et délai de grâce. PVMSS vérifie une fois par jour : il arrête une VM expirée, puis la supprime avec ses disques après le délai de grâce (0 = suppression dès l'expiration). **Toutes les machines** propose un filtre **Bail à échéance**, et le tableau de bord compte ces VM.
- **Plage de VMID** - premier et dernier VMID optionnels pour les nouvelles VM de ce cluster (0 et 0 = prochain identifiant libre de Proxmox). Le plus petit identifiant libre de la plage est utilisé, en évitant ceux déjà pris sur le cluster.

Un utilisateur arrivé à son quota peut déposer une **demande d'augmentation** depuis la page de création. Les demandes en attente mènent les alertes du tableau de bord et le compteur de la barre latérale, et se décident sur `/admin/quota-requests` : en approuver une écrit une surcharge pour le pool du demandeur (éventuellement avec un nombre différent de celui demandé, toujours supérieur au quota actuel) ; refuser ne change rien. Chaque décision peut être accompagnée d'un commentaire, visible par l'utilisateur. Supprimer un pool géré supprime sa surcharge.

`/admin/policy/nodes` plafonne ce que PVMSS peut allouer au total sur un nœud (VM, vCPU, RAM, disque) et montre l'usage courant face à la capacité physique. Tout est appliqué côté serveur avant tout appel à Proxmox : une demande au-delà d'une limite est refusée tôt avec un message clair.

## Limites de la plateforme

Au-delà des réglages de la politique, l'application elle-même impose :

- **Limitation de débit** - 10 requêtes/minute par IP sur les endpoints d'authentification ; 30 écritures/minute par utilisateur sur les routes VM ; 120 lectures de statut/minute par utilisateur ; 300 lectures de tâches/minute par utilisateur ; 60 écritures/minute par utilisateur sur les routes admin ; 10 tests de cluster/minute. `PVMSS_RATE_LIMIT_MAX` relève tous les plafonds intégrés.
- **Actions groupées** - 100 VM maximum par requête.
- **Nom de VM** - un nom d'hôte en minuscules, 63 caractères maximum, unique dans le pool du propriétaire ; **description** - 512 caractères maximum.
- **Nom de snapshot** - une lettre puis lettres, chiffres, tirets ou underscores, 2 à 40 caractères ; `current` est réservé.
- **Nom de pool** - 1 à 32 caractères alphanumériques minuscules avec tirets internes (stocké en `pvmss-<nom>`).
- **Listes** - au plus `PVMSS_MAX_LIST_PAGE_SIZE` entrées par page (défaut 100).

## Templates de VM et accès

Quand un template Linux a un lecteur cloud-init, les utilisateurs choisissent
leur nom d'utilisateur, leur mot de passe et leurs clés publiques SSH à la
création de la VM. PVMSS les écrit par l'API Proxmox avant le premier
démarrage. Rien n'est installé sur les nœuds.

PVMSS peut construire le template depuis une image cloud : **Images cloud >
Créer un modèle**. Il approuve le résultat. Dans Proxmox, ajoutez d'abord
**Import** au contenu d'un stockage de fichiers comme `local`. Choisissez une
image de ce stockage, ou saisissez son adresse pour que le nœud la télécharge,
ce qui demande deux privilèges de plus : voir
[Permissions Proxmox](/docs/proxmox-permissions). Le template reçoit le même
matériel que les autres machines (UEFI, q35). Choisissez ses vCPU, sa mémoire et
la taille de son disque ; les utilisateurs peuvent en prendre d'autres. La plupart des images cloud
n'ont pas `qemu-guest-agent` : les utilisateurs l'installent dans leur VM.

Ces images démarrent avec un clavier QWERTY. Dans la console graphique, PVMSS
traduit ce que l'utilisateur tape sur le sien, sauf les lettres accentuées. Qui
change la disposition dans la VM ouvre **Les touches ne correspondent pas ?**
au-dessus de la console et arrête l'adaptation. Les templates construits avec une version antérieure
sont à reconstruire.

Pour préparer un template vous-même :

1. Construisez-le dans Proxmox. `cloud-init` doit être installé dans l'image. Ajoutez
   un lecteur **Cloud-Init**, sur n'importe quel emplacement.
2. Si vous le souhaitez, renseignez un utilisateur et une clé SSH publique ou
   un mot de passe dans l'onglet **Cloud-Init** : ils s'appliquent quand
   l'utilisateur laisse les champs vides. Les clés saisies par l'utilisateur
   remplacent celles du template.
3. Installez et activez `qemu-guest-agent`, pour que les VM signalent leur
   adresse et que l'onglet **Vue d'ensemble** affiche la commande SSH.
4. Convertissez-le (`qm template <vmid>`) et approuvez-le dans **Templates de
   VM**.

Quand un utilisateur définit ses accès, PVMSS demande aussi le DHCP sur chaque
carte réseau sans adresse et désactive la mise à jour des paquets que Proxmox
lance au premier démarrage. Une adresse ou un réglage de mise à jour déjà
présent dans le template est conservé.

Le compte de service a besoin de `VM.Config.Cloudinit`, inclus dans le rôle
`PVMSS_Service` documenté. Proxmox hache le mot de passe et PVMSS ne le conserve
pas. La plupart des images refusent les mots de passe en SSH : il faut une clé.

Sans lecteur cloud-init, sous Windows, ou si les champs restent vides, le clone
garde les accès de son template, partagés par toutes ces VM : transmettez-les
aux utilisateurs autorisés à utiliser ce template, ou gardez un template par
équipe. Les installations ISO ne sont pas concernées - l'utilisateur crée son
propre compte pendant l'installation, depuis la console du navigateur.

## Documentation (ce CMS)

Cette page fait partie de celles gérées sous **Documentation** (`/admin/docs`). Les administrateurs peuvent créer, modifier, activer/désactiver et supprimer des pages Markdown en anglais et en français. Les pages intégrées sont marquées **système** et ne peuvent pas être supprimées, mais leur contenu est modifiable. Glissez la poignée d'une page pour réordonner la liste ; le réordonnancement exige une recherche, des filtres et un tri vides. Chaque page a une audience `user` (publique) ou `admin` (administrateurs) ; les pages admin sont masquées aux non-administrateurs et refusées en accès direct.

Une mise à jour actualise les pages intégrées, sauf celles que vous avez modifiées : votre texte n'est jamais écrasé. Pour récupérer le nouveau texte d'une page modifiée, collez-y le contenu de la release.

## Récupération (adoption d'une installation précédente)

`/admin/recovery` sert quand une installation PVMSS neuve (nouvelle base)
pointe vers un cluster qu'une ancienne instance gérait déjà : le cluster porte
encore les traces (pools `pvmss-*`, VM taguées `pvmss`, autres tags) mais les
enregistrements locaux ont disparu. Le rapport liste les pools orphelins, les
VM taguées `pvmss` hors pools gérés (informatif) et les tags du catalogue
perdus avec l'ancienne base, chaque tag avec une couleur suggérée. Cochez ce
qu'il faut adopter puis confirmez : les pools redeviennent gérés et les tags
sont recréés - l'adoption n'écrit que des lignes locales et ne retouche jamais
les tags des VM sur le cluster. Le rapport est mis en cache 5 minutes par
cluster ; **Rescan** force une nouvelle lecture.

Les éléments que vous décidez de laisser tels quels peuvent être **masqués** :
icône en forme d'œil sur une ligne, ou cochez des lignes puis **Masquer la
sélection**. Les pools, tags et VM masqués rejoignent une section repliée en
bas du rapport où ils peuvent être réaffichés ou adoptés plus tard - le
masquage ne change rien côté cluster et est partagé avec les autres
administrateurs. Une zone de filtre restreint les trois listes à la fois (les
pools correspondent aussi sur le nom des VM membres), et la case « tout
sélectionner » de chaque liste ne couvre que les lignes filtrées, ce qui
permet de trier en masse un grand nombre de reliquats.

## Paramètres, audit et maintenance

`/admin/settings` expose les commandes d'exploitation :

- **Journal d'audit** - chaque écriture (création de VM, action d'alimentation, modification, suppression, changements de catalogue et de politique, connexions) est enregistrée avec l'utilisateur, l'IP, la sévérité et la cible. Filtrez et paginez, ou exportez la vue filtrée en CSV ; chaque VM affiche aussi ses propres entrées dans son onglet Activité.
- **Niveau de logs** - changez le niveau de journalisation en cours (debug/info/warn/error) sans redémarrage ; un redémarrage revient à `LOG_LEVEL`.
- **Comptes** - gestion réservée au propriétaire des administrateurs locaux : usage du plafond, statut et verrou, dernière connexion, création, réinitialisation du mot de passe, activation/désactivation, suppression.
- **Rétention** - nombre de jours de conservation des lignes d'audit, avec aperçu du nombre de lignes qu'une purge supprimerait avant de l'appliquer.
- **Export / import de la base** - sauvegardez la base SQLite ou restaurez-en une. L'import est en deux temps : l'envoi renvoie un aperçu table par table, rien n'est écrit avant confirmation.

## Recommandations de sécurité

- Servez PVMSS uniquement en HTTPS (derrière un reverse proxy) et restreignez l'accès aux réseaux de confiance. Réglez `PVMSS_TRUSTED_PROXY_HOPS` au nombre de proxies pour que la limitation de débit et l'audit voient la vraie IP client.
- Utilisez des comptes Proxmox dédiés à PVMSS ; ne partagez pas le mot de passe administrateur intégré.
- Gardez des permissions Proxmox simples : un token de service avec le rôle `PVMSS_Service` pour le backend, le rôle `PVMSSUser` créé au préalable, des administrateurs humains avec le rôle `PVMSS_Admin`, et des utilisateurs confinés à leur pool `PVMSSUser`. Voir `/docs/proxmox-permissions` pour les commandes `pveum` exactes.
- N'accordez pas de privilèges Proxmox étendus aux utilisateurs self-service.
- Passez régulièrement en revue les pools et désactivez ou supprimez les comptes inutilisés.
- Les accès d'un template sont partagés par toutes les VM qui en sont clonées ; préférez les clés SSH aux mots de passe et renouvelez-les quand un utilisateur part.

## Limitations connues

- PVMSS cible les clusters Proxmox VE 9.x et plus récents (et les nœuds autonomes) ; PVE 8 et antérieurs ne sont pas pris en charge à cause des changements de rôles et permissions de PVE 9.
- Les comptes Proxmox se connectent par mot de passe (choisissez le realm ou saisissez `user@realm` ; seuls entrent les comptes auxquels PVMSS a attribué un pool, et les administrateurs Proxmox), ou par SSO quand le cluster a un realm SSO (**Admin > Clusters**, modifier le cluster). Un utilisateur SSO doit avoir reçu un accès (**Accorder l'accès**) avant sa première connexion, sinon elle est refusée. Pour révoquer un utilisateur SSO, désactivez-le dans Proxmox ou chez le fournisseur d'identité.
- Les comptes sont provisionnés via `/admin/pools` côté Proxmox.
- Les opérateurs et les administrateurs peuvent migrer une VM à la fois depuis le menu des actions de la VM. Les administrateurs peuvent aussi utiliser **Infrastructure > Nœuds**. La HA, la migration entre clusters et l'orchestration des sauvegardes se font directement dans Proxmox.
- Les administrateurs ne peuvent pas créer de VM via le portail (ils n'ont pas de pool) ; ils les créent directement dans Proxmox.
- Sauvegardes et conteneurs LXC sont gérés dans Proxmox, pas dans PVMSS.
