# Focused PLAN-REVIEW: D11 signal delta

**PASS — closes the sole F9 plan blocker.** Reviewed the [authoritative lifecycle/L7 override at `6da5378`](https://github.com/EveGoodEvening/railway-magpie/blob/6da5378a99fddc290cc8ba97ef65dc0e8053d0c4/docs/goals/railway-magpie.md#L18-L22) against the [minimum correction](review-runtime-recheck.md#minimum-correction) and the inherited lifecycle and L7 requirements in [the selected plan](selected-plan.md).

- L7 still requires a real-container test of admitted-stream completion under native `SIGTERM` (`MAGPIE_DRAIN=20`) and wrapper exit 0 on matching status after a clean drain. `SIGINT` instead tests matching status and wrapper exit 0 on an idle instance; no drain is promised.
- Both requests still record the cause, clear readiness, stop admission and send the same signal to the direct child first. The hard 25-second wall-clock cutoff remains below Railway's 30 seconds; forced stop remains distinct from clean drain and idle stop.
- After a request, child exit 0 or the matching signal status can yield wrapper exit 0 only without force, deadline overrun or other failure. Mismatch and unexpected exit (including unsolicited exit 0) remain failures.
- No change to wrapper architecture, provisioning, AC4/E1 or other acceptance scope. Reaper synchronization, admission ordering and deadline enforcement remain I1/V1 implementation and verification concerns.

Static document review only; no runtime verification.
