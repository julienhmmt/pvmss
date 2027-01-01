# Premiers pas

Bienvenue sur PVMSS, le portail en libre-service pour vos machines virtuelles
Proxmox. Ce guide explique comment vous connecter, retrouver vos VM et en
créer une.

## Apparence

Ouvrez **Apparence** en bas de la barre latérale ou dans [votre profil](/profile).
Choisissez le mode clair, sombre ou système. Le navigateur conserve votre palette
lorsque le mode change.

- **Braise** (par défaut) associe l’orange à des tons chauds.
- **Ardoise** garde l’orange sur des fonds bleutés.
- **Encre** passe du violet au mauve clair.
- **Boréal** associe le vert sapin et la menthe.
- **Obsidienne** garde l’orange sur fond blanc ou noir.

## Se connecter

Choisissez votre cluster et utilisez vos identifiants Proxmox sur la
[page de connexion](/login), ou cliquez sur « Continuer avec le SSO » quand le
cluster propose l'authentification unique. Si le cluster sélectionné est
injoignable, le formulaire l'indique - réessayez plus tard ou choisissez un
autre cluster. Si votre administrateur a ouvert
plusieurs modes de connexion, choisissez le vôtre au-dessus du formulaire :
**Compte Proxmox** (par défaut) ou **Annuaire d'entreprise**, puis saisissez
seulement votre identifiant. La page indique sous quel compte vous vous
connectez. Votre choix est mémorisé. Seuls les realms activés par votre
administrateur sont proposés, et le SSO exige un accès accordé au préalable.
Les administrateurs locaux utilisent **Connexion administrateur** pour ouvrir
la [page de connexion admin dédiée](/admin/login).

Pour LDAP, Active Directory et PAM, saisissez votre identifiant exact. Si votre
identifiant commence par `pvmss-`, conservez ce préfixe. Le nom court est disponible
uniquement dans le realm `pve`.

Si Proxmox demande un code TOTP, saisissez le code actuel de votre application d’authentification dans les deux minutes. Réessayez avec un nouveau code ou annulez pour recommencer. Si votre administrateur exige le TOTP, PVMSS affiche un QR code à scanner avec votre application. Vous pouvez aussi l’activer depuis votre **Profil**. La configuration vous donne des clés de récupération, affichées une seule fois : conservez-les. Téléphone perdu : saisissez l’une d’elles à la place du code, ou contactez votre administrateur.

Si PVMSS affiche une page de maintenance, votre administrateur a bloqué l'accès pour un moment. Vos VM continuent de tourner. La page indique la fin prévue s'il y en a une et se met à jour dès que l'accès est rétabli.

## Retrouver ses VM

Une fois connecté, vous arrivez sur la page **Mes machines**. Elle liste toutes les
machines virtuelles de votre pool sur le cluster auquel vous êtes connecté. La
barre latérale affiche le nombre de machines et d'activités en cours, et
l'indicateur de quota se trouve sous la liste. Utilisez la
recherche pour filtrer par nom, VMID ou tag. Pour voir un autre cluster,
connectez-vous à celui-ci. Les filtres sont conservés dans l'URL :
une vue filtrée peut être mise en favori.

## Créer une VM

1. Ouvrez **Créer une VM** depuis la page **Mes machines**.
2. Choisissez une source : une ISO ou un template Proxmox.
3. Choisissez un profil matériel ou saisissez des valeurs personnalisées ; le
   nœud est choisi pour vous sauf en mode Détaillé.
4. Donnez-lui un nom et validez - le portail provisionne la VM et affiche la
   progression dans le tiroir des tâches.

## Se connecter à sa VM

Les accès dépendent de la source :

- **Template** - si l'assistant affiche les champs **Connexion**, utilisez le
  compte que vous y avez saisi. Le mot de passe fonctionne sur la console ; SSH
  demande en général une clé. Sans ces champs, ou si vous les avez laissés
  vides, le système embarque les accès que votre équipe a intégrés au
  template : demandez-les à votre administrateur si vous ne les avez pas. L'onglet **Vue d'ensemble**
  de la VM affiche la commande SSH dès que la machine signale son adresse.
  Pour changer ce compte plus tard, choisissez **Modifier la connexion** dans
  cet onglet, puis redémarrez la VM depuis PVMSS.
- **ISO** - vous installez le système vous-même depuis la console du
  navigateur et choisissez votre compte pendant l'installation.

## Déplacer une VM

Pour déplacer une VM vers un autre nœud, demandez à votre administrateur PVMSS.

Pour aller plus loin, consultez les [règles de création de VM](/docs/vm-creation-guidelines)
et le [guide utilisateur](/docs/user-guide).

## Vérifier la taille d’une VM

Sous les graphiques de la vue d’ensemble, une VM en marche peut afficher une
suggestion de réduction du nombre de processeurs ou de la mémoire. Il faut au
moins 14 jours de mesures à la taille actuelle sur les 30 derniers jours.
Des pics de charge CPU restent possibles. Tenez compte des tâches planifiées
et des besoins en dehors de cette période avant de décider.
Ouvrir l’onglet Matériel ne change rien. Appliquer une nouvelle taille redémarre la VM.

## Notifications par courriel

Dans [votre profil](/profile), ouvrez **Notifications par courriel**. Indiquez
une adresse qui vous appartient ou laissez le champ vide pour utiliser votre
adresse Proxmox. Choisissez de recevoir ou non les décisions de quota et les
échecs de snapshot automatique, puis enregistrez. Ces réglages concernent votre
compte sur ce cluster. Si les administrateurs activent les courriels, les alertes
et avis d’expiration de bail sont toujours envoyés à l’adresse choisie.

## Réseaux privés

Si la fonction est activée, réservez un réseau nommé pour votre pool dans **Mes VM**. Il ne dispose ni de DHCP ni d’accès Internet. Libérez-le au même endroit quand aucune VM, aucun conteneur ni aucun instantané ne l’utilise.

Choisissez un sous-réseau IPv4 privé en /24 qui ne chevauche pas vos autres réseaux (par défaut `10.77.0.0/24`). Sélectionnez-le à la création ou rattachez-le ensuite dans l’onglet **Réseau** de la VM. La carte supplémentaire compte dans la limite de cartes de la VM. Chaque VM dispose de sa propre adresse réservée.

Pour les clones Linux compatibles avec cloud-init, PVMSS configure l’adresse privée avant le premier démarrage. Pour les installations ISO, les autres systèmes et les rattachements ultérieurs, copiez l’adresse depuis **Réseau** et configurez-la dans la VM sans passerelle. Conservez la route par défaut sur la carte principale. Détachez la carte privée depuis **Réseau** avant de libérer le réseau. Une configuration en attente ou un instantané peut maintenir la réservation d’une adresse.

En mode à la demande, réserver ou libérer un réseau recharge le réseau du cluster. Attendez la confirmation. Si l’opération reste en attente, contactez un administrateur avant de réessayer.
