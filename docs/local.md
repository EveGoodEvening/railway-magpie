# Local Docker runbook

## Build and verify

Use Linux with Docker and Buildx, and Go **1.26.8** (`go` and `gofmt` on `PATH`, `GOTOOLCHAIN=local`).

```sh
make verify
```

This runs formatting, vet and Dockerfile checks; cross-builds the wrapper for linux/amd64 and linux/arm64; builds native derivative and fixture images; then runs unit tests and serial synthetic Docker contracts. BuildKit and the test containers are memory-capped, and test ports publish only to loopback. The gate does not run arm64 containers, a browser or vendor OAuth, or use Railway credentials.

`railway-magpie:local` wraps Magpie `0.1.5359` (commit `be55c45425c4df7fab3433df6d515a2192be86c6`). The exact upstream and Go builder OCI index pins are in the [Dockerfile](../Dockerfile). Workflow/tag correspondence is not a provenance attestation. Plugin and vendor downloads remain upstream dependencies. Wrapper/Docker output omits native child diagnostics; this is not a guarantee about Railway edge or platform logs.

## Start with a fresh volume

This block allocates an empty Docker volume. For existing data, use the [offline import and restore procedure](recovery.md#before-first-start) instead. Put `MAGPIE_WEB_KEY=<provisioned key>` in a private `0600` `.env.local` file, replacing the placeholder with your own `openssl rand -hex 32` output. Retain `$image`, `$name` and `$volume` in the shell for later operations.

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

Use a trusted local TLS terminator on the printed port for login; the proxy sets Secure on the cookie even over the plain-HTTP backhaul. Do not publish backend ports 3425 or 3430. Do not use `--init`, a host/shared PID namespace, or a start override: the wrapper must be PID 1 so container teardown can remove all remaining descendants. Docker's inherited anonymous volume is not a declared volume.

## Run the native CLI offline

While Magpie is running, make administrative writes through its authenticated UI or API. Do not write to `/config` via `docker exec`, Railway SSH, another container or a host job. The supervisor waits for its own process tree; it cannot prove an independent writer has stopped.

For native maintenance such as `magpie_offline mtls off`, disable automatic starts, stop the service, verify it exited cleanly and block all other writers until the command exits. Use the reviewed image and an inspected, initialized volume. The helper holds both locks and requires a clean fence while the network-disabled command runs. Run only a synchronous maintenance command, never a server or background job.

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

Keep credential-bearing commands and output in a private terminal or `0600` file, never in deployment logs or support evidence. For saved update hooks, use the [dedicated recovery helper](recovery.md#clear-saved-update-hooks-offline) instead.

## Back up a stopped volume

**Freeze writes before stopping the service.** Disable automatic restarts, redeploys, schedulers and manual starts. Stop other containers and host jobs with write access, including native CLI/maintenance and older images. Keep these controls in effect through archive comparison; do not proceed if you cannot guarantee the freeze. A read-only helper and `tar --compare` cannot make a live backup consistent.

Use `$image`, `$name` and `$volume` from the local deployment. The block stops the writer, requires exit zero and verifies its mount. It requires a clean fence and holds both locks through comparison. It creates a private directory outside the volume.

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

Require a successful exit and `Verified archive` output. Keep `config.tar` and `config.tar.sha256` together, encrypted and stored off-platform. A `.part` file is never a backup. Retain the intended web key separately.

## Restore a clean archive

Use only a trusted, previously verified clean archive and its retained checksum. Set `$backup_dir` to the absolute path of the private directory holding both files and `$image` to the matching reviewed derivative. Leave the failed container and source volume untouched. This block allocates a new volume and verifies it starts empty, then checks the restored bytes, metadata and clean fence offline.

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

Never use a failed restore target, even if cleanup failed. On success, set `volume` to the printed **new** volume and run [offline update-hook recovery](recovery.md#clear-saved-update-hooks-offline) there. With the retained intended web key, start a distinct private container with the `docker run` options above and the restored volume; do not rerun fresh allocation. Complete the [private validation](recovery.md#before-restoring-public-access) before exposure. Never start multiple writers on the same volume.
