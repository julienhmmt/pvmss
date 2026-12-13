# Changelog

## 1.0.0 (2026-12-13)

PVMSS now runs a Go REST API and a SvelteKit portal. The rewrite developed
under the v0.4 name goes directly from 0.3.0 to 1.0.0.

- Pool users can create multi-disk VMs from approved ISOs or templates,
  open a console, manage snapshots and request more capacity.
- Administrators can manage multiple clusters, inspect connection test
  history, set quotas and review activity.
- The 1.x compatibility commitment covers `/api/v1/*` and the documented
  environment variables. Breaking changes require a new major version.

- Once a cluster is registered, creating the first local administrator
  requires a signed-in Proxmox administrator. Without one, set
  `ADMIN_PASSWORD_HASH` and restart.

### Moving from 0.3.0 or a development build

Install one replica with a fresh SQLite file. There is no database migration
or legacy settings importer. Keep the old database and configuration for
rollback. Existing VMs remain in Proxmox. See [installation and recovery](docs/upgrade.md).

Recreate the environment using [the configuration reference](docs/configuration.md).
Personal API tokens, cloud-init authoring and SSH publishing are gone.
Proxmox service tokens still connect the portal to each cluster. VM details
can still display the SSH user from a guest's cloud-init configuration.

### Portal and VM management

- Switching clusters discards late results from the previous selection.
  Template lists hide disabled nodes, and tag counts use the selected cluster.
- Template clones apply the selected profile's CPU and memory. Disk growth
  checks node limits and available storage. Additional disks use a bus with
  free slots.
- A failed session check offers a retry on protected pages. Rejected form
  submissions no longer trigger a full-page reload or an automatic retry.
- Live VM status clears completed locks. Profile refreshes keep notifications,
  and keyboard navigation follows the visible command palette order.

### Administration

- Deleting a managed SSO pool ends its owner's portal sessions and keeps
  the external account. Pool activity uses the registered owner's identity.
- Profile imports preserve IDs after a rename. Documentation edits retain
  drafts on failure, and the audit log records successful page changes.
- A staged database import can be confirmed only once successfully.
  Shutdown gives background tasks up to five seconds to finish.
- Removed the development-only `pvmss-checklist` command. The dashboard
  onboarding checklist and the recovery assistant remain available.
