# Import and recover Magpie state

## What to preserve

Keep **all of `/config`**, with numeric ownership, modes and links intact. It contains Magpie settings and provider/gateway state under `/config/magpie`, agent/project/session files in `/config/home`, and XDG cache, data and state. Relocate anything configured outside the volume (including overridden `CODEX_HOME`, `CLAUDE_CONFIG_DIR` and external project paths) or use a separate durable mount. External client transcripts are not copied here.

Retain the administrator web key separately for login and cookie continuity. Bootstrap locks the mount before preparing fixed directories; it does not recursively change ownership. Resolve imported ownership offline after backup. Unreadable or invalid core stores block startup. The supervisor does not repair them or recover from `.bak`; restore a validated backup or use native repair only on an isolated offline copy.

## Before first start

1. Disable automatic deployments, restarts and other processes that could start a writer. Stop the old writer, verify it exited, and exclude all other writers. On Railway, remove HTTP domains and TCP proxies, and keep untrusted clients off the private network.
2. Verify a preserving full-volume backup and retain the intended web key separately. For a cleanly stopped Docker instance, use the [local archive procedure](local.md#back-up-a-stopped-volume).
3. [Clear saved update hooks offline](#clear-saved-update-hooks-offline), or independently verify that both the primary settings and any live fallback are hook-free. **Do not connect Railway source, apply a staged volume swap, or start Magpie** on the import or restore until this passes. A private deployment still has outbound network access. Railway CLI file access is not an offline editor. If preserving offline recovery is unavailable and hook-free state cannot be verified, **leave the service stopped and unexposed**.
4. Start with no public ingress. [Check readiness and login privately](#check-a-private-deployment), then [review the restored access policy](#before-restoring-public-access).

## Clear saved update hooks offline

Saved `updateHook` takes precedence over environment. The pinned `magpie settings set/list` commands cannot manage or verify the hook fields. Use the reviewed derivative image as a network-disabled helper, not a private Magpie deployment. Set `$image` to that derivative and `$volume` to the existing, inspected import or restore volume:

```sh
docker run --rm --network none --memory 768m --memory-swap 768m \
  --user 65532:65532 \
  -e RAILWAY_VOLUME_NAME="$volume" -e RAILWAY_VOLUME_MOUNT_PATH=/config \
  --mount type=volume,source="$volume",target=/config "$image" clear-update-hook
```

The helper starts no server. It validates `settings.json` and the complete candidate with the pinned native loader in separate private views, without using a backup as fallback. It removes only the top-level `updateHook` and `updateHookToken` fields, preserving other JSON values, owner and mode.

- Invalid JSON, ambiguous or aliased field names, or an unsafe live `settings.json.bak` stop recovery without rewriting either file. After verifying the full backup, retain an unsafe fallback unchanged **outside** the live fallback path and rerun. Do not delete recovery material or edit an invalid primary into apparent readiness.
- If durability is uncertain, keep the writer stopped and verify or restore the volume before attempting to start. Treat a pre-recovery archive as a new import and repeat the offline gate.
- If the wrapper reports `previous writer teardown not verified`, do not delete, truncate or replace the lock. Keep the affected volume offline. Restore a [retained clean local archive](local.md#restore-a-clean-archive) or follow [Railway restore](railway-operations.md#roll-back-or-restore).

Bootstrap, backup and recovery lock the mount directory first, then the stable lock file when present and readable. The stable lock is root-owned and non-writable by the application UID, under the sticky mount root. Advisory locks do not exclude out-of-band writers. Forced replacement on the same volume is possible only when the old supervisor proved its writer tree was gone and no out-of-band writer was allowed to run.

## Check a private deployment

For Railway, register an SSH key and copy the **Service Instance ID**, not the Service ID. [Forward the container port](https://docs.railway.com/cli/ssh#forward-a-port-with-ssh--l):

```sh
ssh -N -L 127.0.0.1:18080:127.0.0.1:8080 INSTANCE_ID@ssh.railway.com
```

Check `/healthz` through the tunnel. To test web login, use a trusted loopback TLS terminator in front of it so the browser sends the Secure cookie. This works without a domain and is for validation of an already running deployment, not editing a stopped volume. For Docker, use the same TLS approach on the published loopback port.

## Before restoring public access

Green readiness is not an access policy check. Review privately:

- **Administrator and saved state:** log in with the intended web key; if rotated, verify the old key and cookie are rejected. Only isolated recovery may prove continuity with a retired key. Confirm settings and actual provider/gateway access; copying HOME does not prove credentials work. Reapply provider/gateway revocations and rotations.
- **Join policy:** leave **Join with a password** off unless explicitly intended. Inspect through native admin controls and check `/config/magpie/join.json` privately. With no public domain, disable in Settings or use authenticated `POST /api/settings/join` with `{"password":""}`. Review and revoke already-issued keys separately. Native public pages and CORS preflights are not administrative access; some routes use native password, token or proof authorization.
- **Client certificates:** leave **Require a client certificate** off for Railway's HTTP backhaul. Readiness does not detect this opt-in. If needed, stop the writer, [run `magpie_offline mtls off`](local.md#run-the-native-cli-offline) and repeat private authenticated proxy checks. Do not enable upstream proxy trust; Magpie sees the wrapper's peer, not the original client IP.
- **Update hooks:** check that the host and token indicators are absent and both `MAGPIE_UPDATE_HOOK` and `MAGPIE_UPDATE_HOOK_TOKEN` are unset. Upgrades replace the image; they do not use native hooks.

Only then restore public ingress and the intended deployment and restart settings.
