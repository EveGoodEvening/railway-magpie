# Focused D12 final review

**PASS — static requirements review.** Same-directory atomic replacement requires both the original and the staged candidate to pass the pinned native load in isolated HOME/XDG directories, with only the file under test present and no fallback. The staged candidate must also have no effective hook or token before replacement. Any rejected check leaves the live `settings.json` and `settings.json.bak` unchanged, and the exact README procedure must test that invariant on native candidate-load rejection.
