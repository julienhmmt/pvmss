# Guide utilisateur

PVMSS (Proxmox Virtual Machine Self-Service) est un portail en libre-service
qui vous permet de créer, gérer et accéder aux consoles de machines virtuelles
hébergées sur Proxmox VE, sans passer par l'interface Proxmox.

## Démarrage rapide

1. **Connectez-vous** sur la [page de connexion](/login) : choisissez votre cluster puis saisissez les identifiants fournis par votre administrateur - ou cliquez sur « Continuer avec le SSO » quand le cluster propose l'authentification unique.
2. **Retrouvez vos VM** sur la page **Mes machines** ; recherchez par nom, VMID ou tag.
3. **Créez une VM** avec le bouton « Créer une VM », puis renseignez les paramètres.
4. **Ouvrez la console** une fois la VM créée et démarrée, via le client noVNC ou série intégré.

## Accueil

Après connexion, vous arrivez sur le **Tableau de bord**. **Mes machines** liste vos VM et affiche votre consommation de quota sous la liste ; la barre latérale compte vos machines et tâches en cours. Chaque opération
longue (création, suppression, snapshot…) apparaît dans le tiroir des tâches
en haut de page : vous pouvez naviguer pendant qu'elle s'exécute.

## Créer une machine virtuelle

Ouvrez l'assistant via « Créer une VM » après connexion. Le mode **Simple**
ne demande que l'essentiel ; le mode **Détaillé** expose toutes les options.
Configurez :

- **Source** : une image **ISO** ou un **template** Proxmox à cloner - tous deux issus des listes approuvées par l'administrateur. Un clone reste sur le nœud du template et garde les accès intégrés au template, sauf si vous définissez les vôtres (voir **Se connecter à sa VM** plus bas).
- **Nom et description** : un nom en minuscules, avec tirets, unique dans votre pool. Un nom clair (`web-prod-01`) rend la liste cherchable et le journal d'activité lisible.
- **Cluster et nœud** : le nœud est choisi automatiquement (nœud approuvé le moins chargé avec assez de stockage) sauf si vous en choisissez un en mode Détaillé.
- **Profil (optionnel)** : si votre administrateur a publié des profils matériels, choisissez-en un pour remplir CPU, mémoire et disque.
- **Ressources** : sockets, cœurs, mémoire et taille de disque. Les valeurs sont bornées par la politique du cluster et votre quota.
- **Stockage** : un stockage approuvé ; l'assistant vérifie l'espace libre en direct.
- **Réseau** : une ou plusieurs cartes, chacune avec un bridge et un modèle (VirtIO, E1000, RTL8139). Le pare-feu Proxmox est toujours activé ; votre administrateur peut imposer un VLAN d'isolation.
- **Firmware** : UEFI (activé par défaut) avec un magasin de clés EFI vide - Secure Boot n'est jamais activé, car la plupart des ISO Linux ne sont pas signés et ne démarreraient pas avec. TPM 2.0 pour les invités qui l'exigent.
- **Démarrage** : choisissez si la VM démarre automatiquement après création.
- **Tags** : à choisir dans la liste gérée par l'administrateur.

L'étape **Récapitulatif** résume tout avant validation. Quand vous atteignez
votre quota (VM max) ou une limite de gabarit, la demande est refusée avant
tout appel à Proxmox.

## Se connecter à sa VM

- **Clone de template avec cloud-init** - l'assistant affiche les champs
  **Connexion** : nom d'utilisateur, mot de passe et clés publiques SSH. PVMSS
  configure ce compte au premier démarrage. Le mot de passe fonctionne sur la
  console ; SSH demande en général une clé. PVMSS ne conserve pas le mot de
  passe : notez-le.
- **Autre clone de template**, ou champs laissés vides - connectez-vous avec
  les accès que votre administrateur a intégrés au template. Toutes les VM clonées du même template les partagent ; demandez-les à votre
  administrateur si vous ne les avez pas.
- **Installation ISO** - installez le système depuis la console du navigateur
  et créez votre propre compte pendant l'installation.

Une fois la VM démarrée et son adresse signalée par l'agent invité, l'onglet
**Vue d'ensemble** affiche la commande SSH. La console du navigateur
fonctionne dans tous les cas.

## Retrouver une machine virtuelle

**Mes machines** liste vos VM avec VMID, nom, cluster, nœud, tags, statut et
actions rapides (console, détails). Recherche, filtres et tri sont conservés
dans l'URL pour mettre une vue en favori ou la partager. Sélectionnez
plusieurs lignes pour lancer une **action d'alimentation groupée** ; chaque
VM rapporte son propre succès ou sa propre erreur.

Quand PVMSS est connecté à plusieurs environnements Proxmox, la liste
couvre le cluster auquel vous êtes connecté ; connectez-vous à un autre
cluster pour voir ses VM. Une VM est toujours identifiée par son `cluster` et son `VMID` : le
même VMID peut exister sur des clusters différents sans conflit.

## Gérer une machine virtuelle

La page de détail d'une VM comporte six onglets : **Vue d'ensemble**
(connexion, métriques, ressources allouées, description), **Disques** (avec le
lecteur CD-ROM), **Réseau**, **Matériel**, **Instantanés** et **Activité**.
L'en-tête porte le statut, le bouton de console, un bouton d'alimentation et un
menu avec les autres actions.

### Vue d'ensemble et actions

- **Démarrer**, **Éteindre** (arrêt propre, agent invité / ACPI), **Redémarrer**, **Forcer l'arrêt** (coupure forcée), **Réinitialiser**, **Mettre en pause**, **Reprendre**.
- **Console** - ouvre la console graphique.
- **Démarrer sur le CD-ROM** une fois (onglet **Disques**) - redémarre sur l'ISO montée pour un seul démarrage.
- **Renommer** et modifier la **description** (le Markdown est rendu).
- **Dupliquer** - clone la VM sous un nouveau nom, sur le même nœud.
- **Supprimer** - supprime définitivement la VM (boîte de confirmation).
- **Bail** - quand le cluster utilise les baux, votre VM expire à la date affichée dans **Détails**. PVMSS vous avertit quelques jours avant, puis le dernier jour : dans les notifications, sur le tableau de bord, dans la liste des machines et sur la page de la VM. Cliquez sur **Prolonger le bail** à l'un de ces endroits pour repousser la date (dans la limite de la durée de bail du cluster). Une VM expirée est arrêtée, puis supprimée avec ses disques après un délai de grâce. D'ici là, vous pouvez encore prolonger le bail et redémarrer la VM. La démarrer sans prolonger n'empêche pas la suppression.
- **Métriques** - historique CPU, mémoire, disque et réseau sur la dernière heure, le dernier jour ou la dernière semaine, à partir de la création de la VM.

Préférez **Éteindre** à **Forcer l'arrêt**. Si l'extinction ne fait rien, l'agent
QEMU manque probablement dans la VM : installez-le, ou utilisez **Forcer l'arrêt**.

### Disques

Ajoutez un disque sur un stockage approuvé, agrandissez un disque existant ou
détachez-en un. Les emplacements de bus sont limités par VM.

### Réseau

Modifiez chaque carte réseau : bridge, modèle, tag VLAN et limite de débit
(Mbit/s).

### Matériel

Modifiez sockets, cœurs et mémoire dans les limites de la politique, choisissez
les tags dans le sélecteur prévu, et chargez ou éjectez une ISO dans le lecteur
CD-ROM.

### Snapshots

- **Créer** : saisissez un nom (commence par une lettre, puis lettres, chiffres, tirets ou underscores - 2 à 40 caractères), une description optionnelle, et choisissez d'inclure ou non l'état de la RAM.
- **Planifier** : prenez éventuellement un snapshot automatiquement chaque jour ou chaque semaine en gardant les N plus récents ; les snapshots automatiques portent le badge `auto` et seuls eux sont purgés - la planification ne supprime jamais les snapshots manuels.
- **Consulter** : nom, description, date de création et présence de la RAM ; l'état courant est marqué.
- **Restaurer** : ramène la VM à l'état du snapshot (la VM est arrêtée puis redémarrée). Opération destructive - les changements postérieurs sont perdus.
- **Supprimer** : retire définitivement un snapshot et libère son stockage.

**Quand les snapshots sont indisponibles** : l'onglet nomme le disque et le
stockage en cause. PVMSS suit la réponse de Proxmox.

| Stockage | Snapshots |
|---|---|
| ZFS, ZFS over iSCSI, LVM-thin, Ceph RBD | Oui |
| BTRFS | Oui, avec des disques raw ou qcow2 |
| Répertoire, NFS, CIFS | Avec des disques qcow2 |
| LVM | Avec des disques qcow2, sur Proxmox VE 9 avec `snapshot-as-volume-chain` activé sur le stockage |
| iSCSI utilisé directement | Non |

Tous les disques comptent, EFI et TPM compris. Sur LVM, activer
`snapshot-as-volume-chain` n'agit que sur les disques créés ensuite : demandez à
votre administrateur de convertir les anciens disques en qcow2.

**Restauration** : ZFS et les stockages avec `snapshot-as-volume-chain` ne
restaurent que le snapshot le plus récent. Pour remonter plus loin, supprimez
d'abord les plus récents.

Votre administrateur peut fixer un nombre maximal de snapshots par VM. Les
snapshots consomment du stockage : supprimez les anciens devenus inutiles.

### Activité

Chaque action effectuée sur la VM via PVMSS - qui, quoi, quand. Cochez des
lignes (ou la case de sélection de la page) et **Exporter en CSV** ne
télécharge que les entrées cochées ; sans sélection, il télécharge toutes les
entrées de la plage choisie (dernières 24 heures, 7 jours, 30 jours ou tout).

## Consoles

La page console propose deux clients :

- **Graphique** (noVNC) - l'affichage graphique, avec les mêmes actions d'alimentation que la page de détail.
- **Texte** (terminal série, xterm.js) pour les invités dotés d'un port série ; vous pouvez activer un port série sur une VM qui n'en a pas.

Les deux sont relayés par PVMSS avec un ticket à usage unique ; aucun accès
direct à Proxmox n'est nécessaire.

## Limites

Votre administrateur contrôle la plupart des limites par cluster ; PVMSS les
applique côté serveur avant tout appel à Proxmox.

- **Quota** - nombre maximal de VM de votre pool (défaut du cluster, éventuellement surchargé pour votre pool par l'administrateur).
- **Gabarit** - plafonds par VM : sockets, cœurs, mémoire, taille de disque, cartes réseau et snapshots.
- **Nom de VM** - un nom d'hôte en minuscules, 63 caractères maximum, unique dans votre pool.
- **Description** - 512 caractères maximum.
- **Actions groupées** - 100 VM maximum par requête.
- **Nom de snapshot** - une lettre puis lettres, chiffres, tirets ou underscores, 2 à 40 caractères ; `current` est réservé.

## Bonnes pratiques

- Utilisez des noms de VM descriptifs, avec tirets.
- Partez d'un profil quand l'un d'eux correspond à votre besoin.
- Ne conservez que les snapshots qui marquent une étape significative.

## Limitations connues

- Seules les VM KVM/QEMU sont prises en charge ; pas les conteneurs LXC.
- Les sauvegardes se font dans Proxmox, pas dans PVMSS. Seuls les administrateurs peuvent migrer une VM.
- Le réseau avancé (règles de pare-feu, SDN) se configure dans Proxmox.

## Sécurité et confidentialité

- Les sessions console sont authentifiées et liées à la session.
- Chaque utilisateur ne voit et ne gère que les VM de son propre pool ; c'est vérifié côté serveur à chaque requête.
- L'accès administrateur est séparé et exige une authentification supplémentaire.

## Astuces

- Changez votre mot de passe depuis la page **Profil** (les comptes SSO n'ont pas de mot de passe PVMSS - il est géré par le fournisseur d'identité).
- Utilisez la page de recherche pour retrouver une machine rapidement, sans faire défiler la liste.
- Mettez en favori des listes filtrées et des pages de détail de VM.
- L'application suit la langue de votre navigateur, et vous pouvez choisir une autre langue sur votre page **Profil** - français, anglais, allemand et italien sont disponibles.
