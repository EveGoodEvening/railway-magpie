# Railway operations

For an empty volume, use the [fresh deployment guide](../README.md#deploy-a-fresh-instance). For any imported or restored volume, follow the [offline gate](recovery.md#before-first-start) before Magpie starts.

## Runtime and networking

- Railway supplies `RAILWAY_VOLUME_NAME` and `RAILWAY_VOLUME_MOUNT_PATH=/config`. Never copy instance metadata into service or template variables. Keep one replica with an attached volume; no horizontal autoscaling.
- `RAILWAY_RUN_UID=0` lets the supervisor prepare the mount. It drops to `65532:65532` before running Magpie. Set `/healthz` in Railway itself; the Docker healthcheck does not configure it. The supervisor has a 60-second readiness budget; Railway's timeout is separate.
- Keep one HTTPS HTTP domain targeting port 8080, without a TCP proxy. [Networking changes apply immediately](https://docs.railway.com/deployments/staged-changes#caveats). `MAGPIE_PUBLIC_URL` should be the canonical HTTPS root; readiness and login do not require it. The login cookie is Secure even when Railway uses HTTP to reach the container.
- On SIGTERM, Magpie can drain admitted work for 20 seconds. The supervisor enforces a 25-second shutdown cutoff; give Railway 30 seconds. SIGINT stops without promising drain. Expect downtime when replacing the sole writer. Railway HTTP streams have a 15-minute limit and a 5-minute inactivity limit; WebSocket limits differ.
- Optional vendor OAuth uses the authenticated Callback URL paste flow. Never include a callback URL in a support ticket.

Railway references: [volumes](https://docs.railway.com/volumes), [healthchecks](https://docs.railway.com/deployments/healthchecks), [target ports](https://docs.railway.com/networking/domains/working-with-domains#target-ports), [restart policy](https://docs.railway.com/deployments/restart-policy), [draining](https://docs.railway.com/deployments/reference#singleton-deploys), [network limits](https://docs.railway.com/networking/public-networking/specs-and-limits).

## Back up the volume

Native snapshots and restore require Pro or verified equivalent entitlement. Railway support notes that [Hobby is ineligible](https://station.railway.com/questions/volume-back-ups-and-cold-starts-adf65411) and [Free has no offline native path](https://station.railway.com/questions/safe-manual-backup-of-persistent-volume-6a58df7b). Backups are not required for fresh installation.

- In **Backups**, explicitly enable **Daily** and **Weekly**; Composer does not enable them. Verify both schedules and inspect a completed snapshot. Daily retention is 6 days; weekly retention is 27 days.
- Check the manual backup limit (50% of volume capacity), sufficient backup/restore capacity, incremental charged storage and plan cost. Rehearse restore periodically with owner authorization. These are storage snapshots, not automatically application-consistent or off-project backups. See [Railway backup limits and semantics](https://docs.railway.com/volumes/backups).
- A READY volume is not enough for [CLI file download](https://docs.railway.com/cli/volume#options-for-files-download); it needs a running deployment. [Native snapshots cannot be downloaded](https://station.railway.com/questions/volume-file-download-times-out-during-sf-39747701). No portable quiesced Railway export is established here for any plan: it would require demonstrably stopped writes, all of `/config` with metadata, the separate web key and a proven restore. Neither live download nor the local Docker tar recipe is a substitute.

## Upgrade or change configuration

1. Record the deployment ID, wrapper commit and image pin, volume ID, and current web key version (not its value).
2. Before an upgrade or risky configuration change, require a completed, verified recovery point, a tested preserving restore path and sufficient capacity. With native backup entitlement, stop the sole writer gracefully, verify it stopped, then snapshot the entire volume while it stays stopped. Verify completion and the selected recovery point. If any prerequisite is unavailable, stop unless a separately validated preserving backup meets the same requirements.
3. Upgrade by deploying the reviewed wrapper revision and image pin with the same volume and current key. Never upgrade through Magpie's native update hook. Record both deployment IDs; **Restart** is neither an upgrade nor proof of replacement.
4. Check `/healthz`, administrator login, saved settings and working provider/gateway access.

## Rotate the web key

If the key is compromised, remove public ingress and stop the old deployment before the rotation. Privately generate and retain the new secret, stage `MAGPIE_WEB_KEY`, and deploy with the same volume. Verify new login, rejection of the old key and cookie, and independent gateway access before re-exposing the service.

Railway **Rollback** restores custom variables; **Redeploy** reuses the selected deployment's build/deploy configuration. Deploy prior reviewed source with **current variables** instead of reusing a pre-rotation deployment snapshot. See [deployment actions](https://docs.railway.com/deployments/deployment-actions).

## Roll back or restore

- **Compatible state:** deploy the previous reviewed runtime with current variables. Retain the verified pin and its instructions; do not fall back to the unwrapped upstream image.
- **Incompatible state:** stop the failed writer. Restore the verified pre-upgrade backup into a **new volume**. Use the matching old image and the **intended current** administrator key.
- **Native restore:** with entitlement, a verified recovery point, a proven restore procedure and sufficient capacity, use **Backups → Restore**. This stages a new mounted volume on the **original service in the same project and environment**. Clicking **Deploy** applies the swap and starts Magpie; it is not an offline editor, export or separate inspection instance. Follow the [offline gate](recovery.md#before-first-start) before applying it. If the restored volume cannot be inspected offline or independently verified hook-free, leave the swap staged. Keep the old unmounted volume until verification. See [Railway restore mechanics](https://docs.railway.com/volumes/backups#how-to-restore-a-backup).
- Without the native prerequisites, use only a separately validated preserving restore path. Never wipe a volume to recover: wiping deletes its backups.

Keep public ingress off until the restored instance passes [private validation](recovery.md#before-restoring-public-access). Then restore intended deploy/restart settings and ingress.

## Author a Composer template

Prefer authoring from scratch in [Composer](https://docs.railway.com/templates/create). Use the [fresh deployment settings](../README.md#deploy-a-fresh-instance), with these variable values:

| Variable | Composer value |
| --- | --- |
| `MAGPIE_WEB_KEY` | `${{secret(64, "0123456789abcdef")}}` |
| `MAGPIE_PUBLIC_URL` | `https://${{RAILWAY_PUBLIC_DOMAIN}}` |

Before saving an imported scratch project, replace literal web keys with the expression above. Remove provider/gateway/OAuth credentials, credential-bearing URLs, generated hostnames, volume-instance metadata and seeded state. Keep the public domain reference and one empty volume definition. Review variables, descriptions and overview. Public networking on first boot is acceptable only because missing prerequisites fail closed and Magpie authorizes requests independently of readiness.

Before sharing an actual template URL, test it unlisted in an authorized Railway workspace against the published source:

1. Record the wrapper commit/image, mount and volume identity/permissions, target port 8080, restart policy and resolved canonical URL. Verify first readiness and real HTTPS form login, Secure cookie and authorization. No manual target-port, mount, ownership or canonical URL fix-up counts as a fresh pass; do not assume Composer has a target-port editor.
2. Confirm two fresh instances generate different administrator keys. A **new deployment** of the same instance must retain its realized key and usable state on the same volume.
3. Check native shutdown and measure singleton downtime during replacement.
