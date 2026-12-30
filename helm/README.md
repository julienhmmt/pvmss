# PVMSS Helm chart

[PVMSS](https://github.com/julienhmmt/pvmss) is a self-service web portal for
Proxmox VE: users create, manage and open their virtual machines without the
Proxmox web interface.

## Requirements

- A Kubernetes cluster that can reach the Proxmox VE API (port 8006).
- A default StorageClass, or `persistence.db.storageClass`. The SQLite database
  lives on a 1 GiB volume.
- An Ingress controller or a Gateway API implementation to expose the portal.

## Install

Write a `my-values.yaml`:

```yaml
secrets:
  # Required, 32+ bytes. Generate it with: openssl rand -hex 32
  sessionSecret: "<paste the generated value>"

ingress:
  enabled: true
  className: nginx
  hosts:
    - host: pvmss.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: pvmss-ingress-tls
      hosts: [pvmss.example.com]
```

Then install the chart:

```bash
helm install pvmss oci://ghcr.io/julienhmmt/charts/pvmss --version 1.3.0 \
  -n pvmss --create-namespace -f my-values.yaml
```

Open the portal and finish the setup page: create the administrator, then connect
the first Proxmox cluster. Do it before other people can reach the portal: until
then, the first visitor can create the administrator. To avoid this, set
`secrets.adminPasswordHashBase64`.

## Install without internet access

Each [GitHub release](https://github.com/julienhmmt/pvmss/releases) after 1.1.0
has the packaged chart attached. You can also download it from the registry:

```bash
helm pull oci://ghcr.io/julienhmmt/charts/pvmss --version 1.3.0
```

Copy the `.tgz` file and the `jhmmt/pvmss` image to the isolated network, set
`deployment.image.repository` to your internal registry, and pass the `.tgz`
file to `helm install` instead of the `oci://` address.

## Main values

| Value                                                            | Default       | Purpose                                                                   |
| ---------------------------------------------------------------- | ------------- | ------------------------------------------------------------------------- |
| `secrets.sessionSecret`                                          | `""`          | Signs sessions, encrypts tokens. Required without `secrets.existingSecret`. |
| `secrets.existingSecret`                                         | `""`          | Existing Secret with `session-secret` and the optional keys.              |
| `secrets.adminPasswordHashBase64`                                | `""`          | Base64 bcrypt hash that creates the local `admin` account.                |
| `proxmox.url`, `proxmox.tokenName`, `secrets.pveApiToken`        | `""`          | Seed the first cluster. Set all three, or none to use the wizard.         |
| `persistence.db.size`, `persistence.db.storageClass`             | `1Gi`, `""`   | Database volume.                                                          |
| `deployment.image.repository`, `deployment.image.tag`            | `jhmmt/pvmss` | Image. An empty tag uses the chart's `appVersion`.                        |
| `deployment.env.PVMSS_TRUSTED_PROXY_HOPS`                        | `"1"`         | Number of reverse proxies in front of PVMSS.                              |
| `ingress.enabled`, `httpRoute.enabled`, `gateway.enabled`        | `false`       | Expose the portal with an Ingress or the Gateway API.                     |
| `tls.enabled`, `tls.clientCA.enabled`                            | `false`       | TLS and mutual TLS between the proxy and the pod.                         |
| `metrics.enabled`, `metrics.serviceMonitor.enabled`              | `false`       | Prometheus metrics on a separate port.                                    |
| `networkPolicy.enabled`                                          | `false`       | Restrict incoming traffic to the pod.                                     |

Keep `deployment.replicaCount` at `1`: SQLite, the rate limits and the quota
check live in one process.

[`values.yaml`](https://github.com/julienhmmt/pvmss/blob/main/helm/values.yaml)
documents every value. See also the
[configuration](https://github.com/julienhmmt/pvmss/blob/main/docs/configuration.md),
[TLS](https://github.com/julienhmmt/pvmss/blob/main/docs/tls.md) and
[upgrade](https://github.com/julienhmmt/pvmss/blob/main/docs/upgrade.md) guides.
Back up the database before upgrading.

## License

GNU AGPL v3.
