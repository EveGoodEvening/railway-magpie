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

## Plan

- Deployment and persistence: unknown-until(upstream and Railway contracts established); unreviewed.

## Work items

| ID | Kind | AC | Status | Evidence |
| --- | --- | --- | --- | --- |
| R1 | research | 1–3 | active | [Magpie upstream runtime and persistence](t3-thread://v2/97c551f1-aa14-49f0-a159-f347ef586a04/thread:delegated-task:command%3Amcp%3Aff1012ec-ed41-4cf8-90f6-3d03c324801b%3Adelegate-task%3A91782b6d-75af-4dd3-80c0-3dc62dd19a35), [Reference template and Railway runtime](t3-thread://v2/97c551f1-aa14-49f0-a159-f347ef586a04/thread:delegated-task:command%3Amcp%3Aff1012ec-ed41-4cf8-90f6-3d03c324801b%3Adelegate-task%3Ab74fa74a-74d0-4e2e-9cdb-552d6e33872b) |
| P1 | design | 1–3 | todo | Plan and plan review |
| I1 | impl | 1–3 | todo | Template and focused gates |
| V1 | review | 1–3 | todo | Independent whole-change review |

## Decision log

- D1 — Resume vs initialize: `git status`, `git worktree list` and the root listing show an empty, unborn repository with no existing plans or code; initialize the tracker at `docs/goals/railway-magpie.md`.
- D2 — New Railway services: use current Dockerfile autodetection plus explicit workspace/composer settings or current project IaC, not the reference's deprecated `railway.json`. See [Railway platform evidence](evidence/railway-platform.md). A real Deploy button requires an actual template URL; do not make one up.

## Findings and open questions

- Upstream build/runtime, auth bootstrap, state paths, and Railway volume/port behavior: investigate under R1; open.
- Local runtime gate: Docker daemon 29.9.2 (`linux/x86_64`, systemd cgroup v2) and Buildx 0.38.1 are reachable. A real container/volume gate is available; if builds are heavy, constrain daemon-side build workers as well as running the CLI through `heavy-gate`.

## Iteration log

- 1: Initialize the ledger; no existing artifact to adopt. Upstream or platform constraints will determine the plan.
- 2: Parallel contract research (Magpie versus Railway/reference); reject guessing paths or launching a prototype before identifying actual contracts. Unstable upstream or incompatible auth/storage changes will determine the design.
- 3: Compare two Railway provisioning designs in parallel while upstream research completes. Reject legacy config-as-code and a fictitious Deploy button; unsupported IaC features or insecure first-boot exposure would change the design.
