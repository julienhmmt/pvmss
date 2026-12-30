# Guide admin

Seuls les administrateurs voient cette page. La procédure complète est dans le
[Guide administrateur](/docs/admin-guide).

Les administrateurs locaux et les utilisateurs disposant du rôle Administrator ou PVEAdmin ou du droit Permissions.Modify à la racine du cluster ne peuvent ni créer ni cloner de VM. Les droits de groupe comptent aussi. En cas d’échec de la vérification, contrôlez le droit Sys.Audit du jeton de service sur /access et ses descendants.

## Infrastructure

**Clusters** connecte un ou plusieurs environnements Proxmox (URL, token
d'API, test de connexion). Chaque cluster a un identifiant (choisi à la création ; `default` pour le premier) et un libellé modifiable ; le formulaire d'édition permet aussi de renommer l'identifiant, qui est réécrit partout où PVMSS le stocke - les anciens liens cessent de fonctionner. **Nœuds** approuve les hôtes sur lesquels les utilisateurs peuvent
créer des VM. **Utilisateurs PVMSS** crée les utilisateurs self-service
(utilisateur Proxmox + pool + ACL en une étape).
**Accorder l’accès** donne à un compte Proxmox existant (`pve`, `pam`, LDAP, AD
ou OpenID) son propre pool : choisissez le domaine puis le compte, ou
enregistrez un nom externe. Le mot de passe reste inchangé, supprimer le pool
conserve le compte, et l'utilisateur se connecte avec `nom@domaine`. Sur les pages de connexion, on
choisit **Compte Proxmox** (`@pve`, ou `@pam` si ouvert) ou **Annuaire
d'entreprise** ; la page admin propose **Annuaire d'entreprise** à côté du
compte local.

**Domaines** (dans un cluster, administrateurs locaux uniquement) choisit les
domaines de connexion acceptés par PVMSS. Seul `pve` est actif par défaut.
Désactiver un domaine ferme ses sessions ; les VM restent. Un domaine disparu,
dont le type a changé, ou pour lequel vous avez **exigé la revalidation**
demande d'approuver à nouveau chaque accès dans **Examiner les accès**, après
avoir confirmé le propriétaire du compte. Un annuaire remplacé sous le même nom
n'est pas détectable automatiquement. Les utilisateurs SSO ont besoin de
**Accorder l'accès** avant leur première connexion.

Avant d’activer **Exiger TOTP** sur un cluster, vérifiez l’accès local via [/admin/login](/admin/login). Les utilisateurs sans TOTP le configurent dans PVMSS à leur connexion suivante, y compris les administrateurs Proxmox. L’option exige la vérification du certificat Proxmox. Détails et téléphone perdu : [Guide de l'administrateur](/docs/admin-guide).

### Modèles de VM et accès

Ajoutez à chaque modèle Linux un lecteur **Cloud-Init** dans Proxmox, avec
`cloud-init` installé dans l'image. Les utilisateurs choisissent alors leur nom
d'utilisateur, leur mot de passe et leurs clés SSH à la création de la VM.
Étapes : [Guide de l'administrateur](/docs/admin-guide).

Le plus rapide est **Images cloud > Créer un modèle**, à partir d'une image
cloud publiée par Debian, Ubuntu et d'autres. Dans Proxmox, ajoutez d'abord
**Import** au contenu d'un stockage comme `local`.

Pour donner une adresse IP fixe à ces VM, ajoutez une plage par réseau dans
**Ponts**, section **Plages d'adresses IP**. PVMSS y prend une adresse libre à
chaque création et la libère quand la VM est supprimée. Il ne voit pas les
appareils hors de Proxmox : réservez-lui une plage hors du DHCP. Sans plage, les
VM utilisent le DHCP.

Sans ce lecteur, sous Windows, ou si l'utilisateur laisse les champs vides, un
clone garde exactement ce que porte son modèle :

- renseignez un utilisateur et une clé SSH publique ou un mot de passe dans
  l'onglet **Cloud-Init** du modèle, ou intégrez un compte directement dans
  l'image ;
- installez et activez `qemu-guest-agent`, pour que la VM signale son adresse
  et que l'onglet **Vue d'ensemble** affiche la commande SSH.

Toutes les VM qui gardent les accès du modèle les partagent. Transmettez-les
à vos utilisateurs, ou gardez un modèle par équipe. Les installations depuis
une ISO ne sont pas concernées : l'utilisateur crée son propre compte pendant
l'installation, depuis la console du navigateur.

Vous pouvez supprimer un modèle d'image cloud sans toucher aux VM qui en sont
issues : chacune a sa propre copie complète du disque. Une VM issue d'un autre
modèle, sur le même stockage, partage le disque du modèle : Proxmox refuse de
supprimer ce modèle tant que la VM existe. Détails :
[Règles de création de VM](/docs/vm-creation-guidelines).

## Ressources et provisionnement

Les groupes **Infrastructure** et **Catalogue** permettent d'approuver ou masquer les stockages, bridges, ISO et modèles de VM que la création de VM peut
référencer. Le groupe **Catalogue** gère aussi les profils VM et les tags. Les ressources découvertes apparaissent automatiquement ; l'interrupteur
« activé » contrôle ce que voient les utilisateurs. Quand une ressource
disparaît de Proxmox, son approbation obsolète est signalée pour que vous
puissiez la retirer.

Dans la fenêtre de création ou d'édition d'un profil, le **mode expert**
remplace le formulaire par un éditeur JSON contenant un seul profil. Les noms
de champs correspondent au fichier d'export (`label`, `sockets`, `cpuCores`,
`memoryMB`, `diskGB`, `bus`, `description`) ; l'éditeur vérifie les règles PVMSS
avant l'enregistrement. L'activation reste dans la liste des profils.

## Migrer une VM

Dans **Infrastructure > Nœuds**, ouvrez un nœud : chaque VM gérée par PVMSS a
un bouton **Migrer...**. Les opérateurs passent par **Migrer** dans le menu d'actions de la VM. La fenêtre vérifie où la VM peut aller, vous choisissez
un nœud cible, relisez le résumé puis confirmez. La migration s'exécute comme
une tâche Proxmox, suivie dans le tiroir des tâches (vous pouvez fermer la
fenêtre entre-temps), et la VM quitte la liste du nœud source une fois
terminée. Une VM en marche migre à chaud, une VM arrêtée à froid.

Limites :

- Réservé aux administrateurs et opérateurs, une VM à la fois, au sein d'un seul cluster.
- Uniquement les VM gérées par PVMSS (étiquette `pvmss`).
- Les cibles sont les nœuds approuvés, en ligne et acceptés par Proxmox pour
  cette VM.
- Il n'y a pas de choix du stockage cible : les disques locaux sont emportés
  par Proxmox (`with-local-disks`) quand la VM en a.
- Les plafonds de capacité par nœud sont des avertissements, pas des blocages :
  une cible au-dessus de son plafond affiche un badge et reste sélectionnable.
- Une VM verrouillée, ou en marche avec des ressources locales (passthrough
  PCI ou USB), est refusée ; arrêtez la VM ou attendez la fin du verrou.
- Les VM gérées par HA et la migration entre clusters sont laissées à Proxmox.

La migration est consignée dans le journal d'audit (`vm.migrate`, avec le nœud
source et le nœud cible). Le jeton du compte de service Proxmox doit disposer de `VM.Migrate`
(voir les [permissions Proxmox](/docs/proxmox-permissions)).

## Politique

Chaque pool partage un budget de vCPU et de RAM au sein du cluster.
Réglez les valeurs par défaut dans **Limites**. Dans la fiche du pool,
laissez un champ vide pour hériter de sa valeur ou saisissez 0 pour supprimer
la limite de CPU ou de RAM. La mémoire est exprimée en Gio.

Toutes les VM gérées comptent, même arrêtées, avec les modifications en attente.
Abaisser une limite conserve les VM existantes. PVMSS bloque uniquement les
augmentations qui dépassent la limite concernée, y compris lors de la restauration
d’un snapshot. Les modifications des administrateurs comptent même en cas de
dépassement. Les modifications directes dans Proxmox échappent au contrôle et
sont comptabilisées après actualisation de l’inventaire. Les demandes de quota
portent uniquement sur le nombre de VM.

**Limites** définit le gabarit par cluster (sockets, cœurs, mémoire, taille de disque,
disques par VM, cartes réseau, snapshots, VLAN d'isolation) et
le quota par pool (VM max). Un pool peut avoir sa propre limite : définissez
ou retirez une surcharge depuis la page de détail du pool, et relisez-les
toutes sur la page des limites. Un utilisateur arrivé à son quota peut
déposer une demande d'augmentation depuis la page de création ; les demandes
en attente mènent les alertes du tableau de bord et le compteur de la barre
latérale. En approuver une écrit une surcharge pour le pool du demandeur
(éventuellement un autre nombre) ; refuser ne change rien. **Capacité des
nœuds** plafonne ce que PVMSS peut allouer sur chaque nœud. Les deux pages
exportent leurs réglages dans un fichier JSON et le réimportent : les limites
vers un, plusieurs ou tous les clusters, la capacité des nœuds vers le
cluster affiché ou tous les clusters en un seul fichier (les nœuds que le
cluster ne connaît pas sont signalés comme introuvables). Tout cela est appliqué côté serveur avant tout appel à Proxmox.

## Documentation

Cette page est elle-même gérée sous **Documentation** dans le menu admin. Les
administrateurs peuvent créer, modifier, activer/désactiver et supprimer des
pages Markdown en anglais et en français. Les pages intégrées (comme
celle-ci) sont marquées **système** et ne peuvent pas être supprimées, mais
leur contenu peut être modifié. Chaque page a une audience `user` (publique)
ou `admin` (administrateurs uniquement).

Le titre initial détermine l’identifiant de la page. Modifier le titre
conserve la même URL. Après l’enregistrement, vous pouvez ouvrir la page
dans la langue modifiée. En cas d’échec, le brouillon reste dans l’éditeur.
Le journal d’audit consigne les modifications réussies.

## Annonces et maintenance

Sous **Annonces**, publiez un bandeau pour les utilisateurs : un message, une
gravité, et des dates de début et de fin facultatives. Il peut aussi s'afficher
sur les pages publiques, et les utilisateurs peuvent le masquer si vous
l'autorisez.

Cochez **Maintenance** pour bloquer PVMSS pendant vos travaux. Sans dates, elle
démarre à l'enregistrement et s'arrête quand vous la désactivez. Avec des dates,
elle se déroule toute seule. Les utilisateurs sont déconnectés, voient votre
message et la fin prévue, et leurs consoles se ferment en 30 secondes au plus.
Leurs VM continuent de tourner. Les administrateurs, opérateurs et auditeurs
gardent l'accès et voient un bandeau tant que le mode est actif.

Le message ne s'affiche qu'au début de la maintenance. Pour prévenir les
utilisateurs à l'avance, publiez une annonce séparée qui indique la date.

Les snapshots automatiques sont suspendus pendant la maintenance. L'arrêt et la
suppression des VM expirées le sont aussi, et attendent encore 24 heures après la
fin, pour laisser aux utilisateurs le temps de renouveler leur bail.

Si aucun administrateur ne peut se connecter, définissez
`PVMSS_MAINTENANCE_DISABLED=true` et redémarrez PVMSS. Retirez la variable une
fois la maintenance désactivée.

## Système

La page **Infos application** affiche la version, l'environnement et l'état
des clusters. **Paramètres** regroupe le journal d'audit (avec rétention et
aperçu de purge), l'onglet **Comptes** réservé au propriétaire pour les
administrateurs locaux, et l'export / import en deux temps de la base de
données. Réinitialiser, désactiver ou supprimer un compte révoque ses
sessions ; si le seul propriétaire perd l'accès, définissez
`ADMIN_PASSWORD_HASH` et redémarrez pour redevenir propriétaire - détails
dans le [Guide administrateur](/docs/admin-guide).

**Paramètres > Notifications > Courriel (SMTP)** est désactivé par défaut.
Saisissez le relais, l’expéditeur et l’adresse ou la liste des administrateurs.
Utilisez le port 465 pour TLS implicite ou STARTTLS sur les autres ports.
Si nécessaire, renseignez les deux identifiants. Enregistrez, envoyez un test,
puis activez les envois. Les administrateurs reçoivent les demandes de quota
et les alertes de panne. Les utilisateurs peuvent choisir une autre adresse dans leur profil. Renseignez l’adresse du demandeur ou du compte du pool
dans Proxmox pour les décisions, alertes de bail et échecs de snapshot.
Désactiver les courriels vide leur file sans interrompre le webhook.

**Paramètres > Notifications** envoie des événements vers un webhook : nouvelles
demandes de quota, décisions de quota, échecs d'instantanés automatiques,
clusters injoignables, baux bientôt expirés ou expirés. L'envoi est désactivé par
défaut. Les événements de bail viennent d'une vérification quotidienne, une fois
par date de bail.

Le bloc **Configuration enregistrée** montre ce qui est en place : envoi, format,
hôte de destination, secret, adresses privées et événements. L'URL n'est jamais
réaffichée.

1. Choisissez le format : JSON pour votre propre service, ou Slack, Teams ou Discord.
2. Collez l'URL. Pour JSON, définissez aussi un secret de signature et copiez-le dans votre service.
3. Choisissez les événements, enregistrez, puis cliquez sur **Envoyer un test**.
4. Activez **Envoyer les notifications** et enregistrez.

Les messages contiennent des noms d'utilisateurs et les motifs saisis :
choisissez un canal réservé aux administrateurs. Si le destinataire est sur votre
réseau, activez **Autoriser les adresses du réseau privé**. La page liste les
dernières notifications et la raison d'un échec. L'URL et le secret ne sont plus
jamais affichés.

Si le script LXC vous a demandé un mot de passe administrateur, connectez-vous sur `/admin/login` avec le compte `admin` et ce mot de passe.

## Réseaux privés préparés

Dans **Infrastructure > Ponts**, utilisez une zone simple dédiée sur un cluster à un seul nœud. La fonction est désactivée par défaut. La commande prépare quatre VNets vides. Vérifiez les modifications en attente avant de la lancer. Appliquer le SDN recharge le réseau du nœud, publie toutes les modifications SDN et réseau de l’hôte en attente et duplique les règles NAT des zones existantes. L’activation des réservations dans PVMSS consulte Proxmox en lecture seule.

Le compte de service doit voir toutes les VM, tous les modèles, conteneurs et instantanés et pouvoir lire la zone entière et les deux configurations de pare-feu. Activez le pare-feu du datacenter avec la politique d’entrée DROP ou REJECT et gardez le pare-feu du nœud actif. N’approuvez pas ces VNets comme ponts partagés. Chaque VNet doit être actif, sans marquage VLAN, sans sous-réseau et inutilisé lors de sa première réservation. Ne donnez pas aux utilisateurs un accès direct aux VNets.

Chaque pool peut réserver un réseau. Il ne dispose ni de DHCP ni d’accès Internet. La désactivation conserve les propriétaires et maintient les VNets hors du catalogue partagé. Toute référence dans une VM, un conteneur ou un instantané empêche la libération.

Choisissez un sous-réseau IPv4 privé en /24 qui ne chevauche pas vos autres réseaux (par défaut `10.77.0.0/24`). Sélectionnez-le à la création ou rattachez-le ensuite dans l’onglet **Réseau** de la VM. La carte supplémentaire compte dans la limite de cartes de la VM. Chaque VM dispose de sa propre adresse réservée.

Pour les clones Linux compatibles avec cloud-init, PVMSS configure l’adresse privée avant le premier démarrage. Pour les installations ISO, les autres systèmes et les rattachements ultérieurs, copiez l’adresse depuis **Réseau** et configurez-la dans la VM sans passerelle. Conservez la route par défaut sur la carte principale. Détachez la carte privée depuis **Réseau** avant de libérer le réseau. Une configuration en attente ou un instantané peut maintenir la réservation d’une adresse.

### Création à la demande

Le mode préparé utilise par défaut les VNets existants. Sur un cluster testé à un seul nœud, vous pouvez choisir la création à la demande dans une zone Simple dédiée, même vide. Libérez les réseaux puis désactivez les réservations avant de changer de mode. Chaque réservation crée un VNet distinct. La libération supprime uniquement le VNet géré par PVMSS après vérification des références.

Avant d’accorder au compte de service les droits d’allocation SDN et d’audit du nœud, vérifiez que plusieurs applications du SDN préservent les règles SNAT et conntrack ainsi que la connectivité des invités. PVMSS ne peut pas vérifier cette protection sur l’hôte. Évitez toute maintenance réseau simultanée. En cas d’interruption, vérifiez le VNet, les modifications en attente et les tâches de rechargement dans Proxmox. La commande de reprise ne réapplique jamais le SDN.
