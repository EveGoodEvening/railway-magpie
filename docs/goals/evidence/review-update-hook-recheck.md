# Focused D12 plan recheck

**BLOCKED — native validation must gate the atomic replacement, not just server startup.** D12 requires validation of the original and an isolated native load before server start, but permits replacing the live primary before the candidate passes that load. An atomic rename can still publish an invalid candidate and leave the volume changed after a failed recovery.

Require the original and staged candidate to pass the pinned native load in isolated HOME/XDG directories, with only the file under test present and no fallback. Require the candidate's effective hook and token to be absent before same-directory atomic replacement. If any check fails, leave the live primary and backup unchanged. Add native candidate-load rejection with unchanged live files to the exact README procedure's oracle.

The other delta findings are addressed: decoded top-level names and Go Unicode-folded aliases, rejection of ambiguous duplicates, preservation of unrelated raw values including wide integers, and an absent or proven hook-free live fallback. Recovery stays offline with the writer stopped; no startup mutation, public route, or dependency is added. Static requirements review only.
