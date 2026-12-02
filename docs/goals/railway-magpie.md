# Goal: Railway template for Magpie

## Control summary

- Resume from this ledger and the checkout; attribute changes before acting.
- Assess, choose and record the next move, delegate, evaluate evidence, and update. Replan explicitly when assumptions break.
- Proactive mode: resolve decisions without asking. Separate implementation from review; commit only owned changes at green checkpoints; do not push or deploy.
- Reread the ledger. The gate passes only when every AC has verified evidence or a valid recorded blocker or deferral; every dropped, weakened, superseded, or invalidated AC or work item cites its decision-log entry; no decision is open; no finding is open with triage Fix or Replan; no plan section is still unknown-until unless its trigger is recorded as blocked; a final whole-change REVIEW-LOOP has converged; and you have rerun the full project gates (build/typecheck, tests, lint as applicable) on the final tree after the last change, and they pass. If any item is still doable now, continue the loop instead. When the gate passes, quote every work item that is not done with its status and reason, commit the final ledger, then stop.
- Pause only for an externally blocked dependency, access or verification, or work that would change systems outside the repository. Finish unblocked work and record the unblock condition first.

## Acceptance criteria

1. A Railway-compatible repository template builds and runs a pinned upstream [Magpie](https://github.com/yetone/magpie) revision using the [T3 template](https://github.com/tpkowastaken/railway-t3-code) as a reference.
2. Magpie login credentials/auth and durable config survive replacing the container with its original volume reattached; verify actual upstream state paths, permissions and first-boot behavior rather than relying on a path name alone.
3. Document Railway deployment, required variables/settings, volume attachment, first login, and backup/redeploy expectations. The deployment does not expose a credential-setup or application surface without the intended access control.
4. An authorized owner can turn the repository into a shareable Railway Composer template and validate a fresh live deployment and same-volume replacement over Railway HTTPS. Record live evidence and use only an actual template URL. External gate: requires an accessible published source branch, authorized Railway workspace and permission to create/deploy resources.

## Plan

- Railway provisioning — firm; reviewed @d91f50b588: [normative settings, private-first dashboard path, Composer sanitization and operations](evidence/selected-plan.md#one-normative-railway-settings-table). AC4/E1 owns actual Railway checks; remaining ACs are local.
- Runtime and persistence — firm; reviewed @6da5378a99: [selected Go wrapper, derivative image, state contract and local gates](evidence/selected-plan.md#runtime-contract). One usable runtime+docs slice; S1 resolved artifact and observed upstream behavior, while the implementation gate proves the derivative.
  - D11 lifecycle/L7 override (firm; reviewed @6da5378a99): on SIGTERM or SIGINT, clear readiness and stop admission, send the same signal to the direct child first, and enforce the existing 25-second wall-clock cutoff. Only SIGTERM promises admitted-stream drain (`MAGPIE_DRAIN=20`); test a clean completed drain and matching status. SIGINT is a native non-draining stop; test an idle instance and matching status, not drain. After either requested signal, child exit 0 or the matching signal may succeed only if there was no force, deadline or other failure. Mismatch/unexpected exit still fails. This overrides only the conflicting SIGINT drain wording in the selected plan's lifecycle and L7; all other cases remain normative.

## Work items

| ID | Kind | AC | Status | Evidence |
| --- | --- | --- | --- | --- |
| R1 | research | 1–3 | done | [Upstream](evidence/magpie-upstream.md), [platform](evidence/railway-platform.md) |
| P1 | design | 1–3 | done | [Provisioning proposal comparison](evidence/proposal-composer.md), [runtime draft](evidence/plan-draft.md), [selection](evidence/selected-plan.md) |
| S1 | spike | 1–3 | done | [Immutable image and route contract](evidence/spike-image.md) |
| P2 | replan | 1–4 | done | [Provisioning recheck](evidence/review-backup-recheck.md), [runtime recheck](evidence/review-runtime-recheck.md), [signal delta approval](evidence/review-signal-delta.md) |
| I1 | impl | 1–3 | active | [Implement and verify Railway Magpie template](t3-thread://v2/97c551f1-aa14-49f0-a159-f347ef586a04/thread:delegated-task:command%3Amcp%3Aff1012ec-ed41-4cf8-90f6-3d03c324801b%3Adelegate-task%3A63d35be0-c642-4757-b6f6-d4d931c1232e); parent gates and independent V1 still required |
| V1 | review | 1–3 | todo | Independent whole-change review |
| E1 | impl | 4 | blocked | Create unlisted template and exercise live Railway; requires authorized workspace and published GitHub source. Do not push or deploy here. |

## Decision log

- D1 — Resume vs initialize: `git status`, `git worktree list` and the root listing show an empty, unborn repository with no existing plans or code; initialize the tracker at `docs/goals/railway-magpie.md`.
- D2 — New Railway services: use current Dockerfile autodetection plus explicit workspace/composer settings or current project IaC, not the reference's deprecated `railway.json`. See [Railway platform evidence](evidence/railway-platform.md). A real Deploy button requires an actual template URL; do not make one up.
- D3 — Upstream ships a headless, single-port Web+gateway image and stores full user state under `/config`; prefer it by verified revision/digest over rebuilding the Go application and reproducing its runtime. See [upstream evidence](evidence/magpie-upstream.md). Retain the web key separately as a stable platform secret; native cookies need a Secure fix when Railway terminates TLS.
- D4 — Pin the runnable upstream OCI index `sha256:d1075aea0215edde4518cda4ffde86da5dc8468f97d0a1c4ec85f1554d626620` (`0.1.5359`, commit `be55c45425c4df7fab3433df6d515a2192be86c6`). The [image spike](evidence/spike-image.md) proved amd64 startup. Its HTTP web endpoints return 401 without auth, it prints even a configured web key, and its cookie has no Secure flag behind HTTP ingress. The plan must include narrow readiness, startup log protection and a Secure cookie at the public boundary; merely setting the secret or forwarding HTTPS headers is insufficient.
- D5 — Select [Composer-first plus documented manual GitHub setup](evidence/proposal-composer.md) over [Railway IaC](evidence/proposal-iac.md) for lower first-install effort, supported per-instance secret generation, and a real shareable URL. Both designs support volume/readiness, but IaC requires an authenticated plan/apply and separate domain provisioning; `ctx.randomString()` is publicly derivable, not suitable for a credential. The repository deliverable needs one settings owner, not parallel configurations. AC4 separates the original live-template intent from locally verifiable repository AC1–3; the shareable URL is blocked by workspace/publication permissions, not replaced with a fake button. D4's prebuilt verified artifact supersedes the source-build suggestion in the Composer draft.
- D6 — Provisioning PLAN-REVIEW is blocked on four correct, in-scope findings ([review](evidence/review-provisioning.md)). Revise both plan sections, not either historical proposal. No implementation exists to revert or keep; P1 remains active until the revised sections are independently reviewed. The [runtime draft](evidence/plan-draft.md) is evidence, not the implementation contract. Its tentative nginx choice depended on an authenticated-public-safe readiness check and safe output supervision: S1 showed the exact 401 and logged-secret behavior, so the final plan must explicitly select an implementation that handles both, not assume a generic nginx pass-through.
- D7 — Resolve the runtime-draft trigger: select the [shared normative contract](evidence/selected-plan.md). Prefer one standard-library proxy/supervisor to nginx plus extra probe and log/signal mechanisms or an upstream source fork. Review lifecycle/security feasibility and scope independently from Composer/accounting before implementation. This replaces earlier tentative paths; no owned code is removed or rewritten.
- D8 — [Provisioning re-review](evidence/review-selected-provisioning.md) closes B1/B2/B4 at plan level but identifies a platform constraint in B3. Native snapshots require plan entitlement; CLI file access needs a running deployment, so it is not an offline preserving export. Correct the documentation contract before I1. Keep the locally testable full-volume archive and the existing E1 scope; do not make a cloud backup subscription a deployment prerequisite.
- D9 — [Runtime PLAN-REVIEW](evidence/review-selected-runtime.md) supports the pinned image and Go wrapper; it changes the acceptance oracles and order, not the architecture. Correct the existing unapproved P2 contract before re-review: explicit opt-in exposure on imports, lock before mutation, validate bounded core state without recovering silently, and bind readiness/shutdown to the actual supervised process. No implementation to discard or revert.
- D10 — The conditional native-backup runbook at `d91f50b588` [passed independent recheck](evidence/review-backup-recheck.md). No change to E1, key-rotation requirements or the exact local backup/restore test. Provisioning is firm and reviewed.
- D11 — [Runtime recheck](evidence/review-runtime-recheck.md) passes F6–F8 and F9 except its SIGINT drain assumption. Apply the evidence-backed plan delta below instead of revisiting the wrapper architecture; no owned implementation to remove, rewrite, or preserve. This changes only the test oracle for SIGINT, where the pinned upstream does not drain; the Railway SIGTERM requirement and both hard cutoffs remain.

## Findings and open questions

- F1 — Readiness, startup web key logging and insecure proxied cookie confirmed by S1. Triage Fix: required production defaults, to address and verify in I1.
- F2/F3/F5 — B1/B2/B4: triage Replan, resolved at plan level by the revised contract and independent provisioning re-review. Verify instructions in V1.
- F4 — B3: triage Replan, resolved at plan level by D10. Verify instructions and local restore in V1.
- F6–F8 — Runtime exposure, locking and core-store rules passed plan recheck. Verify their named gates in I1/V1.
- F9 — Runtime PID and wait semantics passed plan review after [D11 independent approval](evidence/review-signal-delta.md). Verify real SIGTERM drain, idle SIGINT, matching/unexpected exits and hard cutoff in I1/V1.
- Local runtime gate: Docker daemon 29.9.2 (`linux/x86_64`, systemd cgroup v2) and Buildx 0.38.1 are reachable. A real container/volume gate is available; if builds are heavy, constrain daemon-side build workers as well as running the CLI through `heavy-gate`.

## Iteration log

- 1: Initialize the ledger; no existing artifact to adopt. Upstream or platform constraints will determine the plan.
- 2: Parallel contract research (Magpie versus Railway/reference); reject guessing paths or launching a prototype before identifying actual contracts. Unstable upstream or incompatible auth/storage changes will determine the design.
- 3: Compare two Railway provisioning designs in parallel while upstream research completes. Reject legacy config-as-code and a fictitious Deploy button; unsupported IaC features or insecure first-boot exposure would change the design.
- 4: Spike the published image in a scratch directory while provisioning proposals run. A missing matching digest, auth bypass, or incompatible health endpoint would change the candidate runtime; reject an expensive from-source build until the prebuilt path is tested.
- 5: Draft the runtime and persistence acceptance plan in parallel with Railway provisioning and image probes. Do not select any contract still awaiting runtime evidence; a mismatch changes the runtime section before review.
- 6: Compare the two provisioning proposals on first-install actions, per-instance secret safety, native shareability and drift. Choose Composer-first; no IaC fallback unless it can materially simplify a complete first install. Live creation remains an external gate, not a local success.
- 7: Review the firm Railway provisioning section independently while the runtime draft is pending. A flaw in platform settings, sequencing, release evidence, or blocked accounting will revise provisioning before implementation, rather than passing it through in the runtime plan.
- 8: Replan the runtime and provisioning contract together. Reject applying the two drafts as production contracts; compare nginx wiring against one standard-library proxy/supervisor using the actual readiness, secret-log and transport requirements. Re-review the revised contract before any code changes.
- 9: Independently re-review the consolidated firm contract (runtime/persistence and provisioning/accounting in parallel). A concretely infeasible or out-of-scope requirement must be corrected and recorded before assigning I1; no implementation until both review scopes pass.
- 10: Correct the backup runbook in the same replan while runtime review continues. Reject an advertised stopped-service CLI export and pretending Pro is required to deploy; an evidenced portable Railway recovery path can be documented, but do not assume one.
- 11: Integrate the backup correction and revise the runtime specification against F6–F9. Keep the chosen architecture, one settings source and acceptance scope; reject testing only the happy path or introducing a parallel auth model. Re-review both fixes afterward.
- 12: Re-check the revised backup/restore subsection while the runtime worker edits only its own scope. Reuse earlier pass evidence for unchanged provisioning controls; any unsupported backup instruction still blocks provisioning.
- 13: Integrate the runtime-only correction and seek focused independent recheck against F6–F9. Keep the approved provisioning section unchanged. If a fixed path or acceptance oracle still disagrees with pinned upstream, resolve that exact mismatch instead of restarting architectural design.
- 14: Correct the evidenced SIGINT oracle in the ledger's authoritative plan delta and seek focused review of that exact change. Reject adding a fake drain to SIGINT or weakening Railway SIGTERM proof.
- 15: Implement the now-reviewed single runtime+docs slice. Reject a docs-only or unsafe raw-image checkpoint; it must build and preserve usable state across deletion/recreation. A proven upstream/runtime mismatch triggers evidence and replan, not hidden narrowing.
