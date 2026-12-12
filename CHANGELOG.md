# Changelog

## 1.0.0 (unreleased)

PVMSS now runs a Go REST API and a SvelteKit portal. The rewrite developed
under the v0.4 name goes directly from 0.3.0 to 1.0.0.

- Pool users can create multi-disk VMs from approved ISOs or templates,
  open a console, manage snapshots and request more capacity.
- Administrators can manage multiple clusters, inspect connection test
  history, set quotas and review activity.
- The 1.x compatibility commitment covers `/api/v1/*` and the documented
  environment variables. Breaking changes require a new major version.

### Moving from 0.3.0 or a development build

Install one replica with a fresh SQLite file. There is no database migration
or legacy settings importer. Keep the old database and configuration for
rollback. Existing VMs remain in Proxmox. See [installation and recovery](docs/upgrade.md).

Recreate the environment using [the configuration reference](docs/configuration.md).
Personal API tokens, cloud-init authoring and SSH publishing are gone.
Proxmox service tokens still connect the portal to each cluster. VM details
can still display the SSH user from a guest's cloud-init configuration.
