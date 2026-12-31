# Permissions Proxmox pour PVMSS

Les commandes `pveum` exactes sont
tenues à jour avec le README du projet. Ce sont les rôles recommandés ;
validez toujours la liste des privilèges contre la documentation Proxmox de
votre version PVE.

## Aperçu des rôles

PVMSS s'appuie sur des rôles et ACL Proxmox dédiés pour trois acteurs :

- **PVMSS_Service** - le compte de service du backend, utilisé via un jeton API
  (`PROXMOX_API_TOKEN_NAME` / `PROXMOX_API_TOKEN_VALUE`). Il effectue les
  opérations cluster, nœud, VM, stockage, réseau et utilisateur/pool pour le
  compte de l'application.
- **PVMSS_Admin** - les administrateurs humains de PVMSS. Ils gèrent les VM,
  utilisateurs et pools créés par PVMSS, et consultent les ressources cluster et
  nœuds.
- **PVMSSUser** - le rôle par pool attribué automatiquement à chaque
  utilisateur de libre-service. PVMSS provisionne ce rôle, l'utilisateur, le
  pool et l'ACL lorsque vous créez un pool depuis `/admin/pools`. Vous ne le
  créez pas manuellement.

Le rôle par défaut `PVEVMUser` n'est pas utilisé par PVMSS ; les
utilisateurs de libre-service reçoivent le rôle ciblé `PVMSSUser` sur leur
propre pool à la place.

## Compte de service (PVMSS_Service)

Exécutez en tant que `root` sur le nœud Proxmox. Créez le rôle, puis
l'utilisateur et son jeton API. Le secret du jeton doit être stocké dans
`PROXMOX_API_TOKEN_VALUE`.

```bash
pveum roleadd PVMSS_Service -privs "Sys.Audit VM.Audit VM.Allocate VM.PowerMgmt VM.Console VM.Config.CDROM VM.Config.CPU VM.Config.HWType VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.Snapshot VM.Snapshot.Rollback VM.Clone VM.Migrate VM.GuestAgent.Audit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Realm.AllocateUser SDN.Audit SDN.Use"

pveum useradd pvmss-svc@pve \
  -comment "PVMSS service account" \
  -enable 1

pveum aclmod / -user pvmss-svc@pve -role PVMSS_Service -propagate 1

# PVMSSUser : rôle que PVMSS accorde à chaque utilisateur libre-service sur son pool
pveum roleadd PVMSSUser -privs "VM.Allocate VM.Audit VM.Console VM.Config.Disk VM.Config.Network VM.Config.CPU VM.Config.Memory VM.Config.Options VM.Config.Cloudinit VM.Config.CDROM VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback Datastore.AllocateSpace Datastore.Audit SDN.Use"

pveum user token add pvmss-svc@pve pvmss-service-token --privsep 0
```

`VM.GuestAgent.Audit` couvre les lectures de l'agent invité que PVMSS
effectue (`agent/ping`, `agent/network-get-interfaces`) pour que la page de la
VM affiche les adresses de l'invité ; PVMSS n'écrit jamais via l'agent, donc
`VM.GuestAgent.Unrestricted` n'est pas nécessaire. `VM.Clone` est requis pour
créer une VM depuis un template et pour dupliquer une VM. Créez vous-même le
rôle `PVMSSUser` comme ci-dessus : PVMSS ne le crée que s'il manque, ce qui
demanderait le privilège très large `Sys.Modify`. Sans `Audit`, les lectures d'adresses échouent avec
`cluster_permission_denied`.

Pour que PVMSS fasse télécharger des images cloud par un nœud, ajoutez deux
privilèges. Ils permettent d'écrire des ISO, des templates de conteneur et des
images disque sur les stockages, et de faire ouvrir n'importe quelle adresse
aux nœuds. Les images déjà sur un stockage n'en ont pas besoin.

```bash
pveum role modify PVMSS_Service --append 1 -privs "Datastore.AllocateTemplate Sys.AccessNetwork"
```

### Retirer Permissions.Modify d'un compte de service existant

Les versions précédentes de cette page donnaient `Permissions.Modify` au compte
de service. PVMSS n'en a pas besoin : `Pool.Allocate` lui permet d'accorder
`PVMSSUser` sur un pool, à condition que `PVMSS_Service` contienne tous les
privilèges de `PVMSSUser`. Sans `Permissions.Modify`, un jeton volé ne peut pas
s'accorder plus de droits, ni en accorder à d'autres.

Cette commande remplace toute la liste des privilèges. Si vous en aviez ajouté,
comme les deux des images cloud, ajoutez-les à nouveau ensuite.

```bash
pveum role modify PVMSS_Service -privs "Sys.Audit VM.Audit VM.Allocate VM.PowerMgmt VM.Console VM.Config.CDROM VM.Config.CPU VM.Config.HWType VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.Snapshot VM.Snapshot.Rollback VM.Clone VM.Migrate VM.GuestAgent.Audit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Realm.AllocateUser SDN.Audit SDN.Use"
```

Les administrateurs humains ont toujours besoin de `Permissions.Modify` sur `/` :
c'est ainsi que PVMSS les reconnaît.

### Limiter le compte de service à certaines ressources (facultatif)

`PVMSS_Service` sur `/` peut modifier toutes les VM du cluster. Si le cluster
héberge aussi des VM que PVMSS ne doit pas toucher, utilisez plutôt ces rôles.
PVMSS lit alors tout le cluster et n'écrit que là où vous l'autorisez.

Un script le fait pour vous. Lancez-le en `root` sur un nœud Proxmox. Il affiche ce
qu'il va faire et ne change rien tant que vous n'ajoutez pas `--apply` :

```bash
curl -fsSLO https://raw.githubusercontent.com/julienhmmt/pvmss/main/tools/pve/permissions.py
python3 permissions.py --storage local-lvm --protect-existing
python3 permissions.py --storage local-lvm --protect-existing --apply
```

- Répétez `--storage` pour chaque stockage approuvé dans PVMSS, y compris ceux des ISO.
- `--protect-existing` protège toutes les VM et tous les conteneurs actuels sans
  l'étiquette `pvmss`, sauf les templates. Pour les choisir, utilisez plutôt
  `--protect-pool` ou `--protect-vm`.
- `--image-storage` autorise aussi le téléchargement d'images cloud sur ce stockage.
- `--network` autorise une zone SDN ou un VNet. Il remplace le réseau par défaut :
  ajoutez `--network localnetwork` pour garder les ponts locaux.

Il crée le compte et le jeton s'ils manquent. Sinon, il garde le jeton et retire
`PVMSS_Service` du compte. Relancez-le avec les mêmes options après l'ajout d'un
invité : les protections précédentes restent, mais un stockage ou un réseau oublié
perd son accès. `python3 permissions.py --help` liste toutes les options.

La suite de cette section donne les mêmes étapes à la main.

Dans Proxmox, un rôle posé sur un chemin **remplace** celui hérité du dessus.
C'est pourquoi les rôles ci-dessous répètent certains privilèges de lecture.

```bash
# Rôles
pveum roleadd PVMSS_Audit -privs "Sys.Audit VM.Audit VM.GuestAgent.Audit Datastore.Audit Pool.Audit SDN.Audit"
pveum roleadd PVMSS_VM -privs "VM.Allocate VM.Audit VM.Clone VM.Config.CDROM VM.Config.CPU VM.Config.Cloudinit VM.Config.Disk VM.Config.HWType VM.Config.Memory VM.Config.Network VM.Config.Options VM.Console VM.GuestAgent.Audit VM.Migrate VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback"
pveum roleadd PVMSS_Pool -privs "VM.Allocate VM.Audit VM.Clone VM.Config.CDROM VM.Config.CPU VM.Config.Cloudinit VM.Config.Disk VM.Config.HWType VM.Config.Memory VM.Config.Network VM.Config.Options VM.Console VM.GuestAgent.Audit VM.Migrate VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback Pool.Allocate Pool.Audit Datastore.Audit Datastore.AllocateSpace SDN.Audit SDN.Use"
pveum roleadd PVMSS_Storage -privs "Datastore.Audit Datastore.AllocateSpace"
pveum roleadd PVMSS_Network -privs "SDN.Audit SDN.Use"
pveum roleadd PVMSS_Identity -privs "Sys.Audit User.Modify Realm.AllocateUser"

# Écriture, seulement là où PVMSS agit
pveum aclmod /vms -user pvmss-svc@pve -role PVMSS_VM -propagate 1
pveum aclmod /pool -user pvmss-svc@pve -role PVMSS_Pool -propagate 1
pveum aclmod /access/groups -user pvmss-svc@pve -role PVMSS_Identity -propagate 1
pveum aclmod /access/realm/pve -user pvmss-svc@pve -role PVMSS_Identity -propagate 1
pveum aclmod /sdn/zones/localnetwork -user pvmss-svc@pve -role PVMSS_Network -propagate 1
pveum aclmod /storage/<storage> -user pvmss-svc@pve -role PVMSS_Storage -propagate 1

# Lecture partout ailleurs, puis retrait du rôle large
pveum aclmod / -user pvmss-svc@pve -role PVMSS_Audit -propagate 1
pveum acldel / -user pvmss-svc@pve -role PVMSS_Service
```

- Répétez la ligne `/storage/<storage>` pour chaque stockage approuvé dans PVMSS.
- Répétez la ligne `/access/realm/pve` pour chaque autre realm où PVMSS crée des
  comptes.
- Pour un réseau SDN, accordez `PVMSS_Network` sur `/sdn/zones/<zone>/<vnet>`. Pour
  les réseaux privés à la demande, le compte a aussi besoin de `SDN.Allocate` sur
  `/sdn` et sur la zone dédiée.
- Avec un jeton créé avec `--privsep 1`, ajoutez les mêmes ACL pour le jeton
  (`-token 'pvmss-svc@pve!<jeton>'`) : ses droits sont ceux que le compte et le
  jeton ont tous les deux.

Protégez ensuite les VM et conteneurs qui n'appartiennent pas à PVMSS :

```bash
pveum aclmod /vms/<vmid> -user pvmss-svc@pve -role PVMSS_Audit -propagate 1
pveum aclmod /pool/<pool> -user pvmss-svc@pve -role PVMSS_Audit -propagate 1
```

Si un invité est dans un pool, protégez les deux chemins : Proxmox ajoute les
droits du pool à ceux de l'invité. Un nouvel invité créé hors de PVMSS n'est pas
protégé tant que vous n'avez pas ajouté sa ligne.

Pour télécharger des images cloud, utilisez ces rôles sur le stockage cible et les
nœuds au lieu d'étendre `PVMSS_Service` :

```bash
pveum roleadd PVMSS_Image -privs "Datastore.Audit Datastore.AllocateSpace Datastore.AllocateTemplate"
pveum roleadd PVMSS_Node -privs "Sys.Audit Sys.AccessNetwork"
pveum acldel /storage/<storage> -user pvmss-svc@pve -role PVMSS_Storage
pveum aclmod /storage/<storage> -user pvmss-svc@pve -role PVMSS_Image -propagate 1
pveum aclmod /nodes/<node> -user pvmss-svc@pve -role PVMSS_Node -propagate 1
```

Contrôlez le résultat avec `pveum user permissions pvmss-svc@pve`, puis créez une
VM de test, démarrez-la, ouvrez sa console et supprimez-la. S'il manque un
privilège, PVMSS l'indique avec son chemin.

`User.Modify` reste large : le jeton peut toujours désactiver ou supprimer tout
compte Proxmox, sauf `root@pam`.

## Administrateurs (PVMSS_Admin)

```bash
pveum roleadd PVMSS_Admin -privs "Sys.Audit VM.Audit VM.PowerMgmt VM.Console VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.HWType VM.GuestAgent.Audit VM.Migrate VM.Config.CDROM VM.Config.Options VM.Config.Cloudinit Datastore.Audit Datastore.AllocateSpace Pool.Allocate Pool.Audit User.Modify Permissions.Modify Realm.AllocateUser SDN.Audit Group.Allocate"

pveum useradd pvmss-admin1@pve \
  -comment "PVMSS administrator" -password "strong_password" \
  -enable 1

pveum aclmod / -user pvmss-admin1@pve -role PVMSS_Admin -propagate 1
```

`VM.Migrate` fait partie de ce rôle, ainsi que de `PVMSS_Service` : PVMSS
lance une migration avec le jeton du compte de service, qui doit donc avoir
`VM.Migrate`. Il ne fait pas partie du rôle par utilisateur `PVMSSUser`.

### Se connecter à PVMSS

Le nom du rôle n'a pas d'importance : à la connexion, PVMSS demande à Proxmox
si le compte détient `Permissions.Modify` sur `/`, privilège porté par le rôle
dédié `PVMSS_Admin` ci-dessus. Le rôle intégré `PVEAdmin` ne le porte pas : il ne
fait pas d'un compte un administrateur PVMSS. Conservez `-propagate 1` pour que
l'autorisation couvre toute l'arborescence. La vérification a lieu une fois par
session : une ACL ajoutée après la connexion exige une nouvelle connexion.

Le sélecteur de connexion liste les realms à mot de passe du cluster. Un compte n'entre que si PVMSS lui a attribué un pool (**Admin > Utilisateurs**) ; les administrateurs Proxmox sont exemptés. Un compte d'un
realm OpenID Connect Proxmox se connecte avec **Continuer avec SSO** une fois
le realm SSO du cluster renseigné par un administrateur ; à la première
connexion SSO, PVMSS crée le pool de l'utilisateur et lui accorde `PVMSSUser`.
Les administrateurs locaux PVMSS (gérés dans **Admin > Paramètres > Comptes**)
n'ont besoin ni de compte ni de permission Proxmox.

## Pools par utilisateur (PVMSSUser)

Une fois le rôle `PVMSSUser` en place, PVMSS crée l'utilisateur, le pool dédié et l'ACL
automatiquement lorsqu'un administrateur provisionne un pool depuis
`/admin/pools`. Aucune étape `pveum` manuelle n'est requise pour les
utilisateurs finaux. Chaque utilisateur ne voit que les VM de son propre pool.

## Recommandations de sécurité

- Utilisez des comptes Proxmox dédiés pour PVMSS ; ne partagez jamais le mot de
  passe administrateur intégré.
- Gardez le secret du jeton de service ; il porte des privilèges élevés sur tout
  le cluster. Limitez-le à certaines ressources si le cluster héberge aussi
  d'autres VM (voir plus haut).
- Restreignez les comptes de service et d'administration à leurs opérations
  respectives ; ne les réutilisez pas pour d'autres tâches.
- Préférez un jeton de service dédié aux jetons `root@pam` en production.

## Périmètre fonctionnel

PVMSS ne gère pas les fonctionnalités Proxmox suivantes via sa propre
interface : sauvegardes et restauration, conteneurs LXC, orchestration SDN
au-delà de la lecture des ponts, pare-feu Proxmox, haute disponibilité,
réplication de stockage, et gestion spécifique Ceph/RBD. Celles-ci restent
administrées directement dans Proxmox.

## Familles d'API utilisées par PVMSS

PVMSS appelle les familles d'API Proxmox standard :

- **Authentification & utilisateurs** : `/access/ticket`, `/access/users`,
  `/access/password`, `/access/roles`, `/access/acl`, `/pools`.
- **Cluster & nœuds** : `/cluster/status`, `/nodes`, `/nodes/{node}/status`.
- **Gestion des VM (QEMU)** : `/nodes/{node}/qemu`, ses sous-chemins `config`
  et `status`, et la suppression de VM.
- **Stockage** : `/storage`, `/nodes/{node}/storage`,
  `/nodes/{node}/storage/{storage}/content`.
- **Réseau** : `/nodes/{node}/network`.
- **Console / VNC** : `/nodes/{node}/qemu/{vmid}/vncproxy` et `vncwebsocket`.

Les rôles ci-dessus couvrent ces appels.

**Réinitialiser le TOTP** depuis PVMSS agit avec le compte Proxmox saisi, pas avec le token de service : ce compte doit avoir `User.Modify` sur `/access/groups` (ou sur un groupe contenant l'utilisateur visé). `root@pam` convient.

## Accès aux ponts

Infrastructure > Ponts affiche les ponts Linux, les ponts Open vSwitch et les VNets SDN visibles par le service sur chaque nœud. Approuvez chaque réseau par nœud. L’alias du VNet apparaît en commentaire.

Accordez `SDN.Use` sur `/sdn/zones/<zone>/<vnet>` pour chaque VNet autorisé ou sur `/sdn` pour tous les réseaux. Conservez l’accès aux ponts locaux sur `/sdn/zones/localnetwork`. La lecture des métadonnées SDN nécessite aussi `SDN.Audit`. L’approbation ne crée aucun réseau et ne modifie pas les droits Proxmox.

Si un VLAN d’isolation est imposé, approuvez uniquement les VNets compatibles avec le marquage VLAN. Sur les autres VNets, laissez la carte sans marquage et indiquez le VLAN 0 pour les plages IP. Proxmox refuse les tags sur ces VNets. Les clones conservent les cartes et les tags de la source.
