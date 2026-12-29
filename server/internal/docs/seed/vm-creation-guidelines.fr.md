# Règles de création de VM

Les valeurs de cette page sont celles du portail par défaut. Votre
administrateur peut imposer des limites plus strictes.

## Nommage

Les noms de VM sont des noms d'hôte : minuscules, tirets, 63 caractères au
plus, uniques dans votre pool. Un nom descriptif comme `web-prod-01` se retrouve plus facilement que `vm1`
dans la liste des VM et le journal d'activité. PVMSS convertit les majuscules en minuscules.

## Sources

- **ISO** - installation depuis une image approuvée par l'administrateur ; la
  VM démarre sur l'installeur tant que le disque est vide, puis sur son disque
  une fois installée, même si l'ISO reste montée.
- **Template** - clone d'un template Proxmox approuvé. La VM reste sur le nœud
  du template et le disque ne peut pas être plus petit que celui du template. Si le template gère cloud-init, choisissez votre
  nom d'utilisateur, un mot de passe et des clés publiques SSH dans
  l'assistant. Sinon, ou si vous laissez ces champs vides, le clone garde les
  accès intégrés au template : demandez-les à votre administrateur.

### Ma VM dépend-elle de son template ?

PVMSS choisit pour vous à la création de la VM :

- **Image cloud**, ou tout template avec un lecteur cloud-init : votre VM reçoit
  sa propre copie complète du disque. Elle continue de fonctionner si le template
  est supprimé.
- **Autre template, même stockage** : votre VM partage le disque du template (un
  *clone lié*). Elle est créée plus vite, et le template ne peut pas être supprimé
  tant que votre VM existe.
- **Autre template, autre stockage** : votre VM reçoit sa propre copie complète.
  L'assistant vous le signale.

### Puis-je fermer la page ?

Oui. Dès que PVMSS annonce que votre VM est en route, il termine le travail sans
la page : ressources, disques, adresse réseau, accès et démarrage. À votre
retour, la cloche en haut de la page affiche le résultat et les étapes qui ont
échoué. C'est aussi vrai quand vous dupliquez une VM.

Si PVMSS redémarre entre-temps, il reprend là où il s'était arrêté. Une seule
exception : PVMSS n'enregistre jamais votre mot de passe. S'il n'a pas pu le
définir avant le redémarrage, votre VM reste arrêtée et un avertissement vous
invite à la supprimer et à réessayer.

## Ressources

- Un clone conserve le processeur et la mémoire du modèle sauf si vous
  choisissez un profil ou précisez ces ressources. Vous pouvez agrandir le
  disque de démarrage, mais pas le réduire.
- Partez d'un **profil** quand l'un d'eux correspond à votre besoin ; les
  profils encodent les combinaisons CPU/mémoire/disque approuvées.
- Les valeurs personnalisées sont bornées par la politique du cluster : une
  demande au-delà du quota utilisateur, du gabarit ou de la capacité du nœud
  est refusée avant tout appel à Proxmox.
- Laissez le nœud vide et PVMSS choisit le nœud approuvé le moins chargé avec
  assez d'espace de stockage.
- Les disques utilisent le stockage sélectionné ; choisissez-le en fonction du
  profil d'E/S attendu.

## Firmware

Les nouvelles VM démarrent en **UEFI** par défaut, avec un disque EFI dont le
magasin de clés est **vide**. Autrement dit : UEFI (GPT, variables EFI, type
de machine q35) mais **pas de Secure Boot** - PVMSS ne l'active jamais, par
choix. Secure Boot n'exécute que les chargeurs signés par les clés inscrites
dans les variables EFI, et PVMSS crée ses VM à partir de l'ISO approuvée par
l'administrateur : la plupart des médias d'installation Linux ne sont pas
signés (l'image officielle d'Arch indique elle-même ne pas prendre en charge
Secure Boot), donc avec Secure Boot activé l'installeur ne démarre jamais et
la VM s'arrête sur le shell UEFI, sans retour possible. Si vous avez besoin de
Secure Boot - pour un invité Windows 11 par exemple - activez-le dans Proxmox,
où vous pouvez vérifier que l'ISO concernée est bien signée.

Le mode Simple utilise toujours l'UEFI. Pour démarrer avec SeaBIOS, par exemple
pour un ancien système, utilisez le mode Détaillé.

Activez le **TPM 2.0** pour les invités qui l'exigent (Windows 11).

Le champ **OS** (installations depuis ISO uniquement) définit la famille du
système. Choisir **Windows 11** active l'UEFI et le TPM 2.0, que l'installation
de Windows 11 exige tous deux. Une installation Windows reçoit un disque SATA
et, sauf si vous choisissez un autre modèle, une carte réseau e1000, car son
programme d'installation n'a pas de pilotes VirtIO.

## Après la création

Les nouvelles VM apparaissent dans **Mes machines** dès la fin de la tâche de
création. Le premier démarrage peut prendre une minute ; la console affiche
la sortie de démarrage en direct.
