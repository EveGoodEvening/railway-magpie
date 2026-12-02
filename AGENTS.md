# AGENTS.md

## Lessons

- Magpie's published container tag omits the source tag's `v`. Pin the runnable OCI index, not a moving tag or an architecture-specific manifest.
- Magpie's Web root is auth-protected; browser `Accept: text/html` selects the native 401 form. The configured web key still appears in the upstream startup banner. Behind TLS termination the native cookie needs `Secure` at the proxy.
- Loopback binding does not grant remote gateway access: enable native sharing deliberately and use a separate gateway key. Readiness probes use both loopback endpoints and identify the supervised process by PID.
- Native `provider add` permits a missing key only for recognized local addresses/presets. A Docker DNS alias ending in `.local` allows adding the fixture first and then loading its credential via native `provider keys ID add -` on stdin.
- Pinned native settings CLI excludes `updateHook` and `updateHookToken`; generic writes carry them forward. Offline import recovery must neutralize both decoded fields and reject a hook-bearing live `.bak` before any application start.
- Docker's explicit `--user 65532:65532` can repeat 65532 as a supplementary group. It provides no additional access to the already-unprivileged offline helper; the privileged bootstrap and healthcheck still drop all supplementary groups.
- Persist all `/config` and retain the external web key separately. Docker's inherited anonymous volume is not proof of Railway attachment.
- Railway Rollback restores variables and Redeploy can reuse old deployment configuration; use current variables with the reviewed source when rolling back after key rotation.
- Linux PID 1 can close its lock descriptors before PID namespace teardown kills separate-session descendants. Its `ECHILD` covers the supervised/adopted wait tree, not foreground `docker exec` or other out-of-band writers. Exclude out-of-band writers; neither a successful signal nor available `flock` proves quiescence.
- The pinned native updater accepts a synthetic release via `MAGPIE_UPDATE_FEED`, including an unsigned test feed. For hook acceptance use a disposable control and a loopback-only network namespace, then repeat the same native update action after offline recovery.
- In a fresh pinned image, `python3` can launch `uv` rather than an immediately available interpreter. Use base shell/coreutils for network-disabled test setup.
- With the static Go wrapper, use process-wide credential syscalls in one PID 1 image; re-exec discards the stop latch and deadline. Same-UID peers may not read the non-dumpable wrapper's `/proc/1/exe` or `/proc/1/fd`; check its command and verify the locks by contention.
- Put a shared stderr FIFO for Docker signal tests in a nonsticky subdirectory. Linux `protected_fifos` can reject shell redirection in sticky `/tmp` after the FIFO is chowned to the runtime UID.
- `tests/contract` executes the literal first-boot, offline CLI, archive and restore blocks in `docs/local.md`. Update `runbookSnippet` and its heading constants when moving those blocks.
