# Railway Magpie plan draft

## Authority and status

Planning only. Sources: [goal ledger](../railway-magpie.md), [upstream evidence](magpie-upstream.md), and [Railway evidence](railway-platform.md), as read on 2026-12-02. No implementation, image verification, tests, deployment, or real credentials were used for this draft. Proposed gates below are not reported results.

**Firm** means an evidenced contract or a requirement to satisfy, not a passed acceptance test. **Tentative** means a selected candidate with stated assumptions. **Unknown-until** identifies the evidence needed before choosing an implementation or declaring completion. Runtime, persistence/access security, and gates have separate status sections.

S1's image/route spike and both P1 provisioning proposals are pending. This draft does not choose their answers in advance. It preserves D2 (current Railway provisioning, no fictitious template URL) and D3 (prefer the verified upstream image and preserve its runtime). The parent must reconcile their results and record decisions in the ledger before implementation. This file does not replace that ledger.

## Numbered acceptance criteria

The three original ACs remain unchanged:

1. A Railway-compatible repository template builds and runs a pinned upstream [Magpie](https://github.com/yetone/magpie) revision using the [T3 template](https://github.com/tpkowastaken/railway-t3-code) as a reference.
2. Magpie login credentials/auth and durable config survive replacing the container with its original volume reattached; verify actual upstream state paths, permissions and first-boot behavior rather than relying on a path name alone.
3. Document Railway deployment, required variables/settings, volume attachment, first login, and backup/redeploy expectations. The deployment does not expose a credential-setup or application surface without the intended access control.

The following are numbered, testable expansions, not replacements or reduced scope:

### AC1 — Runtime and template

1.1. Record the chosen upstream source commit, release tag, registry manifest digest, target platform and revision/provenance evidence. Candidate source is `be55c45425c4df7fab3433df6d515a2192be86c6` (`v0.1.5359`); its matching image is unverified until S1. Neither a tag nor a digest alone proves the image contains that commit. If using a multi-platform index, record the selected platform manifest as well. Any wrapper base, proxy/init addition and source-built alternative must have a reproducible pin/update policy; distinguish image reproducibility from tools downloaded later at runtime.

1.2. Start the administrative web service, not the image's gateway-only default `serve`. Expose one public listener on the actual injected `PORT`; its public target and Railway healthcheck use that port. Preserve upstream's supported Debian/Node/uv and optional tool environment rather than substituting a bare binary runtime. The gateway and web backend must not be independently network-accessible around the ingress policy.

1.3. Provide a **production-readiness route**, with its actual implementation established by S1/design evidence. It must return 2xx without interactive login only when the required application listeners and initialization are ready, accept Railway's healthcheck host, and reveal no credentials/configuration. It must fail when the application is unavailable. A static proxy 200, login page, TCP accept, Docker-only `HEALTHCHECK`, or successful real-provider request is not the readiness contract.

1.4. Preserve administrative HTTP/API traffic and gateway authentication, streaming and supported WebSocket routes through the chosen ingress. Correct external HTTPS URLs, bounded startup, SIGTERM handling, child reaping, startup failure and runtime child failure are part of the runtime contract. No startup package installation, repeated full-volume ownership scan, or real-provider call may be necessary for a normal redeploy.

### AC2 — Persistence and access continuity

2.1. Attach the entire `/config` tree at runtime. Prove writes using the eventual application identity, initially upstream uid/gid `65532:65532`, on an empty root-owned mount and on a reused populated mount. Irreparable permission/read-only failures must be visible and prevent successful readiness; never silently fall back to ephemeral storage or run the application as root to make the check pass.

2.2. Keep a strong, valid `MAGPIE_WEB_KEY` in stable external platform secret storage, separate from the volume and image. Missing/invalid key must fail closed before public application exposure. With the same key and original volume after actual container deletion/recreation, the existing administrator cookie and a new legitimate login must still work. A changed key must invalidate the old cookie.

2.3. Through supported Magpie interfaces, create distinctive settings, a synthetic provider credential/configuration and an independently enabled gateway key. Demonstrate a successful request to a deterministic local fake provider before deletion; after recreation demonstrate the same settings, provider credential usability and gateway-key acceptance, without re-entering/reseeding them. Also verify content of representative container-local HOME/project/native-session files and relevant XDG state. File presence or an echoed configuration value alone does not establish credential usability.

2.4. Preserve usage and gateway-session projection for a synthetic request carrying session identity across recreation; a request without session identity must not fabricate a conversation. Do not equate gateway projections with remote clients' native transcripts. Document all configured state paths outside `/config` as requiring another durable mount or relocation; remote clients' files are not copied to the server.

2.5. Pass fresh-volume and changed-key negative controls, non-root write/permission cases, graceful shutdown, and an isolated restore of an application-consistent backup. A restart-only test cannot satisfy AC2. Railway volume ownership, locking and replacement behavior still require the external workspace gate.

### AC3 — Security, instructions and real Railway validation

3.1. Before exposing the service, provision the stable administrator secret, full volume, chosen startup identity/ownership strategy, public HTTPS URL, port/readiness settings and single-writer deployment policy. Document first login as shared-key authentication, not first-user registration. Operator-created gateway keys are distinct from the web key; no bundled provider accounts, credentials or user data.

3.2. Deny unauthenticated/incorrectly authenticated administrative operations and gateway requests through the real ingress. Keep any public login/status surface inert and nonsensitive. A web cookie must not substitute for a gateway key. Prove Secure, HttpOnly and SameSite behavior on the actual sign-in response behind HTTP backhaul/TLS termination, clean post-login redirects, and no secret-bearing logs. HTTPS alone or cookie presence at the proxy is not authentication.

3.3. Document supported current Railway setup, required variables and their source, volume mount and permissions, external URL/target-port configuration, healthcheck, first login, gateway-key creation, provider onboarding/callback handling, backups, restore, upgrades, redeploy downtime, key rotation and rollback. State Railway's streaming limits and the limits of local/native-session persistence. Do not ship deprecated new-service `railway.json`/`railway.toml`, pretend unapplied project IaC provisions a service, or publish an invented Deploy button URL.

3.4. Obtain an authorized Railway workspace and validate the chosen provisioning flow on a scratch deployment without undocumented manual fixes: actual runtime uid/mount writes, HTTPS ingress/auth/cookie behavior, readiness activation, persistent state after replacement, and intended single-volume deployment behavior. If distributing a deployable Railway template, create/verify its real template URL before adding a button. Public marketplace publication is not newly required by this draft.

**AC3.4 is externally blocked, not removed or satisfied by Docker.** No authorized workspace/billing context and permission to perform the external deployment have been established for this task; this delegation explicitly forbids deployment. Unblock with owner-authorized Railway workspace access and explicit permission for scratch provisioning/verification (and any template publication intended by the parent). Repository preparation and local proofs remain actionable. The final ledger must retain the unmet Railway validation requirement and its blocker; it must not describe a locally tested image as a verified Railway template.

## Runtime design

### Firm — contracts and constraints

- The upstream image defaults to gateway-only operation; `magpie web --addr … --no-open` is the candidate supported web command. The web port also serves gateway client routes under remote-client authentication rules. Never route public traffic directly to the gateway's loopback listener: its local-client treatment can bypass gateway-key enforcement.
- Railway uses one configured HTTP path on `PORT`, with host `healthcheck.railway.app`, for deployment activation. It is not continuous monitoring. A volume-attached rollout can have downtime; do not promise overlapping instances or zero-downtime replacement.
- Native cookies are only Secure when Magpie sees backend TLS. Railway HTTPS plus plaintext backhaul does not solve this. The design must either repair the cookie at a trusted boundary, arrange verified end-to-end TLS, or make a minimal source correction; tests select the working mechanism.
- Upstream image/runtime preservation is preferable to reproducing its large optional runtime. No claimed image-source mapping until S1 establishes it. Retain the proven source/digest relationship and any derivative-image provenance in the repository's normal dependency/update record.

### Tentative — approach comparison and selection

| Approach | Startup/runtime burden | Upstream contract and maintenance risk | Decision |
| --- | --- | --- | --- |
| Small purpose-built proxy, preferably standard-library based | Small extra binary, build toolchain and second long-lived process; still needs privilege/bootstrap and supervision | Can centralize fixed readiness, cookie flags and safe logging, but owns HTTP forwarding, upgrades, streaming, header trust, cancellation and response handling. Must not implement a second Magpie authentication model | Not first choice. Lower package count does not establish lower security/maintenance cost; require a concrete gap nginx cannot meet before accepting this code surface |
| Ubiquitous nginx over the pinned upstream web image | Additional pinned package/runtime and second process; small generated configuration; no Magpie rebuild. Needs child supervision and non-root runtime | Familiar streaming/WebSocket and cookie-flag support, reference precedent. Does not itself fix application secret logs or invent application readiness | Preferred candidate under the assumptions below |
| Minimal patch against pinned upstream source | Builds the upstream application and records derivative provenance; runtime can remain one application process behind Railway, plus any required init/bootstrap | Small changes can correct cookie/log/readiness behavior at the owning layer, but fork pinned source and must be reviewed/reapplied on upgrades. Retain all original runtime dependencies | Preferred fallback if the prebuilt route cannot safely meet readiness or log/cookie requirements; not a silent switch to an unpinned rebuild |

**Tentative choice:** verified upstream image plus nginx, without a new login layer or custom health daemon. The nginx public listener owns `PORT`; the application web and gateway listeners bind to internal-only addresses. Application authorization remains Magpie's responsibility. A small startup supervisor performs bounded volume initialization, drops privilege, starts the two processes, forwards termination and exits if either essential child fails. Exact process/init implementation is not selected before S1 and the runtime inventory.

Assumptions that must pass before this choice becomes firm:

1. S1 finds an available immutable image whose contents/provenance match the candidate revision and target architecture.
2. A real, status-only application readiness route can be exposed by an exact proxy location without opening general gateway-local access or adding an independent health daemon. A candidate public name is `/healthcheck`; this is a proposed adapter path, **not an assertion that upstream implements it**. The backing route and behavior remain unknown.
3. Existing upstream controls avoid secret emission, or an evidence-based narrow mitigation can do so without hiding all diagnostics. Supplying a fixed key is not proof that startup logs stop printing a secret-bearing URL.
4. A pinned nginx version can apply Secure to the actual Magpie session cookie, preserve the other flags and support the observed upgrade/streaming routes. No trust in arbitrary client-supplied forwarding headers is needed to do this.
5. The proxy does not require broader auth exceptions, duplicate credentials, runtime installations or a per-probe subprocess. Probe work should be bounded; do necessary writable-directory checks once during initialization rather than perform recursive scans or provider calls on health requests.

If these assumptions fail, record a replan before implementation: prefer the smallest pinned-source patch for readiness/cookie/log correctness at its source over nginx plus another bespoke daemon. A custom proxy remains an evaluated alternative, not a predetermined fallback. End-to-end backend TLS is possible in principle but is not selected without a supported certificate/trust and renewal contract; it must not become an unexplained startup dependency.

### Unknown-until — runtime evidence

| Unknown | Trigger and owner | Required resolution |
| --- | --- | --- |
| Published manifest, platform and source correspondence | S1 image report; pending | Record registry/index/platform digests as applicable and provenance or independently checked revision evidence. A tag or unchecked OCI label is not sufficient. If the matching artifact cannot be verified, explicitly choose pinned source or block the candidate |
| Actual administrative, login, gateway, readiness, streaming and WebSocket route inventory | S1 route/source report; pending | Bind the test matrix to real routes, methods, responses and cookie name; distinguish safe login/status responses from protected state and operations |
| Native readiness semantics and failure modes | S1, then focused implementation gate | Prove backend/config initialization and failed-backend behavior, not just proxy liveness. If native health covers only the gateway, establish web readiness too |
| Startup URL logging, proxy redirects/host handling and log controls | S1, then HTTP-backhaul ingress checks | Identify each sink, including application stdout/stderr and nginx access/error logs; choose a mechanism that retains diagnostics without publishing secrets |
| Supervisor, grace time and backend bind support | Pinned runtime inventory and local signal tests; Railway grace setting later | Keep one public listener, reap/stop children, preserve exit status and data, and fit observed graceful shutdown within the documented configured platform allowance |

## Persistence and access-security design

### Firm — durable boundary and trust boundary

Persist **all of `/config`**, not just `/config/magpie`:

| State root | Why included |
| --- | --- |
| `/config/magpie` through `XDG_CONFIG_HOME=/config` | Provider/account credentials, gateway keys, settings, plugins, library/backups, usage and runtime downloads |
| `/config/home` through `HOME` | Container-local native agent sign-ins/configuration, projects and sessions |
| `/config/cache`, `/config/data`, `/config/state` | Upstream XDG cache/data/state and tool state; some is reconstructible, but excluding parts silently changes the supported persistence/runtime boundary |

Configured `CODEX_HOME`, `CLAUDE_CONFIG_DIR`, project directories and other overrides can escape this boundary. Document and validate configured paths rather than promising that `/config` captures arbitrary external state. Executable tool downloads and file locks must work on the mount; do not remove executable permission while tightening credentials.

`MAGPIE_WEB_KEY` is a separate durable dependency: upstream does not store it in the volume and generates a new one when absent. Restoring the volume without the original key restores stored state, not the administrator session identity. Store the key in Railway secrets and an independently protected recovery location; never in an image, source file, build argument, test artifact or committed example. It must be at least 16 characters using upstream's permitted alphabet; use high entropy, not a human password. Key rotation deliberately invalidates existing cookies because their value is the key.

Backups, provider credentials, gateway keys, native agent tokens and the volume are sensitive. Use least-privilege storage/access and restrictive managed-directory permissions. A volume is not a backup. Off-platform application-consistent recovery must capture the full tree and retain the external key separately. Restore testing uses a separate volume; never wipe the original to test recovery. Railway restores are constrained to the same project/environment and need redeployment; wiping a volume also deletes its Railway backups.

Single-writer is the baseline. Do not infer concurrent-writer safety from upstream's locking support or from a successful local Docker test. Any multi-instance alternative requires a separate filesystem/platform concurrency decision.

### Tentative — initialization and ingress policy

- Follow Railway's documented root-mounted-volume behavior with a short root bootstrap, likely using `RAILWAY_RUN_UID=0`, then run Magpie as uid/gid 65532 and the proxy without root privilege. Confirm the effective identity on Railway. Only create/fix required managed directories when necessary; no unconditional recursive chown of user projects/downloads. Probe actual application-identity writes and directory traversal; root's successful write proves nothing about the child.
- Recoverable fresh mount ownership is initialized successfully. Existing irreparably unreadable/unwritable state, read-only mounts or failed initialization must stop startup with useful, nonsecret diagnostics; do not claim readiness, chmod the whole tree world-writable, or discard the state.
- The provisioning proposal must supply a valid stable secret before public enablement. `${{secret()}}` is the platform candidate, but its output/alphabet and evaluation/persistence semantics must be checked against upstream validation. If incompatible, select a documented supported generation path or operator-provided random hex secret; never invent template syntax or regenerate on each startup.
- Set `MAGPIE_PUBLIC_URL` to the canonical external HTTPS base URL. Determine the supported Railway-generated-domain reference with P1; do not interpolate a guessed variable or accept arbitrary incoming Host as the login/redirect authority. Missing or invalid production settings must have an explicit fail-closed behavior, not a generated public setup link in logs.
- Ingress forwards to the **web** listener, not gateway loopback. Keep `MAGPIE_TRUST_PROXY` unset. Preserve required authorization headers and upgrade/streaming behavior; normalize/replace untrusted `Forwarded` and `X-Forwarded-*` values according to the proven Railway boundary. Never derive authorization from spoofable forwarded IPs or blindly append a client's chain. If client-IP restrictions are desired, implement them only at a boundary with proven peer information; upstream's peer-based allowlist sees the proxy, not necessarily the end client.
- Mark the real session cookie Secure on every relevant Set-Cookie response and preserve HttpOnly, SameSite and path semantics. Accept that signing in starts with a secret-bearing `?k=` exchange under upstream's contract; use a trusted HTTPS link privately and verify its redirect removes the key. Test that subsequent requests do not forward it in a Referer; apply an appropriate Referrer-Policy if needed. Avoid logging query strings, Authorization, Cookie/Set-Cookie and OAuth callback URLs. This includes error/debug logs, not just an nginx access format. Do not promise to erase browser history or platform logs that have not been inspected.
- Native OAuth callbacks may target the user's localhost; document the upstream callback-paste flow without exposing the full callback URL in tickets, logs or examples. The template supplies no real vendor credentials and must be usable for first login/configuration without contacting a vendor.

### Unknown-until — state and security evidence

| Unknown | Trigger | Required resolution |
| --- | --- | --- |
| Supported settings/provider/gateway-key APIs or CLI and credential storage details | S1/source route inventory | Use those interfaces for fixtures and round trips. Do not seed guessed JSON formats or claim native-vendor refresh/OAuth success from synthetic file copies |
| Effective directory modes, ownership and migration behavior of a reused mount | Local root-owned/populated/read-only volume matrix | Confirm writes as the final uid, preserve private credentials and executable tools, and reject failures rather than masking them |
| End-to-end cookie, URL, logs and header behavior | Actual wrapper over plaintext backend behind a representative TLS terminator | Record observed flags, redirects, absent secrets and denial/acceptance results for the same real routes. Direct-backend success alone is insufficient |
| Railway volume permissions, filesystem locks, domain/header chain and process shutdown | Authorized Railway scratch deployment | Externally blocked with AC3.4. Local analogues inform design but do not close this gate |
| Composer versus project-IaC support for volume, stable secret, readiness and image/source wiring | Both P1 proposals; pending | Choose supported current provisioning with explicit apply/composer steps. Do not commit incompatible parallel setup conventions |

## Verification and release gates

### Firm — required evidence and negative controls

All gates below are future work. Use isolated synthetic secrets, temporary volumes and a deterministic local fake provider; bind host-published local ports to `127.0.0.1`. No real accounts or provider credentials. Add focused tests for the specified edge cases rather than wiring-only or source-text assertions. Always include a usable positive baseline so a dead application or deny-all proxy cannot make negative assertions appear green.

| Gate | Positive evidence | Negative/failure evidence |
| --- | --- | --- |
| G1: Pin/build/start | Verify source/image provenance and build the selected wrapper; start its actual web mode using a nondefault injected port. Preserve the required runtime tools without downloading/installing them during normal startup | Wrong/unverifiable source-image correspondence blocks selection; absent/malformed web key and invalid required production settings stop before exposure without logging their value |
| G2: Production readiness | Empty but initialized state becomes ready without provider credentials; exact configured path works with `Host: healthcheck.railway.app` on the same public port | Before initialization, with a stopped backend, or after fatal child failure it is non-2xx/unreachable. No static 200 fallback, arbitrary probe target, query-triggered authenticated request or secret-bearing body |
| G3: Auth/cookie/URL ingress | Correct key establishes the real cookie; authenticated administrative read and mutation succeed; valid separate gateway key reaches fake provider. TLS-terminated ingress yields correct Secure/HttpOnly/SameSite flags, canonical clean redirect and working upgraded/streaming routes | Missing/wrong key or cookie cannot read/mutate protected state; missing/wrong/disabled gateway keys fail even with a web cookie or spoofed forwarding/Host headers. Direct backend listeners are not reachable from an external peer. Test both successful and failing requests for query/header/cookie/callback leakage in captured logs |
| G4: Usable persistence baseline | Create distinctive setting/provider config/enabled gateway key via supported interface; complete a real gateway round trip to the fake provider, which checks the expected synthetic upstream credential and returns a deterministic response. Write distinctive HOME/project/XDG content; record usage with session identity | Wrong synthetic provider credential is rejected by the fake provider; request with no session identity does not appear as a conversation. These controls demonstrate that success is not a canned gateway response or indiscriminate session projection |
| G5: Delete/recreate | SIGTERM and wait; remove the original container without deleting its volume. Recreate a different container from the pinned image with only the same volume and external key. Without fixture re-seeding, repeat admin login/old cookie, saved setting read, gateway round trip/credential check, file-content checks and usage/session queries | Fresh empty volume with the same external web key permits administrator login but has none of the saved settings/provider/gateway state. Original volume with a different web key rejects the old cookie while the new key opens the still-preserved configuration. Do not confuse these two controls |
| G6: Writable volume and signals | Fresh root-owned mount initializes; populated writable mount reopens without destructive ownership rewrites. Actual child-uid writes, executable-file access and lock behavior work. Termination within the configured grace period leaves state readable by replacement | Irreparable ownership/read-only mount fails visibly without ephemeral fallback. SIGTERM while a deterministic request/state operation is active has a bounded outcome and no corrupt acknowledged state; child failure shuts down its sibling/container, with no orphan or falsely healthy proxy |
| G7: Restore and operational docs | Create an application-consistent local backup including the full tree, restore to a separate volume, supply the independently retained web key and repeat the usable credential/settings checks | Wrong/missing external key does not masquerade as restored login continuity; restore never overwrites the original. Document unsupported downgrade/schema cases and secret-loss recovery limits |
| G8: Real Railway/template | Chosen provisioning path creates the scratch service with required settings and volume, real HTTPS surface passes G2/G3, and replacement with the same mount/key passes the persistence subset. Verify actual uid, lock support, shutdown and rollout behavior; use only a real verified template URL | External workspace/access/authorization gate remains blocked until supplied. Record any platform-specific failure; do not change ACs to accept local-only results |

Run stream/upgrade tests on the actual supported routes established by S1, with short deterministic messages and bounded timeouts. Railway's normal HTTP maximum duration (15 minutes) and inactivity limit (5 minutes) are deployment constraints to document, not a reason to run multi-minute local tests; WebSockets have different limits. Do not advertise unlimited streaming.

Local isolation is part of evidence: no published backend ports, fresh named temporary state per scenario, fixture server independent of external vendors, explicit child cleanup, and deletion of only resources owned by the test. For cookies/browser state, do not mistake an HTTP client's cookie policy for browser proof. The actual first-login UI/redirect flow needs a gated browser check once implemented; screenshots/artifacts must not contain secret-bearing URLs.

### Tentative — test packaging and committable slices

Use one small focused contract harness around the real selected image and ingress, with a local fake provider. Exact commands and route fixtures must come from the implemented repository and S1; none exist by virtue of this draft. Static shell/config/image checks supplement but do not replace the real container and deletion tests. Keep each runnable gate short and deterministic; run final checks after the last edit rather than between incomplete edits.

**Slice 1 — private local runtime and full durability/security contract (AC1, AC2, AC3.1–3.2).** After S1 resolves the candidate, commit the immutable pin/provenance, minimal runtime/ingress/bootstrap configuration, and focused harness covering G1–G7. Preserve upstream runtime and use only synthetic fixtures. A committable checkpoint requires its affected checks green, including actual deletion/recreation, health failure, volume cases and signals. This is a locally verified runtime slice, not permission to deploy publicly or a claim that G8 passed. If nginx assumptions fail, record the source-patch replan before this slice; do not leave two live runtime approaches.

**Slice 2 — supported Railway provisioning and operator contract (AC3 and remaining platform portion of AC1/AC2).** Merge the chosen P1 proposal: either a supported composer-first specification/instructions or tested current project IaC with explicit authenticated apply instructions, plus deployment/backup/restore/rotation/upgrade guidance. Include generated-secret handling, `/config` attachment, startup identity, target port, canonical HTTPS URL, readiness and single-writer/downtime settings. Document required runtime egress for optional downloaded tools and do not claim offline operation. Run applicable focused validation and independent whole-change review. Repository artifacts can be committed while G8 is explicitly externally blocked; do not add a dummy button or mark the real Railway checks done. After authorization, the parent performs G8 and commits actual evidence/URL and any necessary reviewed corrections.

### Unknown-until — gate closure

- **S1 pending:** immutable image/provenance and route answers. Pending internal work, not an external-access excuse to stop other feasible planning/provisioning work.
- **P1 pending:** reconcile both provisioning proposals; choose one supported contract and resolve assumptions. Do not mark one firm merely because this draft uses nginx as a runtime candidate.
- **Implementation pending:** the local commands, fixtures and observed results do not yet exist. Record actual outputs/conditions, not only test names. A passing fixture mock is not proof of the real Magpie client path.
- **G8 externally blocked:** authorized Railway workspace/access, potential billing and external-change permission. Unblock as specified in AC3.4. Source repository/template publication access may also be needed for the selected flow; identify it in P1 rather than assume it exists.
- **Final parent gate pending:** ledger decisions resolved; every original/expanded AC has evidence or an explicit valid blocker; no Fix/Replan finding remains; no unknown-until item remains without resolution or recorded blocked trigger; independent whole-change REVIEW-LOOP converges. Run the repository's applicable final build/typecheck, tests and lint gates on the final tree after the last change, per the ledger, and record results. No test suite or successful result is invented here.

Resource constraint for later verification: browser/emulator launches and commands expected to exceed 2 GiB must use `~/.omp/bin/heavy-gate [-n N] [-m 6G] -- <cmd>`; finite gated bash calls use `async: true`, `timeout: 0`, no timeout wrapper. Check free memory/gate holders before fan-out, use one browser worker and close owned resources in `finally`; machine-wide browser width is at most two. Eval browser use is attach-only to an already gated CDP browser or an authorized existing relay. Heavy Docker work must constrain the daemon-side workers too; gating only a lightweight Docker client is not a memory cap on the build daemon. No heavy work is part of this draft.

## Rollback

1. **Repository slices:** revert only the owned runtime/provisioning slice when needed; preserve unrelated shared-checkout work. Do not use blanket reset/clean. Keep prior immutable image/provenance and matching setup instructions available; a rollback must not quietly restore an unprotected ingress or secret-logging configuration.
2. **Before an upgrade/deployment:** take an application-consistent full-volume backup/snapshot, retain the external web key separately, and record the old image digest/configuration. Use a single writer and plan downtime. A volume snapshot by itself does not recover the external administrator secret.
3. **Runtime rollback:** stop the failed deployment and restore the previous pinned runtime only if its compatibility with the current stored state is established. If the update migrated state incompatibly or compatibility is unknown, restore the pre-upgrade backup to another volume and attach that with the matching old runtime/key. Never run old and new processes concurrently against the same volume or destructively test a downgrade on the only copy.
4. **Validate recovery:** repeat readiness/authentication, saved settings and the synthetic provider/gateway usability checks on a recovery copy; on Railway, require the authorized workspace gate. Retain the original offline until recovery is proven. Follow platform restore constraints and never wipe a volume as a rollback shortcut.
5. **Credential exposure:** rollback does not revoke a logged URL/key. Rotate the administrator key and separately rotate affected gateway/provider credentials; old admin cookies must fail. Address logs/artifacts under the operator's retention/access policy without claiming deletion alone reverses compromise. Document browser-history/URL sharing risk and a secure key-distribution path.
