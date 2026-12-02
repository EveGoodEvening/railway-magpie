# Magpie on Railway

Manual Railway deployment; shareable template not yet created. The root Dockerfile adds a small Go supervisor to the published [Magpie](https://github.com/yetone/magpie) runtime. Neither Magpie nor its tools are rebuilt. The template runs the headless Web UI and gateway on one public HTTPS origin and keeps all application state on one volume.

## Railway settings

Use this table for both manual setup and Composer authoring. Docker's healthcheck alone does not configure Railway.

| Setting | Required value | Where to configure or check |
| --- | --- | --- |
| Source/build | Accessible GitHub branch; root `/`; auto-detected root `Dockerfile`; blank build/start/pre-deploy overrides | Set source, branch and root; record the deployed wrapper commit |
| Topology | One service, one replica, one attached volume at `/config`, compatible region; one HTTPS HTTP domain; no TCP proxy | Verify effective single writer; no horizontal autoscaling |
| Port | `PORT=8080`; health port and HTTP domain target 8080 | Verify or set the target in manual setup. A fresh Composer deployment must resolve to 8080 without a fix-up; do not assume Composer has a target-port editor |
| Administrator secret | `MAGPIE_WEB_KEY`: manual, privately generated 64-character random hex literal; Composer, `${{secret(64, "0123456789abcdef")}}` | Retain the realized key across ordinary deployments; each fresh Composer instance must generate a different one |
| Public URL | `MAGPIE_PUBLIC_URL`: manual, actual canonical root HTTPS URL; Composer, `https://${{RAILWAY_PUBLIC_DOMAIN}}` | Optional for readiness and login, expected to resolve correctly on fresh Composer deployment |
| Bootstrap | `RAILWAY_RUN_UID=0` | Root sets up the mount, then both supervisor and Magpie run as numeric `65532:65532` |
| Health | Path `/healthz`; `RAILWAY_HEALTHCHECK_TIMEOUT_SEC=300` | Set the path and use the variable for its timeout; the wrapper's own initial readiness budget is 60 seconds |
| Shutdown | `MAGPIE_DRAIN=20`; `RAILWAY_DEPLOYMENT_DRAINING_SECONDS=30` | SIGTERM drains admitted work; the wrapper enforces 25 seconds. SIGINT stops without promising drain |
| Restart | On Failure, maximum 10 | Verify the effective policy (Railway default); set it in the manual dashboard if needed |
| Mount metadata | Platform supplies `RAILWAY_VOLUME_NAME` and `RAILWAY_VOLUME_MOUNT_PATH=/config` | Never copy instance metadata into service variables or a template |
| Backups | Configure native snapshots after installation only on Pro or verified equivalent entitlement | Confirm manual/scheduled backup and restore access; not a prerequisite to basic installation |

Railway references: [Composer](https://docs.railway.com/templates/create), [volumes](https://docs.railway.com/volumes), [healthchecks](https://docs.railway.com/deployments/healthchecks), [target ports](https://docs.railway.com/networking/domains/working-with-domains#target-ports), [restart policy](https://docs.railway.com/deployments/restart-policy), [draining](https://docs.railway.com/deployments/reference#singleton-deploys).

### Manual deployment and first login

1. **Fresh volume:** create an empty service without a domain or TCP proxy. Attach a new empty volume at `/config`. Generate the administrator secret privately with `openssl rand -hex 32`, store it separately before sealing it, and stage the literal value and other table settings.
2. Connect the GitHub source and deploy with blank overrides only after staging the fresh-volume settings. For an **import or restore**, follow the offline gate below instead: connecting source or applying staged changes can start a deployment. Verify privately that the intended mount, secret and `/healthz` are active. **Generate Domain** only after private checks pass; [networking changes apply immediately](https://docs.railway.com/deployments/staged-changes#caveats). Verify target port 8080, stage the canonical HTTPS URL and deploy that change.
3. Open the **plain HTTPS root**. The first page is a `401` with a password form. Paste the provisioned `MAGPIE_WEB_KEY` and submit **Sign in**. Ignore the stock form's reference to startup logs: use the provisioned secret, never logs. Do not send query-key links; a private query-key login is possible, but URLs leak through browser history or sharing. The login cookie is Secure on HTTPS, including with a plain-HTTP backhaul.
4. After login, use **Settings → Network and sharing → Share on local network** to allow remote gateway clients, then **Gateway → Gateway keys** to manage an enabled key and configure a provider. Sharing can create a default key; review it. Gateway, provider and web keys are independent; never use the web key in gateway clients. Sharing does not publish the backend port. Optional vendor OAuth uses the authenticated Callback URL paste flow; it is not required for deployment, and a callback must never be attached to a support ticket.

### Composer owner checklist

Prefer authoring from scratch. If importing a scratch project, before saving replace literal administrator keys with the exact secret expression in the table. Remove all provider/gateway/OAuth credentials, credential-bearing URLs, generated instance hostnames, volume-instance metadata and seeded state. Keep the public domain reference and an empty volume definition. Review variables, descriptions and overview. Public networking on first boot is acceptable only because missing prerequisites fail closed and Magpie enforces its own authorization; readiness does not authorize requests.

Before sharing, test an actual unlisted Composer URL on an authorized Railway workspace against the published source. Record wrapper deployment commit/image, mount/volume identity and permissions, effective target/restart/canonical URL, first readiness and real HTTPS form/cookie/auth, then verify a **new deployment** on the same volume retains the key and usable state. Check distinct keys on two fresh instances, native shutdown and singleton downtime. No manual target-port, mount, ownership or canonical URL fix-up counts as a fresh Composer pass.

## Persistence and private recovery

Keep **all of `/config`**: settings/provider/gateway state under `/config/magpie`, agent/project/session files in `/config/home`, and XDG cache/data/state. Preserve numeric ownership, modes and links. Paths outside the volume, including overridden `CODEX_HOME`, `CLAUDE_CONFIG_DIR` and external project paths, need deliberate relocation or a separate durable mount. External clients' transcripts are not copied here. The administrator key is separate from the volume and must be retained for login and cookie continuity.

The runtime locks the mount before changing fixed directory metadata and does not recursively change descendant ownership. Resolve imported ownership offline only after backup, with no writer. Unreadable/invalid core stores block startup; the wrapper never recovers from `.bak` or modifies invalid data. Recover from a validated backup or use native repair only on an isolated offline copy.

**Before attaching or swapping imported/restored state on Railway:** disable automatic deployments and automatic restarts during recovery. Stop the old writer and remove existing HTTP domains and TCP proxies; keep untrusted clients off the private network too. Do not connect GitHub, apply a staged volume swap, or start Magpie until the new volume passes [offline update-hook recovery](#offline-update-hook-recovery) or has already been verified hook-free, including the live fallback. A private deployment still has outbound network access. If preserving offline recovery is unavailable and that verification cannot be established, **stop without deploying**.

After the offline gate, start without public ingress. For private admin checks, register an SSH key and copy the **Service Instance ID**, not the Service ID. Use [Railway SSH forwarding](https://docs.railway.com/cli/ssh#forward-a-port-with-ssh--l): `ssh -N -L 127.0.0.1:18080:127.0.0.1:8080 INSTANCE_ID@ssh.railway.com`. Check readiness through this tunnel; use a trusted loopback TLS terminator in front of it for login with the Secure cookie. This works without a domain and is only for checks **after** offline verification, not for editing a stopped volume.

Before exposing an import/restore, do a **private** policy review even if readiness is green:

- Leave **Join with a password** off unless explicitly intended. Inspect through native admin controls; inspect `/config/magpie/join.json` privately. With no public domain, disable in Settings or use authenticated `POST /api/settings/join` with `{"password":""}`. Review and revoke already-issued keys separately. Native public pages and CORS preflights are not administrative access; some routes use native password/token/proof authorization.
- **Require a client certificate** must remain off for Railway's HTTP backhaul. If necessary, stop the writer, run `mtls off` with `magpie_offline` below, and repeat authenticated proxy checks privately. Readiness alone does not detect this opt-in. Do not enable upstream proxy trust; the application sees the wrapper's peer, not an original-client-IP allowlist.
- Native application update hooks must be absent. Saved `updateHook` takes precedence over environment, and pinned `magpie settings set/list` cannot manage or verify these fields. Use the [offline hook recovery](#offline-update-hook-recovery) before **any** start of an imported or restored volume. Upgrades replace the image, never via native hooks.

## Local verification and operation

Use Linux with Docker and Buildx, and **Go 1.26.8** (`go`, `gofmt` on `PATH`; `GOTOOLCHAIN=local`). `make verify` runs formatting/vet/Dockerfile checks, both wrapper cross-builds, native derivative/fixture builds, focused units and serial synthetic Docker contracts. It does not run arm64 containers, a browser or vendor OAuth, or use Railway credentials. The build uses a memory-capped BuildKit worker; contracts cap test containers and publish only to loopback. Wrapper/Docker output is deliberately fixed and does not include native child diagnostics. This is not a guarantee about Railway edge/platform logs.

Native image `railway-magpie:local` is built from Magpie `0.1.5359`, commit `be55c45425c4df7fab3433df6d515a2192be86c6`, OCI index `sha256:d1075aea0215edde4518cda4ffde86da5dc8468f97d0a1c4ec85f1554d626620`. The Go 1.26.8 bookworm builder index is `sha256:dc9ad6c05acc7a88e5b71bde60a5fe3bd4b9f0db209011711b464107438a8107`. Upstream workflow/tag correspondence is not a provenance attestation. Native plugin/vendor downloads remain upstream dependencies.

### Local first boot (fresh volume only)

This block allocates a new Docker volume. For existing, imported or restored state, use the [offline import and private-validation procedure](#persistence-and-private-recovery) instead. Keep the resulting `$image`, `$name` and `$volume` for later operations.

```sh
image=${image:-railway-magpie:local}
name=${name:-magpie-local}
# .env.local is a private chmod 600 file containing MAGPIE_WEB_KEY=<provisioned key>.
if volume=$(docker volume create) && [ -n "$volume" ]; then
  docker run -d --name "$name" --memory 768m --memory-swap 768m \
    -p 127.0.0.1::8080 --env-file ./.env.local \
    -e RAILWAY_VOLUME_NAME="$volume" -e RAILWAY_VOLUME_MOUNT_PATH=/config \
    --mount type=volume,source="$volume",target=/config,volume-nocopy "$image" &&
    docker port "$name" 8080/tcp
else
  unset volume
  printf '%s\n' 'New Docker volume allocation failed; Magpie was not started.' >&2
  false
fi
```

Use a trusted local TLS terminator for authenticated tests/use; the wrapper always sets Secure and raw Docker HTTP is not the public deployment. Do not publish 3425/3430. Do not use `--init`, a host/shared PID namespace, or a start override: the wrapper must be PID 1 so container teardown can remove all remaining descendants. Docker's inherited anonymous volume is not a declared volume.

While Magpie is running, make administrative writes through its authenticated UI or API. Do not write to `/config` through `docker exec`, Railway SSH, another container or a host job. Do not schedule out-of-band writers alongside automatic restarts or replacement. PID 1 waits for the supervised process tree; it cannot establish that an independent writer has stopped.

### Local offline native CLI

For a native CLI operation such as `magpie_offline mtls off`, disable automatic starts, stop the service, verify it exited cleanly and keep all other writers stopped until the command exits. Use the reviewed image and inspected, initialized volume. This helper checks the clean fence and holds both locks while the network-disabled command runs. Use only a synchronous maintenance command, never a server or background job.

```sh
magpie_offline() {
  docker volume inspect "$volume" >/dev/null || return
  docker run --rm --network none --memory 768m --memory-swap 768m \
    --user 65532:65532 --entrypoint /bin/sh \
    -e HOME=/config/home -e XDG_CONFIG_HOME=/config -e XDG_CACHE_HOME=/config/cache \
    -e XDG_DATA_HOME=/config/data -e XDG_STATE_HOME=/config/state \
    -e MAGPIE_ADDR=127.0.0.1:3425 -e MAGPIE_DRAIN=20 \
    --mount type=volume,source="$volume",target=/config,volume-nocopy "$image" -ec '
      exec 3</config
      flock -xn 3 || { echo "Volume lock unavailable." >&2; exit 1; }
      lock=/config/.railway-magpie.lock
      test ! -L "$lock" && test -f "$lock" || exit 1
      exec 4<"$lock"
      flock -xn 4 || { echo "Volume lock unavailable." >&2; exit 1; }
      test "$(stat -c "%u:%g %a %h %s" "$lock")" = "0:65532 640 1 1"
      test "$(cat "$lock")" = 0 || { echo "Writer fence is not clean." >&2; exit 1; }
      /magpie "$@"' -- "$@"
}
```

Redirect any credential-bearing CLI operation/output to a private terminal or `0600` file, never into deployment logs or support evidence.

### Offline update-hook recovery

Stop the sole writer and verify it exited. Block automatic restarts and other writers. First take and verify a preserving full-volume backup; for a cleanly stopped local wrapper use the tar procedure below. Keep the external web key separately. The deployed service must not start with the imported state: even a private admin endpoint would require launching Magpie before the hook is cleared. Where an isolated stopped-volume helper or equivalent preserving offline recovery is unavailable, keep the service stopped and unexposed. Railway CLI file access is not an offline editor.

Set `$image` to the reviewed derivative and `$volume` to the existing, inspected import or restore volume:

```sh
docker run --rm --network none --memory 768m --memory-swap 768m \
  --user 65532:65532 \
  -e RAILWAY_VOLUME_NAME="$volume" -e RAILWAY_VOLUME_MOUNT_PATH=/config \
  --mount type=volume,source="$volume",target=/config "$image" clear-update-hook
```

The helper starts no server. It validates the saved primary and complete candidate with the pinned native loader in separate private views, without using a backup as fallback. It removes only the two top-level hook members and preserves other JSON values, owner and mode. Invalid JSON, ambiguous/aliased names or an unsafe live `settings.json.bak` stop recovery without rewriting either file. If the live fallback is unsafe, retain it unchanged **outside** the live fallback path after verifying the full backup, then rerun the helper; do not delete recovery material or edit an invalid primary into apparent readiness. If the helper reports uncertain durability, keep the writer stopped and verify or restore the volume before attempting a start.

Bootstrap, backup and recovery use the mount-directory lock, then the stable-file lock when present and readable. The stable lock remains root-owned and non-writable by the application UID, under the sticky mount root. These advisory locks do not exclude out-of-band writers. Forced same-volume replacement is possible only when the old wrapper proved its supervised writer tree was gone and no out-of-band writer was allowed to run. If the wrapper reports `previous writer teardown not verified`, do not delete, truncate or replace the lock to retry. Keep the affected volume offline and follow [restore from a retained clean archive](#local-restore-from-a-retained-clean-archive) or the separate Railway restore procedure.

After success, start privately, authenticate and confirm the update-hook host and token indicators are absent, other settings still work, and both `MAGPIE_UPDATE_HOOK` and `MAGPIE_UPDATE_HOOK_TOKEN` are unset. Treat restoring a pre-recovery archive as a new import and repeat the checks. Only then consider exposure.

### Local stopped-volume archive

**Before stopping the writer**, disable automatic restarts, redeploys, schedulers and anything else that can start a writer. Stop all other containers or host jobs with write access to this volume, including native CLI/maintenance and older images. Block manual starts and keep these controls in effect until the archive comparison completes. Do not proceed if you cannot guarantee that freeze. A read-only helper mount and `tar --compare` do not make a live backup consistent. The helper also holds both writer locks through the comparison and refuses an unclean fence or a competing lock holder.

Use the local `$image`, `$name` and `$volume` above. The block stops the actual writer, requires exit zero and verifies its mount. It creates a private directory outside the volume. Protect/encrypt the verified archive and its checksum off-platform; retain the intended external web key separately.

```sh
(
  set -eu
  stop_failed() { printf '%s\n' 'Writer did not stop cleanly.' >&2; exit 1; }
  writer_state() { docker inspect --format '{{.State.Status}} {{.State.ExitCode}}' "$name"; }
  state=$(writer_state)
  case "$state" in
    'running '*) docker stop --time 30 "$name" >/dev/null || stop_failed ;;
    'exited 0') ;;
    *) stop_failed ;;
  esac
  test "$(writer_state)" = 'exited 0' || stop_failed
  mounted=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/config"}}{{.Name}}{{end}}{{end}}' "$name")
  test "$mounted" = "$volume" || { printf '%s\n' 'Writer volume did not match.' >&2; exit 1; }
  docker volume inspect "$volume" >/dev/null
  backup_dir=$(mktemp -d)
  trap 'rm -f "$backup_dir/config.tar.part" "$backup_dir/config.tar.sha256.part"' EXIT
  trap 'exit 1' HUP INT TERM
  docker run --rm --network none --memory 768m --memory-swap 768m \
    --user 0:0 --entrypoint /bin/sh \
    --mount type=volume,source="$volume",target=/config,volume-nocopy,readonly \
    --mount type=bind,source="$backup_dir",target=/backup \
    "$image" -ec '
      umask 077
      exec 3</config
      flock -xn 3 || { echo "Volume lock unavailable." >&2; exit 1; }
      lock=/config/.railway-magpie.lock
      test ! -L "$lock"
      test -f "$lock"
      exec 4<"$lock"
      flock -xn 4 || { echo "Volume lock unavailable." >&2; exit 1; }
      test "$(stat -c "%u:%g %a %h %s" "$lock")" = "0:65532 640 1 1"
      test "$(cat "$lock")" = 0 || { echo "Writer fence is not clean." >&2; exit 1; }
      sockets=$(find /config -type s -print)
      test -z "$sockets" || { echo "Volume contains Unix sockets that tar cannot preserve." >&2; exit 1; }
      tar --numeric-owner -cpf /backup/config.tar.part -C /config . || { echo "Archive creation failed." >&2; exit 1; }
      tar --numeric-owner -df /backup/config.tar.part -C /config || { echo "Archive comparison failed." >&2; exit 1; }
      cd /backup
      checksum=$(sha256sum config.tar.part)
      printf "%s  config.tar\n" "${checksum%% *}" >config.tar.sha256.part
      mv config.tar.sha256.part config.tar.sha256
      mv config.tar.part config.tar'
  printf 'Verified archive: %s/config.tar\n' "$backup_dir"
)
```

Only a successful block and `Verified archive` line establish a recovery point. Retain `config.tar` and `config.tar.sha256` together. A `.part` file is never a backup.

### Local restore from a retained clean archive

Use **only** a trusted, previously verified clean archive and its retained checksum. Set `$backup_dir` to the absolute path of the private directory holding both files and `$image` to the matching reviewed derivative. No crashed container or source volume is used or mounted; leave the affected volume untouched. The block asks Docker to allocate a new volume name, checks that the target starts empty, and verifies bytes, metadata and the clean fence offline.

```sh
(
  set -eu
  test -n "$backup_dir"
  test -f "$backup_dir/config.tar" && test -f "$backup_dir/config.tar.sha256" || exit 1
  restored=$(docker volume create)
  test -n "$restored"
  complete=
  trap 'if [ -z "$complete" ]; then
    docker volume rm "$restored" >/dev/null || :
    printf "%s\n" "Restore failed; do not start or recover the target." >&2
  fi' EXIT
  trap 'exit 1' HUP INT TERM
  docker run --rm --network none --memory 768m --memory-swap 768m \
    --user 0:0 --entrypoint /bin/sh \
    --mount type=volume,source="$restored",target=/config,volume-nocopy \
    --mount type=bind,source="$backup_dir",target=/backup,readonly \
    "$image" -ec '
      entries=$(find /config -mindepth 1 -print -quit)
      test -z "$entries"
      cd /backup
      actual=$(sha256sum config.tar)
      expected=$(cat config.tar.sha256)
      test "$actual" = "$expected" || { echo "Archive checksum mismatch." >&2; exit 1; }
      tar --numeric-owner -xpf /backup/config.tar -C /config || { echo "Archive extraction failed." >&2; exit 1; }
      tar --numeric-owner -df /backup/config.tar -C /config || { echo "Restore comparison failed." >&2; exit 1; }
      lock=/config/.railway-magpie.lock
      test ! -L "$lock"
      test -f "$lock"
      test "$(stat -c "%u:%g %a %h %s" "$lock")" = "0:65532 640 1 1"
      test "$(cat "$lock")" = 0 || { echo "Restored writer fence is not clean." >&2; exit 1; }'
  complete=yes
  printf 'Verified restore volume: %s\n' "$restored"
)
```

A failed restore target is never eligible for recovery, even if cleanup failed. On success, set `volume` to the printed **new** volume and run [offline update-hook recovery](#offline-update-hook-recovery) there. Require the retained intended web key before starting a distinct private container. Complete the private policy, login, settings and real provider/gateway checks before re-exposing it. Copying HOME does not prove native credential usability. Never start multiple writers on the same volume.

## Railway backups, redeploy and rollback

1. **Native snapshots/restore require Pro or verified equivalent entitlement.** Railway support notes [Hobby is ineligible](https://station.railway.com/questions/volume-back-ups-and-cold-starts-adf65411) and [Free has no offline native path](https://station.railway.com/questions/safe-manual-backup-of-persistent-volume-6a58df7b). Entitled owners: open **Backups**, explicitly enable both **Daily and Weekly**, verify both schedules and inspect a completed backup. Retention is 6/27 days respectively. Check the manual backup limit (50% of volume capacity), sufficient backup/restore capacity, incremental charged storage and plan cost. Rehearse restore periodically with owner authorization. Composer does not enable schedules. These are storage snapshots, not automatically application-consistent or off-project recovery. See [Railway backup limits and semantics](https://docs.railway.com/volumes/backups).
2. **Before upgrade/risky configuration changes**, record deployment ID, wrapper commit/image pin, volume ID and current secret version (not its value). Require a completed, verified pre-change recovery point, a validated preserving restore and sufficient capacity. With native entitlement, stop the sole writer gracefully and verify it stopped; snapshot the full volume while it stays stopped and verify completion and the selected recovery point. Without entitlement, completion, validated recovery or capacity, **stop the risky change** unless a separate preserving backup already meets these requirements.
3. [Railway CLI file download](https://docs.railway.com/cli/volume#options-for-files-download) requires an active running deployment of the attached service, not just a READY volume. Native snapshots [cannot be downloaded](https://station.railway.com/questions/volume-file-download-times-out-during-sf-39747701). No portable quiesced Railway export is established here for any plan: it would require a reachable deployment, demonstrably quiesced writes, all `/config` with modes/numeric ownership/links, the independent web key and a proven usable restore. Live file download does not meet that bar. The tested local tar recipe is not a Railway substitute.
4. Upgrade by **new deployment** of the reviewed wrapper revision/pin with the same volume and current key; record old/new deployment IDs. Check readiness, administrator login, saved settings and provider/gateway access. Expect downtime for the singleton volume; Restart is neither an upgrade nor replacement evidence. Railway HTTP streams have a 15-minute maximum and 5-minute inactivity limit; WebSockets differ. See [network limits](https://docs.railway.com/networking/public-networking/specs-and-limits).
5. **Rotate the web key** by privately generating/retaining a new secret, staging the variable and deploying against the same volume. Verify new login, old key/cookie rejection and independent gateway access. If compromised, remove exposure/stop the old deployment before the rotation window and re-expose only after checks. `Rollback` restores custom variables; `Redeploy` reuses the selected deployment's build/deploy configuration. Prefer a new deployment of prior reviewed source/image with current variables, not a pre-rotation deployment snapshot. See [deployment actions](https://docs.railway.com/deployments/deployment-actions).
6. Roll back the runtime only if state formats are compatible. Otherwise stop the failed writer and restore the pre-upgrade backup into a new volume, with the matching old image and the **intended current** administrator key. Entitled native **Backups → Restore** requires a verified completed recovery point, a validated restore procedure and sufficient capacity. It stages a new mounted volume **on the original service in the same project/environment**. Applying the staged swap with **Deploy** starts Magpie; it is not an offline editor, export, or separate inspection deployment. Follow the [offline import/restore gate](#persistence-and-private-recovery) before applying it. If offline recovery is unavailable and the target cannot be independently verified hook-free, leave the swap staged and do not deploy. Keep the old unmounted volume until verification. See [restore mechanics](https://docs.railway.com/volumes/backups#how-to-restore-a-backup). Without the native prerequisites, use only a separately validated preserving recovery path. Never wipe a volume to recover: wiping deletes its backups.
7. Leave all public ingress removed for the first verified private start of the restored volume. Validate readiness, new login, old-key rejection where rotated, saved settings and usable provider/gateway state. Only an isolated recovery may prove continuity with a retired old key. Reapply provider/gateway revocations and rotations and complete the private policy review before restoring public ingress and the intended deployment/restart settings. Retain the prior verified pin and matching instructions, never an insecure raw-image fallback.
