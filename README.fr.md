# Proxmox VM Self-Service (PVMSS)

[![Lint](https://github.com/julienhmmt/pvmss/actions/workflows/lint.yml/badge.svg?branch=main&event=push)](https://github.com/julienhmmt/pvmss/actions/workflows/lint.yml) [![CI](https://github.com/julienhmmt/pvmss/actions/workflows/ci.yml/badge.svg?branch=main&event=push)](https://github.com/julienhmmt/pvmss/actions/workflows/ci.yml)

> Un portail libre-service léger pour Proxmox VE : les utilisateurs créent, exploitent et dépannent leurs machines virtuelles sans accès à l'interface Proxmox.

English version: [README.md](README.md)

<!-- markdownlint-disable MD033 -->
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-index-fr-dark.webp">
  <img src="img/pvmss-v1.3.0-index-fr-light.webp" alt="Page d'accueil PVMSS avec présentation des VM et des principales fonctionnalités" width="900">
</picture>
<!-- markdownlint-enable MD033 -->

<!-- markdownlint-disable MD033 -->
![Présentation de l'application](img/pvmss-v1.3.0-app-tour-fr.gif)

_Captures réalisées sur la démo locale avec des machines et des comptes fictifs._

<details>
<summary>Côté administrateur</summary>

![Côté administrateur](img/pvmss-v1.3.0-admin-tour-fr.gif)

</details>

<details>
<summary>Créer une VM en mode simple</summary>

![Créer une VM en mode simple](img/pvmss-v1.3.0-simple-vm-fr.gif)

</details>

<details>
<summary>Choisir le nœud, le stockage et le réseau en mode détaillé</summary>

![Choisir le nœud, le stockage et le réseau en mode détaillé](img/pvmss-v1.3.0-detailed-vm-fr.gif)

</details>
<!-- markdownlint-enable MD033 -->

## Essayer sans Proxmox

Avec Git et Docker, sur deux clusters simulés :

```bash
git clone https://github.com/julienhmmt/pvmss && cd pvmss
docker compose -f docker-compose.demo.yml up --build
```

La première construction prend quelques minutes. Ouvrez <http://localhost:50101> et connectez-vous avec `alice` / `pvmss-alice`. Pour la partie administration, suivez **Connexion administrateur** et utilisez le mot de passe `pvmss-e2e-admin`. Ces mots de passe sont publics : gardez la démo sur votre machine.

## Sommaire

1. [Ce que fait PVMSS](#ce-que-fait-pvmss)
2. [Démarrage rapide](#démarrage-rapide)
3. [Préparer Proxmox](#préparer-proxmox)
4. [Première connexion](#première-connexion)
5. [Modèles de VM et accès](#modèles-de-vm-et-accès)
6. [Aller plus loin](#aller-plus-loin)
7. [Limites connues](#limites-connues)
8. [Licence](#licence)

## Ce que fait PVMSS

PVMSS est une application web (API REST Go + SPA SvelteKit) qui passe par l'API Proxmox pour chaque action sur les VM et garde sa configuration dans SQLite. L'interface est disponible en français, anglais, allemand et italien.

**Pour les utilisateurs**

- Connexion avec ses identifiants Proxmox ou en SSO (le realm OpenID Proxmox du cluster, voir [docs/oidc.md](docs/oidc.md)). Un **tableau de bord** affiche votre quota, l'état de votre parc et vos machines épinglées ; **Mes machines** liste toutes les VM avec statut en direct, filtres partageables par lien, actions d'alimentation groupées et une console sur chaque ligne.
- **Création de VM** depuis une ISO approuvée ou un template Proxmox, en mode simple (une page) ou détaillé (cinq étapes) : profils matériels, placement automatique, multi-NIC, UEFI/TPM, valeurs par défaut adaptées à Windows, tags curés. Sur les templates Linux dotés d'un lecteur cloud-init, choisissez votre nom d'utilisateur, votre mot de passe et vos clés SSH. Quota atteint ? Envoyez une demande de quota depuis la même page.
- **Exploitation d'une VM** : alimentation, disques, cartes réseau, CPU/RAM, snapshots (manuels et planifiés), duplication, baux, métriques, et un journal d'activité exportable en CSV.
- **Consoles** : noVNC et série dans le navigateur, relayées par PVMSS.
- **Partout** : une palette de commandes (Cmd/Ctrl+K), une page d'activité, cinq [palettes de couleurs](#apparence), et une interface pensée pour le clavier et visant le niveau WCAG 2.1 AA.

**Pour les administrateurs**

- Plusieurs clusters Proxmox, avec tests de connexion et historique, TLS mutuel, et création de VM activable ou non par cluster ; un catalogue approuvé (nœuds, stockages, ISO, templates, bridges), des tags, et des profils matériels réordonnables et exportables/importables en JSON entre clusters.
- Images cloud : transformez une image publiée par Debian, Ubuntu et d'autres en template approuvé, puis modifiez ou supprimez les templates depuis PVMSS. Une plage d'adresses fixes par bridge et VLAN.
- Utilisateurs libre-service (utilisateur Proxmox + pool + ACL en une étape), réinitialisation de mot de passe, désactivation de compte, quotas avec dérogations par pool, plafonds de capacité par nœud, et boîte de demandes de quota.
- Un tableau de bord avec liste de démarrage et alertes à traiter, des pages de détail de nœud, une vue de toutes les machines, la migration entre nœuds, et un assistant de récupération qui reprend les pools et tags laissés par une installation précédente.
- Journal d'audit exportable en CSV, export/import de la base, comptes administrateurs locaux, et éditeur de documentation intégrée.
- Exploitation : métriques Prometheus, traces OpenTelemetry, sortie syslog SIEM, et chart Helm.

L'inventaire complet, route par route, est dans [docs/FEATURES.md](docs/FEATURES.md) (en anglais).

<!-- markdownlint-disable MD033 -->
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-my-vms-fr-dark.webp">
  <img src="img/pvmss-v1.3.0-my-vms-fr-light.webp" alt="Mes machines avec les filtres, les ressources, le statut et les actions disponibles" width="900">
</picture>

<details>
<summary>Création d'une VM, détails d'une VM et administration (données de démonstration)</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-vm-create-fr-dark.webp">
  <img src="img/pvmss-v1.3.0-vm-create-fr-light.webp" alt="Mode simple avec le profil matériel Medium sélectionné et le récapitulatif de la machine" width="900">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-vm-details-fr-dark.webp">
  <img src="img/pvmss-v1.3.0-vm-details-fr-light.webp" alt="Connexion SSH, compte de connexion et graphiques de performances de la VM web-01" width="900">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-admin-fr-dark.webp">
  <img src="img/pvmss-v1.3.0-admin-fr-light.webp" alt="Tableau de bord administrateur avec les VM les plus chargées et la capacité des nœuds" width="900">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-cloud-images-fr-dark.webp">
  <img src="img/pvmss-v1.3.0-cloud-images-fr-light.webp" alt="Page Images cloud avec les images trouvées sur les stockages et les templates créés à partir d'elles" width="900">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-templates-fr-dark.webp">
  <img src="img/pvmss-v1.3.0-templates-fr-light.webp" alt="Templates de VM avec leur taille, leur nœud, l'activation au catalogue et la modification" width="900">
</picture>

</details>
<!-- markdownlint-enable MD033 -->

### Apparence

Ouvrez **Apparence** en bas de la barre latérale ou dans votre profil. Choisissez le mode clair, sombre ou système. Le navigateur conserve votre palette quand le mode change.

| Palette | Mode clair | Mode sombre |
| --- | --- | --- |
| **Braise** (par défaut) | Papier chaud et orange | Charbon et orange |
| **Ardoise** | Gris bleuté et orange | Bleu nuit et orange |
| **Encre** | Lilas et violet | Anthracite et lavande |
| **Boréal** | Menthe et vert profond | Vert sapin et menthe |
| **Obsidienne** | Blanc et orange | Noir et orange |

<!-- markdownlint-disable MD033 -->
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/pvmss-v1.3.0-palettes-fr-dark.webp">
  <img src="img/pvmss-v1.3.0-palettes-fr-light.webp" alt="Mes machines découpée en cinq bandes, une par palette : Braise, Ardoise, Encre, Boréal et Obsidienne" width="900">
</picture>

Chaque image montre le mode clair à gauche et le mode sombre à droite.

<table>
  <tr>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-braise-fr.webp" alt="Page d’une machine avec la palette Braise"><br><b>Braise</b></td>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-ardoise-fr.webp" alt="Liste des machines avec la palette Ardoise"><br><b>Ardoise</b></td>
  </tr>
  <tr>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-encre-fr.webp" alt="Création d’une machine avec la palette Encre"><br><b>Encre</b></td>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-boreal-fr.webp" alt="Tableau de bord avec la palette Boréal"><br><b>Boréal</b></td>
  </tr>
  <tr>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-obsidienne-fr.webp" alt="Instantanés avec la palette Obsidienne"><br><b>Obsidienne</b></td>
    <td width="50%"><img src="img/pvmss-v1.3.0-palette-menu-fr.webp" alt="Menu Apparence et choix de la palette dans le profil"><br><b>Où choisir</b></td>
  </tr>
</table>
<!-- markdownlint-enable MD033 -->

## Démarrage rapide

Prérequis : Docker, un cluster Proxmox VE 9.x et un jeton d'API (voir [Préparer Proxmox](#préparer-proxmox)).

1. Générez un secret et gardez-en une copie : PVMSS chiffre les jetons Proxmox avec.

   ```bash
   openssl rand -hex 32
   ```

2. Créez `docker-compose.yml` et collez-y le secret :

   ```yaml
   services:
     pvmss:
       image: jhmmt/pvmss:1.3.0
       container_name: pvmss
       restart: unless-stopped
       ports:
         - "50000:50000"
       environment:
         SESSION_SECRET: "" # coller le secret généré
         PVMSS_COOKIE_SECURE: "false" # HTTP simple uniquement : retirer cette ligne derrière HTTPS
       volumes:
         - pvmss_data:/data

   volumes:
     pvmss_data: {}
   ```

3. Démarrez puis ouvrez <http://localhost:50000> :

   ```bash
   docker compose up -d
   ```

4. Suivez l'assistant : saisissez le code affiché par `docker logs pvmss`, créez l'administrateur, puis connectez Proxmox avec le jeton d'API.

Pour vous passer de l'assistant, définissez `ADMIN_PASSWORD_HASH` et les variables `PROXMOX_*` : voir [docs/configuration.md](docs/configuration.md#skip-the-setup-page) (en anglais).

Vous préférez `docker run` ? Passez les mêmes variables avec `-e` et montez `-v pvmss_data:/data`. Sur Kubernetes, utilisez le chart Helm de [`helm/`](helm/) (`helm install pvmss oci://ghcr.io/julienhmmt/charts/pvmss -n pvmss --create-namespace -f my-values.yaml`) ; [`helm/values.yaml`](helm/values.yaml) documente chaque valeur.

Sans Docker ? Chaque [release](https://github.com/julienhmmt/pvmss/releases) fournit un binaire statique avec une unité systemd : voir [INSTALL.md](tools/dist/INSTALL.md) (en anglais) et [exécuter le binaire](docs/configuration.md#running-the-binary-without-docker). Sur Proxmox VE, [docs/lxc.md](docs/lxc.md) (en anglais) crée un conteneur LXC et y installe PVMSS avec un seul script.

Persistez tout le répertoire `/data`, pas seulement `pvmss.db` : SQLite tourne en mode WAL et garde des fichiers `-wal`/`-shm` à côté. Chaque variable est décrite dans [docs/configuration.md](docs/configuration.md) (en anglais).

## Préparer Proxmox

Seul Proxmox VE 9.x et plus récent est pris en charge. PVMSS a besoin d'un compte de service avec un jeton d'API, et éventuellement d'un administrateur humain. En _root_ sur un nœud Proxmox :

```bash
# PVMSS_Service : rôle, utilisateur et jeton d'API utilisés par PVMSS
pveum roleadd PVMSS_Service -privs "Sys.Audit VM.Audit VM.Allocate VM.PowerMgmt VM.Console VM.Config.CDROM VM.Config.CPU VM.Config.HWType VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.Snapshot VM.Snapshot.Rollback VM.Clone VM.Migrate VM.GuestAgent.Audit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Realm.AllocateUser SDN.Audit SDN.Use"

pveum useradd pvmss-svc@pve -comment "PVMSS service account" -enable 1

pveum user token add pvmss-svc@pve pvmss-service-token --privsep 0

pveum aclmod / -user pvmss-svc@pve -role PVMSS_Service -propagate 1

# PVMSSUser : rôle que PVMSS accorde à chaque utilisateur libre-service sur son pool
pveum roleadd PVMSSUser -privs "VM.Allocate VM.Audit VM.Console VM.Config.Disk VM.Config.Network VM.Config.CPU VM.Config.Memory VM.Config.Options VM.Config.Cloudinit VM.Config.CDROM VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback Datastore.AllocateSpace Datastore.Audit SDN.Use"

# PVMSS_Admin : administrateur humain optionnel, connecté avec ses identifiants Proxmox
pveum roleadd PVMSS_Admin -privs "Sys.Audit VM.Audit VM.PowerMgmt VM.Console VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.HWType VM.GuestAgent.Audit VM.Migrate VM.Config.CDROM VM.Config.Options VM.Config.Cloudinit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Permissions.Modify Realm.AllocateUser SDN.Audit Group.Allocate"

pveum useradd pvmss-admin1@pve -comment "PVMSS administrator <nom>" -password "mot_de_passe_fort" -enable 1

pveum aclmod / -user pvmss-admin1@pve -role PVMSS_Admin -propagate 1
```

Saisissez le nom du jeton (`pvmss-svc@pve!pvmss-service-token`) et son secret dans l'assistant. Les mêmes commandes, expliquées, sont dans la page intégrée `/docs/proxmox-permissions`. Si le cluster héberge autre chose, utilisez [tools/pve/permissions.py](tools/pve/permissions.py) pour limiter le compte de service à certains stockages, réseaux et VM.

## Première connexion

Sur `/login`, au choix :

- activez l'interrupteur **Administrateur local** et connectez-vous avec l'administrateur créé par l'assistant (ou en `admin` si vous avez défini `ADMIN_PASSWORD_HASH`). Ce compte fonctionne même sans cluster joignable, et lui seul crée d'autres administrateurs locaux (**Admin > Paramètres > Comptes**) ;
- ou connectez-vous avec un compte Proxmox détenant `Permissions.Modify` sur `/` (rôle `Administrator` ou `PVMSS_Admin` ; le rôle intégré `PVEAdmin` ne l'a pas), realm `pve` ou `pam`.

Ensuite, depuis l'espace Admin : approuvez nœuds, stockages, ISO, templates et bridges, créez des profils matériels, puis votre premier utilisateur libre-service. Récupération de mot de passe et règles des comptes : [docs/configuration.md](docs/configuration.md).

## Modèles de VM et accès

Quand un template Linux a un lecteur cloud-init, les utilisateurs choisissent leur nom d'utilisateur, leur mot de passe et leurs clés SSH à la création. PVMSS les écrit par l'API Proxmox : rien à installer sur les nœuds. Sinon, un clone garde exactement ce que porte son template (voir [cloud-init](docs/upgrade.md#cloud-init-and-vm-access)). Le plus rapide est **Admin > Images cloud > Créer un modèle**, à partir d'une image cloud publiée par Debian, Ubuntu et d'autres (voir [images cloud](#images-cloud)). Pour en préparer un vous-même :

1. Installez `cloud-init` dans l'image et ajoutez un lecteur **Cloud-Init** dans Proxmox. Pour Windows, ou en secours, définissez le compte dans l'onglet **Cloud-Init** ou intégrez-le à l'image.
2. Installez et activez `qemu-guest-agent`, pour que les VM remontent leur adresse.
3. Convertissez-le (`qm template <vmid>`) et approuvez-le dans **Admin > Modèles de VM**.

Les installations depuis une ISO ne sont pas concernées : l'utilisateur crée son compte pendant l'installation, depuis la console du navigateur.

### Images cloud

Dans Proxmox, ajoutez **Import** au contenu d'un stockage de fichiers comme `local` (Datacenter > Stockage). Une image déjà présente sur ce stockage ne demande aucun autre droit. Pour que PVMSS fasse télécharger une image par un nœud, donnez au compte de service deux privilèges de plus. Ils permettent d'écrire des ISO, des templates de conteneur et des images disque sur les stockages, et de faire ouvrir n'importe quelle adresse aux nœuds :

```bash
pveum role modify PVMSS_Service --append 1 -privs "Datastore.AllocateTemplate Sys.AccessNetwork"
```

## Aller plus loin

| Sujet                                                             | Où (en anglais)                                |
| ----------------------------------------------------------------- | ---------------------------------------------- |
| Toutes les variables d'environnement, comptes admin, récupération | [docs/configuration.md](docs/configuration.md) |
| Journaux, JSON et syslog SIEM, métriques Prometheus, traces       | [docs/observability.md](docs/observability.md) |
| HTTPS, TLS mutuel, reverse proxies, WebSockets des consoles       | [docs/tls.md](docs/tls.md)                     |
| Chaque fonctionnalité, route par route                            | [docs/FEATURES.md](docs/FEATURES.md)           |
| Stack de développement, tests, contribuer                         | [CONTRIBUTING.md](CONTRIBUTING.md)             |

**PVMSS 1.3.0** prend en charge une seule réplique. Toute
rupture de compatibilité de `/api/v1/*` ou des [variables d’environnement](docs/configuration.md)
exige une nouvelle version majeure. Avant une mise à jour, sauvegardez la base SQLite.
Consultez le [guide de mise à jour](docs/upgrade.md) et le [journal des modifications](CHANGELOG.md).

**Derrière un reverse proxy** : les consoles de VM sont des WebSockets. Chaque saut doit relayer l'upgrade WebSocket et garder les connexions inactives ouvertes pendant toute une session console. Une console noire ou une erreur `1006` signifie que le WebSocket n'a jamais atteint PVMSS ; des recettes HAProxy, nginx, Caddy, Traefik et Kubernetes sont dans [docs/tls.md](docs/tls.md).

## Limites connues

- Seul Proxmox VE 9.x et plus récent est pris en charge.
- Pas de VM gérées par HA, pas de migration entre clusters ; SDN et règles de pare-feu restent dans Proxmox.
- Le SSO passe par un realm OpenID Proxmox configuré par cluster (voir [docs/oidc.md](docs/oidc.md)) ; la déconnexion est locale uniquement.

Retours et contributions bienvenus via issues ou pull requests. Prochaines versions : <https://github.com/julienhmmt/pvmss/projects?query=is%3Aopen>.

## Licence

PVMSS par Julien HOMMET est sous licence **GNU AGPL v3**. Voir <https://www.gnu.org/licenses/agpl-3.0.fr.html>.
