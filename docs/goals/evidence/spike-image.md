# Published image contract spike

2026-12-02. Throwaway Docker probe; no source build, provider credentials, browser, or external deployment. Commands ran from a private `mktemp -d` directory outside the checkout. The single container and its anonymous `/config` volume were removed; the downloaded image remains in Docker's image cache. No persistence, production proxy, or gateway-key acceptance test was performed.

## Image identity

- `docker buildx imagetools inspect ghcr.io/yetone/magpie:v0.1.5359` returned `not found`. The published tag omits `v`: `docker buildx imagetools inspect ghcr.io/yetone/magpie:0.1.5359` returned OCI index **`sha256:d1075aea0215edde4518cda4ffde86da5dc8468f97d0a1c4ec85f1554d626620`**, with `linux/amd64` manifest `sha256:2b96b0519eec4c26bc4075fa171d880907bd80f92b1f1d53be56478bb2d11b79` and `linux/arm64` manifest `sha256:37e963ca759d3e4b7d0bab81b107be350b56f4b0b5617bc61eddb9e711377cde`. Only amd64 was run.
- GitHub's `GET /repos/yetone/magpie/git/ref/tags/v0.1.5359` returned commit `be55c45425c4df7fab3433df6d515a2192be86c6`. The [tag-push Docker workflow run](https://github.com/yetone/magpie/actions/runs/46824398034) for that SHA completed successfully. Its [workflow](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/.github/workflows/docker.yml) builds both platforms and strips the leading `v` when tagging. This establishes the workflow mapping, not a separately verified provenance attestation; a version tag can be moved. Pin the index digest above.
- `docker pull ghcr.io/yetone/magpie@sha256:d1075aea0215edde4518cda4ffde86da5dc8468f97d0a1c4ec85f1554d626620` succeeded. `docker image inspect` showed linux/amd64, 544674292 bytes, `User=nonroot`, entrypoint `/magpie`, image healthcheck `CMD /magpie healthcheck`, and no OCI labels in its config. The first inspect template requested the absent `.Config.Labels` and errored; a subsequent inspect of `.Config` succeeded.

## Actual probe

The following is the invocation, with dynamically generated name and ports; the key is synthetic:

```sh
image=ghcr.io/yetone/magpie@sha256:d1075aea0215edde4518cda4ffde86da5dc8468f97d0a1c4ec85f1554d626620
docker run -d --name "$name" --memory 768m --memory-swap 768m \
  -p 127.0.0.1::3430 -p 127.0.0.1::3425 \
  -e MAGPIE_WEB_KEY=synthetic-web-key-0123456789 \
  -e MAGPIE_ADDR=0.0.0.0:3425 \
  "$image" web --addr 0.0.0.0:3430 --no-open
docker port "$name" 3430/tcp
docker port "$name" 3425/tcp
```

The host assigned ports 32789 and 32788 respectively. `docker exec "$name" sh -c 'cat /proc/net/tcp /proc/net/tcp6'` showed wildcard TCP listeners on hexadecimal `0D66` (3430) and `0D61` (3425). These were the container's listeners, not publicly published ports. The image defaults `MAGPIE_ADDR=0.0.0.0:3425`; this test explicitly set it. Do not publish the gateway merely because this isolated probe did.

Using `curl -sS -D - -o body http://127.0.0.1:$web$path`:

| Request | Observed result |
| --- | --- |
| Web `/`, `/health`, `/healthz`, `/api/health`, `/api/status`, anonymous | 401, plain-text sign-in instructions |
| Web `/v1/models`, anonymous | 401 JSON `authentication_error`, no gateway key |
| Direct gateway `/v1/models`, anonymous, via host's published port | 401 JSON `authentication_error`, no gateway key |
| Web `/?k=synthetic-web-key-0123456789` with `X-Forwarded-Proto: https` | 303 to `/`; `Set-Cookie: magpie_web_3430=…; Path=/; Max-Age=34560000; HttpOnly; SameSite=Lax; Priority=High`; **no Secure** |

The direct-gateway result is for the Docker bridge peer, not an in-container loopback client. It does not disprove the documented loopback proxy bypass. Only an HTTP forwarding header was simulated; no TLS proxy was run. The web key was present in the startup sign-in URLs in `docker logs "$name"` even when explicitly configured. Logs and sign-in URLs are credentials.

For readiness, the tested web `/` returns **401**, not a conventional 2xx health response. It demonstrates that the web auth handler answered, not full gateway readiness. Do not configure a platform requiring HTTP 2xx to use it. The image's [healthcheck implementation](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/internal/cli/healthcheck_cli.go) requests the **gateway** root `/` and requires **HTTP 200** plus `"magpie"` in the body; it uses loopback for a wildcard gateway bind. This is the upstream-supported gateway check, but its response and exit status were **not independently probed** in this run and it does not check the web listener. A platform requiring a public 2xx web-port readiness endpoint needs an independently implemented and tested adapter; do not expose the direct gateway as a shortcut.

## Security implications

[Upstream cookie code](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/internal/gui/web.go#L271-L297) derives `Secure` from `r.TLS`, not `X-Forwarded-Proto`. For TLS terminated before an HTTP backend, use a trusted reverse proxy able to rewrite this response cookie, e.g. Nginx [`proxy_cookie_flags`](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_cookie_flags) with a rule matching the actual `magpie_web_<port>` cookie and adding `secure`; test the external response, redirect and login. Alternatively use authenticated TLS from the proxy to Magpie using upstream `--tls-cert` and `--tls-key`, ensuring the backend request is actually TLS and the proxy validates its certificate. Neither fix was verified here. Strip untrusted forwarding headers at ingress, prevent direct backend access, and follow the [gateway proxy rules](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/docs/reference.md#L2815-L2847).

Cleanup: the trap ran `docker rm -f "$name"` and removed the temporary directory. Because the image declares a volume, that removal initially left its anonymous volume; `docker volume inspect` identified the single volume created at the container's start, and `docker volume rm 089fb2ee4956f1a9882c195a9a50ee1b96d80ff67849dc4a535d67e0894187dc` removed it. Future probes should use `docker rm -fv` in the trap.
