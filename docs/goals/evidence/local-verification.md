# Final local verification

Implementation: `bb0708a989`. Parent ran `GOFLAGS=-v make verify` on the final candidate using Go 1.26.8, Docker 29.9.2 and Buildx 0.38.1. Exit 0 after 457.60s. The serial BuildKit worker was capped at 1536 MiB, no swap, one build task. No Railway resources, real vendor credentials, or browser were used.

| Gate | Parent observation |
| --- | --- |
| `make lint` | Formatting, integration-tagged `go vet`, and Dockerfile check passed; no Dockerfile warnings. |
| `make build` | Go wrappers built for linux/amd64 and linux/arm64; upstream and builder OCI indexes matched the pins. Native linux/amd64 derivative `sha256:b96b726cb743720e2673b9b2d97815c9e4ed60a327c40ff96457d5efde8a740e`; fixture `sha256:ff181fdae11610783419a58117b5a8f2bde02fb7fed96132c77905b89a59e1d4`. |
| `make test` | Wrapper/runtime unit checks passed; runtime package 1.520s. |
| `make integration` | Real serial Docker contract suite passed (381.622s); `TestDerivativeContract` 165.25s, `TestLocalFirstBootRunbook` 12.68s, `TestStopDuringCredentialHandoff` 28.15s, `TestForcedTeardownWithoutProofAllowsOnlyCleanArchiveRecovery` 55.70s, `TestStopCutoffWhileContainerStartupStderrIsBlocked` 25.99s, `TestNativeUpdateHookBeforeAndAfterOfflineRecovery` 7.33s. |

- **AC1:** real amd64 startup on two ports and PID-bound readiness; immutable upstream runtime retained. Arm64 was cross-built, not executed.
- **AC2:** the original container was stopped and removed. On a replacement with its named `/config` volume and original external web key, old-cookie and fresh-login access, settings, synthetic provider/gateway credentials, and session/file state remained usable. A verified retained archive also restored independently to a different volume. Forced teardown without quiescence left the old volume fenced.
- **AC3:** documentation and local Docker tests cover fail-closed boot, authenticated TLS-backhaul simulation, Secure cookies, false or absent credentials, secret-safe wrapper logs, backup exclusion, and offline import recovery with a native updater positive control. This does not verify Railway edge behavior or native vendor OAuth.
- **AC4/E1:** not run. Requires published accessible source, authorized Railway workspace and permission for a fresh no-fix-up Composer deployment and same-volume replacement over Railway HTTPS.

Independent review converged across [runtime](review-runtime-closure.md), [deployment and accounting](review-deployment-closure.md), and [final corrections](review-three-closure.md). No discarded findings.
