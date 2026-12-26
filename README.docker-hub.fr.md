# Proxmox VM Self-Service (PVMSS)

PVMSS est un portail web libre-service léger pour Proxmox Virtual Environment (PVE). Les utilisateurs créent, exploitent et dépannent leurs machines virtuelles (VM) sans accès à l'interface web de Proxmox. L'application tourne dans un seul conteneur (API REST Go + SPA SvelteKit) adossé à une base SQLite embarquée.

⚠️ Seul PVE 9.x et plus récent est pris en charge. PVE 8 et antérieur ne le sont pas, à cause des changements de rôles et de permissions introduits par PVE 9.

## Fonctionnalités

L'inventaire complet, route par route, est dans [docs/FEATURES.md](https://github.com/julienhmmt/pvmss/blob/main/docs/FEATURES.md) (en anglais).

### Pour les utilisateurs

- **Connexion** : identifiants Proxmox (realm `pve` ou `pam`) sur le cluster de votre choix, ou SSO via le realm OpenID Proxmox du cluster ([docs/oidc.md](https://github.com/julienhmmt/pvmss/blob/main/docs/oidc.md)).
- **Tableau de bord** : jauge de quota, répartition de l'état du parc, machines épinglées et actions rapides.
- **Mes machines** : liste des VM du cluster de connexion, recherche et filtres de statut partageables par lien, statut rafraîchi en direct, actions d'alimentation groupées avec résultat par VM, accès rapide à la console.
- **Assistant de création de VM** : mode simple (une page) ou détaillé (5 étapes), depuis des **ISO** approuvées ou des **templates Proxmox** (clone lié ou complet). Profils matériels ou CPU/RAM/disque personnalisés, placement automatique avec score de capacité, multi-NIC (bridge + modèle), UEFI (sans Secure Boot) / TPM 2.0, valeurs par défaut adaptées à Windows (disque SATA, carte e1000), tags curés et priorité de démarrage CD-ROM. Quota atteint ? Envoyez une demande de quota depuis la même page.
- **Exploitation d'une VM** : 7 actions d'alimentation (`start`, `shutdown`, `stop`, `reboot`, `reset`, `pause`, `resume`), renommage, description Markdown, suppression ; ajout/extension/détachement de disque ; édition des cartes réseau (bridge, modèle, VLAN, limite de débit) ; CPU/RAM/tags/CD-ROM ; snapshots (création/restauration/suppression, RAM optionnelle) avec planification automatique quotidienne/hebdomadaire et rétention ; duplication en clone complet ; expiration et prolongation de bail sur les clusters à baux ; métriques historiques (heure/jour/semaine) et en continu ; journal d'activité par VM, exportable en CSV.
- **Consoles** : console graphique noVNC et console série (xterm.js) intégrées, relayées en WebSocket par PVMSS avec des tickets à usage unique.
- **Activité et nœuds** : suivez les opérations en cours et récentes sur vos VM (`/activity`) et consultez la capacité des nœuds en direct (`/nodes`). Une palette de commandes (Cmd/Ctrl+K) mène à n'importe quelle page, machine ou article de documentation.
- **Profil et préférences** : mot de passe, thème et langue (**anglais**, **français**, **allemand** et **italien**), avec une documentation utilisateur intégrée (`/docs`).

### Pour les administrateurs

- **Double connexion admin** : compte Proxmox détenant `Permissions.Modify` sur `/` (`Administrator` / `PVMSS_Admin` ; `PVEAdmin` ne l'a pas), ou compte administrateur local PVMSS (propriétaire d'amorçage via `ADMIN_PASSWORD_HASH` plus comptes locaux en base), qui fonctionne même si les clusters sont injoignables.
- **Gestion multi-cluster** : connectez plusieurs environnements Proxmox (CA, empreintes épinglées, TLS mutuel), testez la connectivité avec historique, surveillez la santé, activez ou non la création de VM par cluster, renommez l'id d'un cluster et reprenez les pools/tags laissés par une installation PVMSS précédente (**Admin > Recovery**).
- **Images cloud** : créez un modèle de VM à partir d'une image cloud (Debian, Ubuntu, etc.) sans quitter PVMSS, et attribuez aux clones une adresse IP fixe prise dans une plage définie par bridge et VLAN.
- **Catalogue** : approuvez nœuds, stockages, ISO, templates de VM et bridges ; gérez les profils matériels et les tags curés ; réconciliez les approbations périmées avec la découverte du cluster.
- **Provisionnement des pools** : créez un utilisateur libre-service (utilisateur Proxmox + pool + ACL) en une étape, réinitialisez son mot de passe, désactivez son compte dans PVMSS uniquement, ou supprimez tout en cascade.
- **Migration de VM à chaud** : migrez une VM gérée par PVMSS vers un autre nœud en ligne approuvé du même cluster, avec contrôles préalables et suivi de la tâche.
- **Politiques et quotas** : limites de gabarit par cluster (sockets, cœurs, mémoire, disque par VM, NIC, snapshots, VLAN d'isolation), quotas de VM par pool avec dérogations par pool, plafonds de capacité par nœud. Approuver une demande de quota écrit une dérogation pour le pool de l'utilisateur.
- **Système et exploitation** : tableau de bord admin avec liste de démarrage et alertes à traiter, vue de toutes les machines, pages de détail de nœud, informations d'exécution, changement du niveau de log à chaud, journal d'audit exportable en CSV avec rétention et aperçu de purge, export de sauvegarde SQLite et import en deux phases, `/metrics` Prometheus, traces OpenTelemetry, sortie syslog SIEM et CMS de documentation bilingue intégré.

> Les utilisateurs choisissent un nom d'utilisateur, un mot de passe et des clés SSH en clonant un template Linux doté d'un lecteur cloud-init. Les autres clones héritent des accès du template. Pour une installation ISO, créez un compte pendant l’installation. Voir [cloud-init et accès aux VM](https://github.com/julienhmmt/pvmss/blob/main/docs/upgrade.md#cloud-init-and-vm-access).

## Démarrage

### Prérequis

- [Docker](https://docs.docker.com/get-docker/) et [Docker Compose](https://docs.docker.com/compose/)
- Un hôte ou cluster Proxmox VE 9.x+

### 1. Configurer les rôles Proxmox et le jeton d'API

PVMSS utilise un compte de service et un jeton d'API dédiés pour les opérations sur le cluster, plus un rôle admin pour les administrateurs humains. Exécutez ces commandes en `root` sur un nœud Proxmox (ou créez les objets équivalents dans l'interface Proxmox sous **Datacenter > Permissions**) :

```bash
# Rôle, utilisateur et jeton d'API de service (séparation des privilèges désactivée)
pveum roleadd PVMSS_Service -privs "Sys.Audit VM.Audit VM.Allocate VM.PowerMgmt VM.Console VM.Config.CDROM VM.Config.CPU VM.Config.HWType VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.Snapshot VM.Snapshot.Rollback VM.Clone VM.Migrate VM.GuestAgent.Audit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Permissions.Modify Realm.AllocateUser SDN.Audit SDN.Use"

pveum useradd pvmss-svc@pve -comment "PVMSS service account" -enable 1
pveum aclmod / -user pvmss-svc@pve -role PVMSS_Service -propagate 1

# PVMSSUser : rôle que PVMSS accorde à chaque utilisateur libre-service sur son pool
pveum roleadd PVMSSUser -privs "VM.Allocate VM.Audit VM.Console VM.Config.Disk VM.Config.Network VM.Config.CPU VM.Config.Memory VM.Config.Options VM.Config.Cloudinit VM.Config.CDROM VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback Datastore.AllocateSpace Datastore.Audit SDN.Use"
pveum user token add pvmss-svc@pve pvmss-service-token --privsep 0

# Optionnel : compte administrateur Proxmox humain pour PVMSS
pveum roleadd PVMSS_Admin -privs "Sys.Audit VM.Audit VM.PowerMgmt VM.Console VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.HWType VM.GuestAgent.Audit VM.Migrate VM.Config.CDROM VM.Config.Options VM.Config.Cloudinit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Permissions.Modify Realm.AllocateUser SDN.Audit Group.Allocate"

pveum useradd pvmss-admin1@pve -comment "PVMSS administrator" -password "mot_de_passe_fort" -enable 1
pveum aclmod / -user pvmss-admin1@pve -role PVMSS_Admin -propagate 1
```

Conservez le nom du jeton (`pvmss-svc@pve!pvmss-service-token`) et sa valeur secrète affichés par `pveum user token add` pour `PROXMOX_API_TOKEN_NAME` et `PROXMOX_API_TOKEN_VALUE`.

### 2. Base de données et stockage de la configuration

Toute la configuration (nœuds, stockages, ISO, templates, bridges approuvés, profils matériels, limites, tags, pools utilisateurs, clusters, docs et journaux d'audit) est stockée dans une base **SQLite** embarquée sous `/data` et gérée depuis l'interface **Admin** - aucun fichier `settings.json` n'est nécessaire.

Montez toujours un volume persistant sur `/data` (pas sur un seul fichier) : SQLite tourne en mode WAL et crée des fichiers `-wal` et `-shm` à côté de `pvmss.db`.

### 3. Variables d'environnement

Le serveur valide toutes les variables au démarrage et refuse de démarrer si une variable obligatoire manque ou est invalide.

| Variable                   | Description                                                                                | Obligatoire   | Défaut           |
| -------------------------- | ------------------------------------------------------------------------------------------ | ------------- | ---------------- |
| `PVMSS_PORT`               | Port TCP d'écoute du serveur HTTP (`1`–`65535`)                                          | ✅            | -                |
| `PVMSS_DB_PATH`            | Chemin du fichier SQLite (préréglé à `/data/pvmss.db` dans l'image)          | ✅            | `/data/pvmss.db` |
| `SESSION_SECRET`           | Secret de 32+ octets pour signer/chiffrer les sessions (`openssl rand -hex 32`)                          | ✅            | -                |
| `PVMSS_CLUSTER_SOURCE`     | Toujours `proxmox`. Requis uniquement par les versions 1.1.0 et antérieures                 | ✅            | -                |
| `LOG_LEVEL`                | `debug`, `info`, `warn` ou `error` (**minuscules uniquement**)                                   | ✅            | -                |
| `LOG_FORMAT`               | `console` (lisible) ou `json` (agrégateurs de logs)                                     | ✅            | -                |
| `LOG_OUTPUT`               | `stdout`, `stderr` ou un chemin de fichier inscriptible                                                | ✅            | -                |
| `PROXMOX_URL`              | URL complète de l'API Proxmox (`https://host:8006/api2/json`) pour créer le cluster `default` | ❌ (voir note) | -                |
| `PROXMOX_API_TOKEN_NAME`   | Nom du jeton d'API Proxmox (`user@pve!token`)                                                  | ❌ (voir note) | -                |
| `PROXMOX_API_TOKEN_VALUE`  | Secret du jeton d'API Proxmox                                                                   | ❌ (voir note) | -                |
| `ADMIN_PASSWORD_HASH`      | Hash bcrypt de l'admin local d'amorçage (`admin`) ; désactivé si vide                   | ❌            | vide             |
| `PVMSS_COOKIE_SECURE`      | Attribut `Secure` des cookies de session (`true` derrière HTTPS, `false` en HTTP simple)    | ❌            | `true`           |
| `PVMSS_TRUSTED_PROXY_HOPS` | Nombre de reverse proxies devant PVMSS (à définir derrière un proxy ; Helm met `1`)        | ❌            | `0`              |
| `TZ`                       | Fuseau horaire du conteneur                                                                         | ❌            | `UTC`            |

Les variables les plus courantes sont listées ci-dessus. Syslog/SIEM, TLS et TLS mutuel, métriques Prometheus, réglages d'inventaire et limites de débit sont décrits dans [docs/configuration.md](https://github.com/julienhmmt/pvmss/blob/main/docs/configuration.md) (en anglais).

> Les trois variables `PROXMOX_*` vont ensemble : définissez-les toutes pour créer le
> cluster `default` au premier démarrage (ensuite, les clusters se gèrent dans
> **Admin > Clusters**), ou laissez-les toutes vides : le serveur démarre sans
> cluster et sert l'assistant de premier lancement `/setup` jusqu'à ce qu'un
> administrateur en enregistre un. Un jeu partiel empêche le démarrage.

> **Astuce** : générez `ADMIN_PASSWORD_HASH` avec `htpasswd -bnBC 10 "" "MotDePasseFort" | tr -d ':\n'`. Dans `docker-compose.yml` ou un fichier `.env` lu par Compose, échappez chaque `$` en `$$`.

### 4. Lancer avec Docker Compose

Créez un fichier `docker-compose.yml` :

```yaml
services:
  pvmss:
    image: jhmmt/pvmss:1.2.0
    container_name: pvmss
    restart: unless-stopped
    ports:
      - "50000:50000/tcp"
    environment:
      PVMSS_CLUSTER_SOURCE: "proxmox"
      PROXMOX_URL: "https://ip-or-name:8006/api2/json"
      PROXMOX_API_TOKEN_NAME: "tokenName@changeMe!value"
      PROXMOX_API_TOKEN_VALUE: "aaaaaaaa-0000-44aa-1111-aaaaaaaaaaa"
      # Every "$" of the bcrypt hash is doubled for Compose interpolation
      ADMIN_PASSWORD_HASH: "<bcrypt hash - generate your own>"
      # Plain HTTP without a TLS reverse proxy: disable Secure cookie flag (set "true" behind HTTPS)
      PVMSS_COOKIE_SECURE: "false"
      LOG_LEVEL: "info"
      LOG_OUTPUT: "stdout"
      LOG_FORMAT: "console"
      SESSION_SECRET: "replace-with-output-of-openssl-rand-hex-32" # generate: openssl rand -hex 32
      PVMSS_PORT: "50000"
      PVMSS_DB_PATH: "/data/pvmss.db"
      TZ: "Europe/Paris"
    volumes:
      - pvmss_data:/data
    deploy:
      resources:
        limits:
          cpus: "1"
          memory: 128M

volumes:
  pvmss_data: {}
```

Démarrez le conteneur :

```bash
docker compose up -d
```

### 5. Lancer avec `docker run`

```bash
docker run -d \
  --name pvmss \
  --restart unless-stopped \
  -p 50000:50000 \
  -v pvmss_data:/data \
  -e ADMIN_PASSWORD_HASH='<bcrypt hash - generate your own>' \
  -e LOG_LEVEL=info \
  -e LOG_OUTPUT=stdout \
  -e LOG_FORMAT=console \
  -e PROXMOX_API_TOKEN_NAME='tokenName@changeMe!value' \
  -e PROXMOX_API_TOKEN_VALUE="aaaaaaaa-0000-44aa-1111-aaaaaaaaaaa" \
  -e PROXMOX_URL=https://ip-or-name:8006/api2/json \
  -e PVMSS_CLUSTER_SOURCE=proxmox \
  -e PVMSS_COOKIE_SECURE=false \
  -e PVMSS_PORT=50000 \
  -e PVMSS_DB_PATH="/data/pvmss.db" \
  -e SESSION_SECRET="$(openssl rand -hex 32)" \
  -e TZ=Europe/Paris \
  jhmmt/pvmss:1.2.0
```

L'application est disponible sur [http://localhost:50000](http://localhost:50000). Connectez-vous avec votre compte Proxmox, ou cliquez sur **Administrateur local** sur la page de connexion pour vous connecter en `admin` avec le mot de passe correspondant à `ADMIN_PASSWORD_HASH`.

Mot de passe d'administrateur local perdu ? Le propriétaire réinitialise les comptes en base sous **Admin > Paramètres > Comptes** ; l'`admin` d'amorçage se change en définissant un nouveau `ADMIN_PASSWORD_HASH` puis en redémarrant - ce qui sert aussi de secours si le propriétaire créé par l'assistant s'est verrouillé.

### Voir les logs

```bash
docker logs -f pvmss
```

### Déploiement sur Kubernetes

Le chart Helm est publié sous forme de paquet OCI ([sources et valeurs](https://github.com/julienhmmt/pvmss/tree/main/helm)) :

```bash
helm install pvmss oci://ghcr.io/julienhmmt/charts/pvmss -n pvmss --create-namespace -f my-values.yaml
```

## Architecture

- **Serveur (`server/`)** : API REST Go 1.27 (`net/http`), SQLite embarqué (`modernc.org/sqlite`, sans CGO), journalisation structurée (`log/slog`), traces/métriques OpenTelemetry et `/metrics` Prometheus. Sert `/api/v1/*`, les relais WebSocket des consoles et la SPA statique.
- **Web (`web/`)** : SPA SvelteKit en Svelte 5 (runes), TypeScript, Tailwind CSS v4, i18n Paraglide (EN/FR/DE/IT), noVNC et xterm.js.
- **Image de conteneur** : multi-architecture (`linux/amd64`, `linux/arm64`), distroless non-root (`gcr.io/distroless/static-debian13:nonroot`, UID `65532`).

## Limites connues

- Pas de VM gérées par HA, pas de migration entre clusters, et SDN / règles de pare-feu restent gérés dans Proxmox.
- Le SSO passe par un realm OpenID Proxmox configuré par cluster ; la déconnexion est locale uniquement.
- Cloud-init se limite au nom d'utilisateur, au mot de passe, aux clés SSH et à l'adresse fixe. Les fichiers cloud-init personnalisés ne sont pas pris en charge.
- Les ISO et templates de VM sont téléversés/créés dans Proxmox puis approuvés dans PVMSS.

## Sources

- [Dépôt GitHub](https://github.com/julienhmmt/pvmss)
- [Suivi des tickets et feuille de route](https://github.com/julienhmmt/pvmss/projects?query=is%3Aopen)

## Licence

PVMSS par Julien HOMMET est sous licence **GNU AGPL v3**. Voir <https://www.gnu.org/licenses/agpl-3.0.fr.html>.
