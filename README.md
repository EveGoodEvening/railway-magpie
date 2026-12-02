# Magpie on Railway

Run [Magpie](https://github.com/yetone/magpie)'s web UI and gateway on one Railway HTTPS domain. This repo adds a Go supervisor to the published Magpie image and keeps application state on a single `/config` volume.

[![Deploy on Railway](https://railway.com/button.svg)](https://railway.com/deploy/WuCDtR?referralCode=0zxsdD&utm_medium=integration&utm_source=template&utm_campaign=generic)

## Deploy a fresh instance manually

> **Importing or restoring data?** [Verify the volume offline before starting Magpie](docs/recovery.md#before-first-start). Removing public ingress does not block outbound traffic.

1. **Create an empty service.** Use one replica and attach a new empty volume at `/config` in a compatible region. Leave public networking off for now.
2. **Stage the variables below before connecting source.** Generate a 64-character web key privately with `openssl rand -hex 32`. Save it separately from the volume and keep it across ordinary deployments.
3. **Deploy from GitHub.** Set Railway's healthcheck path to `/healthz` and its restart policy to **On Failure**, max 10 retries. Connect the intended branch at repo root `/` and let Railway detect the `Dockerfile`; leave build, start and pre-deploy overrides blank. Record the deployed commit. Verify the mount, `/healthz` on port 8080, and web key [privately](docs/recovery.md#check-a-private-deployment).
4. **Publish HTTPS.** Use **Generate Domain**, confirm target port `8080`, and leave TCP proxies off. Set `MAGPIE_PUBLIC_URL` to the canonical HTTPS root and deploy that change.
5. **Sign in.** Open the plain HTTPS root. Magpie shows a `401` password form; enter your provisioned web key and select **Sign in**. Never share keys in URLs or copy them from logs.

| Service variable | Value |
| --- | --- |
| `PORT` | `8080` |
| `MAGPIE_WEB_KEY` | The generated key |
| `RAILWAY_RUN_UID` | `0` |
| `RAILWAY_HEALTHCHECK_TIMEOUT_SEC` | `300` |
| `MAGPIE_DRAIN` | `20` |
| `RAILWAY_DEPLOYMENT_DRAINING_SECONDS` | `30` |

### Optional: enable the gateway

In **Settings → Network and sharing**, enable **Share on local network**. In **Gateway → Gateway keys**, review any default key, select or create an enabled gateway key, and configure a provider. Use the gateway key in clients, not the web or provider key. Sharing does not publish the backend port.

## Guides

- [Railway operations](docs/railway-operations.md): backups, upgrades, key rotation and rollback.
- [Import and recovery](docs/recovery.md): what to preserve, the offline startup gate and private validation.
- [Local Docker runbook](docs/local.md): build, verify, run, back up and restore locally.
- [Composer authoring](docs/railway-operations.md#author-a-composer-template): prepare and verify a shareable template.
