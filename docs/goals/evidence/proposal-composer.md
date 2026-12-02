# Proposal: Composer-first Magpie deployment

Research date: 2026-12-02. Design proposal, not an implemented, deployed, or published template. Read alongside the [goal](../railway-magpie.md), [platform evidence](railway-platform.md), and [upstream evidence](magpie-upstream.md). Railway claims below were checked against current official documentation; runtime requirements and acceptance tests are proposed, not passing results.

## Decision

Use **Railway Template Composer as the primary distribution path**, backed by this repository's Dockerfile and a small runtime wrapper. Supply **Deploy from GitHub with explicit dashboard settings** as the manual fallback. One service, one `/config` volume, one HTTPS ingress, one replica; no database, external auth service, or client-side Railway CLI requirement.

Do not make project-level IaC a prerequisite for this single-service consumer template. Its plan/apply and drift controls are valuable for operators, but it does not replace creating a shareable template or automatically run when Railway deploys a repository. Do not add legacy `railway.json` or `railway.toml`: new services cannot opt in and legacy support ends 2027-01-01. [IaC workflow](https://docs.railway.com/infrastructure-as-code)

**Until an actual template exists, the repository must say “manual Railway deployment; shareable template not yet created.”** Put the manual instructions first for now. After an authorized owner creates an unlisted Composer template and validates a fresh deployment, its real URL can become the primary Deploy button. Marketplace publication is a separate, optional release step, not a prerequisite for sharing that URL. Never use Railway's example template code, a guessed slug, or a button that merely opens the generic New Project page. [Create](https://docs.railway.com/templates/create), [share](https://docs.railway.com/templates/publish-and-share)

## Runtime boundary, shared by both provisioning paths

The provisioning choice does not solve Magpie's runtime integration. Use the same image entrypoint, persistence contract, and security tests in both paths; avoid a separate “manual mode” application.

- Build from the candidate upstream commit `be55c45425c4df7fab3433df6d515a2192be86c6` (`v0.1.5359` per upstream evidence). Record the source verification and pin base-image digests. Preserve upstream's supported Debian runtime and required Node/uv/tool dependencies rather than silently reducing plugin functionality. The wrapper's own deployed Git commit must also be recorded; a moving GitHub branch is not an immutable release. [Pinned Dockerfile](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/Dockerfile)
- Run Magpie's **web** mode, not the image's default gateway-only `serve`. A thin front door listens on `0.0.0.0:$PORT` and forwards normal traffic to `magpie web --addr 127.0.0.1:3430 --no-open`. Keep the separate gateway at `127.0.0.1:3425`; expose neither backend directly. Forward client API/MCP routes through the web listener, which applies remote-client gateway-key checks even behind a local proxy. Never forward arbitrary public routes directly to the gateway's loopback listener. [Docker runtime](https://usemagpie.ai/docs/docker), [pinned proxy contract](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/docs/reference.md#L2815-L2847)
- Magpie remains the authenticator. The front door must not accept “a cookie exists,” inject an administrator key into ordinary requests, enable `MAGPIE_TRUST_PROXY`, or impose browser Basic Auth on gateway API clients. Preserve bearer headers, cookies, public host/scheme, streaming and WebSocket upgrades; normalize forwarding headers at the trusted boundary, not from arbitrary client-supplied values. Magpie's peer-address allowlisting cannot recover original client IPs through a proxy; do not claim otherwise.
- The front door must add **Secure** to Magpie's login cookie while retaining HttpOnly and SameSite. At this pin Magpie uses `r.TLS != nil`, not forwarded HTTPS, to decide Secure. Railway HTTPS termination alone therefore does not meet the cookie contract. This is a reason for the front door, not a reason to add another login database. [Pinned cookie implementation](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/internal/gui/web.go#L271-L297)
- Stop key-bearing startup output before it reaches Railway's log collector. Prefer a narrowly reviewed change to the pinned startup banner rather than suppressing all application diagnostics. Upstream `printWeb` prints the `?k=` link even with a supplied web key; merely refusing to log the key in our own shell script is insufficient. Proxy access/error logs must not record query credentials, Cookie/Authorization values, or sign-in POST bodies. [Pinned startup output](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/internal/cli/web_cli.go)

This wrapper is proposed work. A raw upstream image plus dashboard variables is **not yet an equivalent safe fallback**: it retains the cookie, secret-log, volume-permission, and HTTP readiness gaps.

## Exact Composer contract

Create a template from scratch using the repository source, or generate one from a validated scratch project and review every imported setting. Composer supports GitHub/image sources, variables, public HTTP networking, a healthcheck path and attached volumes. It also documents branch URLs; do not assume arbitrary commit URLs are supported as source selectors. Use the maintained release branch actually available when publishing, with pinned upstream inputs inside its Dockerfile. [Composer settings](https://docs.railway.com/templates/create)

| Setting | Proposed value / invariant |
| --- | --- |
| Service | `Magpie`; one replica; service and volume in a compatible region; no horizontal autoscaling |
| Source / build | This repository's actual accessible GitHub branch, root directory `/`, capital-D root `Dockerfile`; no custom build override |
| Start | Leave Railway's override empty; use the image entrypoint so volume initialization and authentication preflight cannot be skipped |
| Public networking | HTTP domain with HTTPS at Railway's edge; target port `8080`; no TCP proxy and no domain for 3425/3430 |
| `PORT` | `8080`; wrapper must consume the actual runtime value, not hardcode it; if changed, change the public target port too |
| `MAGPIE_WEB_KEY` | `${{secret(64, "0123456789abcdef")}}`; description: administrator secret, retrieve privately and retain separately from the volume |
| `MAGPIE_PUBLIC_URL` | `https://${{RAILWAY_PUBLIC_DOMAIN}}` for the generated domain; same-service reference syntax; use the actual canonical HTTPS URL after a custom-domain change |
| `RAILWAY_RUN_UID` | `0` for the initialization entrypoint only; drop Magpie and the front-door workers to uid/gid 65532 after preparation |
| Gateway bind | Wrapper-controlled `MAGPIE_ADDR=127.0.0.1:3425`; web listener is loopback-only on 3430 |
| Volume | Explicitly attach one Railway volume at **`/config`**; no seeded provider credentials or user data |
| Healthcheck | Exact wrapper route `/healthz`, on `PORT`; 300-second timeout, explicitly set with settings or `RAILWAY_HEALTHCHECK_TIMEOUT_SEC=300` |
| Shutdown | `MAGPIE_DRAIN=20` and `RAILWAY_DEPLOYMENT_DRAINING_SECONDS=30`; forward SIGTERM and supervise/reap both processes |
| Excluded | No admin/provider secrets in build arguments, image layers, committed `.env` defaults, health URLs, or template overview |

Use the explicit hex alphabet: the Composer function's default length is documented, but its default alphabet should not be assumed compatible with Magpie. Magpie requires at least 16 characters from letters, digits and `-._~`. Functions execute when a template is instantiated and replace the expression with a generated value; the persisted service variable must remain unchanged on ordinary redeploys. Template functions are not a documented general-purpose secret generator for the manual dashboard path or IaC. [Template functions](https://docs.railway.com/templates/create#template-variable-functions), [variable references](https://docs.railway.com/variables), [upstream validation](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/internal/gui/web.go#L219-L265)

Railway start overrides replace Docker's entrypoint and use exec form, so a dashboard command such as `magpie web --addr 0.0.0.0:$PORT` is doubly wrong here: it skips preflight and does not perform shell expansion. Keep startup in the image. [Start commands](https://docs.railway.com/deployments/start-command), [Dockerfile detection](https://docs.railway.com/builds/dockerfiles)

### Volume startup

The startup sequence must run after the volume is mounted, never in the Docker build or Railway pre-deploy phase. Railway mounts volumes as root and documents `RAILWAY_RUN_UID=0` for non-root images. A Docker `VOLUME` declaration, build-time `chown`, or directory named `/config` does not prove a Railway volume is attached. [Volumes](https://docs.railway.com/volumes)

1. Validate the existing administrator secret without printing it. Empty, malformed or missing means a nonzero exit before opening any externally reachable listener; never silently generate a replacement.
2. Verify the intended persistent mount is actually present at `/config`; refuse an ephemeral fallback. Confirm the Railway mount metadata agrees with the configured path.
3. Initialize only missing required directories; make the mount and application state writable/traversable by 65532:65532 with private permissions. Correct ownership only where necessary, not an unconditional recursive scan of a large healthy volume at every boot. Fail visibly on permission errors rather than continuing with missing state.
4. Preserve `HOME=/config/home`, `XDG_CONFIG_HOME=/config`, `XDG_CACHE_HOME=/config/cache`, `XDG_DATA_HOME=/config/data`, and `XDG_STATE_HOME=/config/state`. Mounting only `/config/magpie` loses sign-ins and runtime state kept elsewhere. Verify actual writes as the final runtime UID, then drop privileges before running Magpie and the front door.
5. Keep existing providers, gateway keys, settings and sign-ins. Do not recreate, rekey, or overwrite them on container replacement. The web key lives in the Railway variable, **not** the volume; recovery requires both.

Use one active volume-backed instance. Railway explicitly prevents simultaneous active deployments mounting the same service volume; healthchecks do not eliminate redeploy downtime. Configure and test graceful termination: Railway's documented default gives zero seconds between SIGTERM and forced stop, so the proposed drain variables are required rather than relying on Docker's local defaults. [Healthchecks with volumes](https://docs.railway.com/deployments/healthchecks), [deployment shutdown](https://docs.railway.com/deployments/reference#singleton-deploys)

### HTTP readiness, without authentication bypass

`/healthz` is a **new wrapper route**, not a claimed Magpie endpoint. It must return only a minimal success/failure response and no account, provider, key, version-detail or configuration payload.

The recommended readiness adapter performs bounded local HTTP probes equivalent to the pinned `magpie healthcheck` (gateway `/` must return 200 and identify Magpie), and also verifies that the private web listener answers its anonymous root request with the expected 401 challenge. It returns 2xx only after startup preflight completed and both checks succeed; otherwise non-2xx. Do not invoke provider APIs or require a configured provider to become healthy. Do not copy the gateway root response out to the internet. Prefer direct local probes over spawning a full CLI process for every HTTP health request. [Pinned healthcheck](https://github.com/yetone/magpie/blob/be55c45425c4df7fab3433df6d515a2192be86c6/internal/cli/healthcheck_cli.go)

Only this exact health route is exempt from normal authentication; no prefix-based exemption, request-controlled proxy target, host-based bypass, broad `/api` exception, or secret in a health query string. The public route may be called by anyone and must be safe accordingly. Accept Railway's `Host: healthcheck.railway.app`; that host value is **not** evidence the caller is Railway. Authenticated application functionality is a separate acceptance test, not proved by an anonymous 401.

Railway checks the HTTP path on `PORT`, accepts any 2xx, and defaults to a 300-second deadline. It does not execute Docker's `HEALTHCHECK` as its deployment gate and does not continuously monitor this path after activation. A static proxy `200 OK`, a login page accepted as healthy, or a liveness-only TCP test is inadequate here. Fail the container if either essential long-running process exits; do not leave a healthy-looking proxy behind a dead Magpie. [Official healthcheck contract](https://docs.railway.com/deployments/healthchecks)

## Never-public-without-auth sequencing

The invariant is **authentication is installed before any application operation can be reached**, including during first boot, redeploy, and error recovery. “Add authentication after the first visit” is not an allowed workflow. Railway HTTPS supplies transport security, not application authorization. [Public networking](https://docs.railway.com/networking/public-networking), [template authentication guidance](https://docs.railway.com/templates/best-practices#authentication)

### Composer deployment

1. The template already contains the volume, generated secret expression, HTTP readiness path, target port and entrypoint contract. A new deployment materializes its own administrator secret before the application starts.
2. The image fails closed if any required secret, mount, permission, or startup precondition is missing. Do not rely solely on domain creation order or the healthcheck to guard a temporarily unauthenticated process.
3. Public networking may therefore be included in the template: the generated domain can exist during boot, but it must never reach an unprotected application. The readiness check controls activation; the application/proxy auth controls every request.
4. The owner retrieves `MAGPIE_WEB_KEY` privately from service Variables, saves it in a password manager, and opens the HTTPS domain. Prefer pasting the existing key into Magpie's sign-in form over constructing a query-key link. This form verifies an already-installed key; it is not first-user registration or a public credential-setup wizard. If a key-bearing URL is used, treat it as a credential and do not share, screenshot, or log it.
5. Only after authenticated login does the owner add providers/sign-ins and issue independent enabled gateway keys for clients. No provider credentials are needed to deploy a healthy empty instance. Vendor OAuth can redirect to the user's localhost; the user copies the callback URL into the authenticated UI as documented, never into public logs. [Magpie Docker login](https://usemagpie.ai/docs/docker)

A public 401 sign-in challenge and minimal `/healthz` response are intended; public settings, key issuance, provider administration, and gateway use without their own authorization are not.

### Manual GitHub fallback

This path works without a template URL, but still requires the implementation to be present in an accessible GitHub repository and an authorized Railway account/workspace. It is **not available from an unpublished local checkout alone**. No publication or deployment is performed by this proposal.

1. Create an empty project and empty service, with **no public domain/TCP proxy**. Stage the `/config` volume, healthcheck, port, UID/drain settings and secret first. Generate the administrator secret locally with a cryptographic generator such as `openssl rand -hex 32`, then paste it privately into the service variable; do not paste `${{secret(...)}}` and assume manual deployment expands it.
2. Connect the actual GitHub repository/branch and leave Dockerfile/start overrides as above. Connecting a repository can trigger a build/deployment; staging first, leaving networking private, and fail-closed startup make that ordering safe even if a partial deployment starts. Railway documents empty services, later source connection, and staged changes. [Services](https://docs.railway.com/services)
3. Apply the staged settings and deploy. Confirm mount/startup success and Railway readiness while no public domain exists. Keep `MAGPIE_PUBLIC_URL` unset during this private phase; it is informational, not the authentication prerequisite.
4. Generate the Railway HTTP domain, explicitly select target port 8080, then stage the canonical `MAGPIE_PUBLIC_URL` and redeploy. The already-installed key protects the application during this second configuration step. Services do not receive a public domain automatically. Never expose the backend ports. [Domains and target ports](https://docs.railway.com/networking/domains/working-with-domains)
5. Run external unauthenticated-denial checks, then sign in and create providers/client keys as above. Save the settings table with the deployment instructions so the fallback does not depend on Composer screenshots or an unapplied IaC file.

For user-controlled updates, deploy from a fork and optionally disable autodeploy; otherwise clearly explain who controls the connected branch. Railway requires a connected GitHub account with contributor access to the repository for autodeploy, so do not promise every consumer of a public template receives automatic upstream updates. A manual “Deploy Latest Commit” uses the connected branch's latest commit; record the actual deployed SHA. [GitHub deployment controls](https://docs.railway.com/deployments/github-autodeploys)

## Comparison with current project-level IaC

This compares Railway's current product, not an existing IaC implementation in this checkout.

| Concern | Composer-first + manual GitHub fallback | Project-level `.railway/railway.ts` |
| --- | --- | --- |
| Consumer entry | A real shareable URL provisions the preset graph after account/plan confirmation; manual dashboard path works without that URL | Requires SDK/CLI setup, authentication, target project/environment selection, then explicit plan/apply |
| Repository behavior | Dockerfile is detected automatically; the template/dashboard supplies Railway settings | Railway does **not** read `.railway/` at ordinary build/deploy time; GitHub auto-build alone does not apply the graph |
| Service/volume/readiness | All are documented Composer controls; verify the saved template instantiates them together | Documented `service`, `volume`, `volumeMounts`, `healthcheck` and `healthcheckTimeout` fields provide versionable intent |
| Generated credential | Documented per-template-deployment `secret(length, alphabet)` | `preserve()` keeps an existing Railway value, not a new secret; the documented general environment-variable DSL does not establish a Composer-equivalent fresh-secret workflow |
| Public domain | Composer can enable HTTP networking and deliver a generated domain | The reference documents custom `domains` and target ports, but says generated Railway service domains are not included in `.railway/railway.ts`; do not promise a generated-domain one-command result without separate evidence |
| Review/drift | Settings are remote; keep one reviewed settings table and fresh-template acceptance evidence to detect drift | Plans, redaction by default, saved plans/config-etag checks, and optional GitHub plan/apply workflow offer stronger infrastructure review |
| Lifecycle risk | Manual/Composer changes can drift and require revalidation; application startup still fails closed | Whole-project configuration omits a resource to delete it; review volume ownership/deletion plans carefully. Named partials are available for multi-repo ownership, not needed for this simple template |
| Sharing/publication | Native template URL and optional marketplace listing | An applied project can subsequently be converted into a template; IaC does not itself publish one |

Sources: [IaC workflow and lifecycle](https://docs.railway.com/infrastructure-as-code), [IaC fields and generated-domain limitation](https://docs.railway.com/infrastructure-as-code/reference), [Composer capabilities](https://docs.railway.com/templates/create).

Choose IaC instead if the maintainer's primary requirement becomes repeatable infrastructure changes across multiple managed environments. For this consumer-facing single-service template, it adds a second provisioning toolchain without removing the publication, secret-bootstrap or generated-domain work. If adopted later, designate one settings owner, import without exporting secret values, and review plans; do not silently maintain competing dashboard and IaC defaults. Do not add both provisioning implementations merely to appear comprehensive.

## Publication, ownership and maintenance limits

- **Creation, sharing and publication are distinct.** Composer creation yields a URL. An unlisted template is shareable but not marketplace-listed or kickback-eligible. Marketplace publication is an explicit action from the workspace template page. A badge in git creates none of these. [Create](https://docs.railway.com/templates/create), [publish/share](https://docs.railway.com/templates/publish-and-share)
- Current publication terms require the creator's own, meaningfully distinct work, a scratch deployment working **without manual fixes**, and continuing maintenance/support. Use the T3 reference for patterns, not a near-copy represented as original work. Ordinary provider setup after authenticated login is application use; adding a forgotten volume, fixing ownership by hand, or supplying a missing health configuration is a template defect.
- Current workspace-age limits are: under 30 days, 2 live templates and 1 new publication per 24 hours; 30 days to 1 year, 5 and 3; over 1 year, 10 and 3. The live limit grows by one for every five other workspaces deploying the author's templates. Check the actual publish page for remaining quota/restrictions; repository work cannot establish eligibility. [Publishing limits](https://docs.railway.com/templates/publish-and-share#publishing-limits)
- Do not claim an official or verified Magpie template without authorization. Railway's verification process involves the technology creator/maintainer becoming a partner and reviewing the template; use the maintainer's own workspace identity. [Verification](https://docs.railway.com/templates/publish-and-share#template-verification), [workspace naming](https://docs.railway.com/templates/best-practices#workspace-naming)
- Prefer a public repository and public build inputs. Private-source templates require consumer GitHub access/scopes. Private image credentials bring additional plan/access restrictions and, when hidden in templates, disable SSH and source changes; they are unnecessary friction for this design. [Private template sources](https://docs.railway.com/templates/create), [image services](https://docs.railway.com/services)
- Test and document upgrades with the original volume and stable web key. Take application-consistent backups of all `/config`, keep the web key separately, and test restore. Railway offers scheduled/manual backups but restores only to the same project/environment; restore stages a new volume and redeploy, retaining the old volume unmounted. Wiping the volume deletes its backups. Manual backups also have a documented capacity threshold. Do not promise backup schedules are automatically copied by Composer without verifying that behavior. [Backups](https://docs.railway.com/volumes/backups)
- Keep provider sign-ins, callback URLs, logs and backups private. If sealing the web variable, first retain the key securely: sealed values cannot be revealed later and are not copied when duplicating services/environments. Missing secrets must fail closed in clones too. [Sealed variables](https://docs.railway.com/variables#sealed-variables)

## Acceptance and evidence criteria

These are release gates, not results from this design research. Use synthetic secrets and a deterministic local fake provider for runtime tests; no real provider credentials are necessary for the core persistence/security gate.

| Gate | Required evidence | Goal |
| --- | --- | --- |
| Reproducible candidate | Build from the recorded wrapper commit and verified upstream commit, with base digests; preserve required runtime dependencies; record final image identity and any narrowly reviewed upstream integration changes | AC1 |
| Fail-closed boot | Empty/missing/too-short/invalid web key, missing volume, wrong/unwritable ownership, and startup failure never yield an unauthenticated public app or a successful readiness check; errors identify the issue without exposing secrets | AC2–3 |
| Real mounted startup | Fresh root-owned volume initializes successfully; final app UID is 65532; actual HOME/XDG writes land under `/config`; existing correct ownership is preserved on repeat startup | AC2 |
| Health and ports | `PORT=8080` and a second non-conflicting port both work with matching ingress targets; exact `/healthz` accepts Railway's healthcheck host without credentials; fails with a dead web listener, dead/draining gateway, or failed startup; no secret/data payload or health-prefix bypass | AC1, AC3 |
| Public auth boundary | Through the actual proxy and eventually Railway HTTPS: no-key/wrong-key UI and administration denied, key exchange works, cookie has Secure/HttpOnly/SameSite, old cookie fails after rotation; anonymous, invented, disabled, and revoked gateway keys denied; enabled gateway key succeeds independently of browser login; spoofed forwarding headers cannot grant access | AC3 |
| API transport | Synthetic streaming API request and supported WebSocket/MCP route traverse the front door without broken bearer auth, buffering or upgrade loss; capture Railway edge limitations rather than promising unlimited streams | AC1, AC3 |
| Replacement persistence | Configure a synthetic provider, enabled gateway key, distinctive setting, sign-in fixture under HOME and representative usage/session identity; remove the container and create another from the pinned image with the original volume and web key; verify usable values and authorized access, not just file existence. Fresh-volume control must not contain prior state | AC2 |
| Shutdown and recovery | SIGTERM reaches Magpie, in-flight work drains within configured grace, state survives replacement; tested backup/restore procedure includes the separately retained web key; do not equate image rollback with data rollback | AC2–3 |
| No secret leakage | Inspect captured build/startup/access/error logs and health bodies with synthetic sentinel credentials; no web key, provider key, gateway key, callback code, or authorization/cookie value; include upstream banner paths | AC3 |
| Real fresh Composer deployment | Authorized owner creates an unlisted template and deploys a new instance from its URL without fix-up edits; record source SHA, service settings, mount path/effective UID, domain/target port, readiness, external auth results and redeploy persistence with values redacted. A second fresh deployment gets a distinct administrator key; ordinary redeploy keeps the first | AC1–3 |
| Manual fallback | A clean deployment made only from the documented GitHub steps reaches the same secured, persistent service; pre-domain and partially staged states remain safe | AC1–3 |
| Publication honesty | README distinguishes repository readiness, a tested shareable template, and marketplace publication; only use the actual obtained URL; record authorized publish outcome/limits separately | AC3 |

Railway's documented ordinary HTTP streaming maximum is 15 minutes with a 5-minute inactivity limit; WebSockets are exempt from those limits. The front door must not impose a shorter accidental timeout while documentation acknowledges the platform bounds. [Network specs and limits](https://docs.railway.com/networking/public-networking/specs-and-limits)

## Practical blockers and unblock conditions

1. **No template URL or published deployment source is established by this research.** Finish and locally verify the wrapper, then obtain explicit authorization for source publication and Railway workspace actions. Until then, document manual provisioning and mark live Composer/HTTPS evidence externally blocked; do not label AC1–3 fully verified or fabricate a button.
2. **The selected upstream pin is not ready for a raw-image public template.** It prints the login key, sets a non-Secure cookie behind HTTP TLS termination, and exposes no evidenced safe public readiness route matching Railway's checks. Implement the wrapper contract and verify its negative paths before enabling real public deployment. Neither Composer nor IaC repairs this.
3. **Runtime ownership and persistence are unproved on Railway.** Docs describe root mounts, not the effective UID or behavior of this exact image. Local replacement tests are necessary but do not replace the live scratch-deployment gate.
4. **Account/access/plan/quota remain external prerequisites.** Template creation/publication, GitHub access, billed builds/volumes, generated domains and scratch deployments require an authorized owner. Do not inspect credentials or create paid resources during this design task. Marketplace quota restrictions need not block an already-created unlisted URL, but creation/access must still be established.
5. **Maintenance claims need an owner and actual evidence.** Pin updates, dynamic plugin/vendor CLI downloads, state migration, restore procedures and public ingress changes need regression checks. A source pin does not freeze runtime-downloaded tools. No promise of zero downtime or automatic secure upgrades follows from a volume or Deploy button.

Verification performed here: source/document review only. No shell checks, builds, containers, browsers, credential access, Railway provisioning, template creation, deployment, publication, or commits were performed. Only this proposal file was written.
