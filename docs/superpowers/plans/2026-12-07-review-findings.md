---
name: review-findings
overview: Fix the three verified issues found in review of the latest two commits.
todos:
  - Reject local paths escaping the session root; add regression test and verify.
  - Preserve original trailing newline in hashline edits; add regression test and verify.
  - Do not apply prewalk model transition when persistence fails; add regression test and verify.
---
# Review Findings

## Bug notes

- Expected: `local://` paths stay inside the per-session local root. Actual: `local://../outside.md` resolves outside it because `filepath.Join` cleans parent segments. Reproduction: `ResolveLocal("local://../outside.md", "/tmp/session")` returns an outside path. Root cause: no containment validation.
- Expected: hashline edits preserve whether the original file ended with a newline. Actual: `splice` always asks `joinLines` to add one. Reproduction: apply a replacement to a file without a final newline and inspect result bytes. Root cause: `strings.HasSuffix("\n", "\n")` is constant true and does not inspect source text.
- Expected: failed prewalk persistence does not switch the active model. Actual: `FinishTurn` logs the persistence error but still updates the resolver and schedules handoff. Reproduction: make persistence fail and assert resolver/pending state stay unchanged. Root cause: persistence error is ignored before state transition.

## Tasks

1. Reject local paths that escape their root; add regression coverage; verify with `go test ./internal/tools/fs`.
2. Preserve original trailing-newline state through hashline splicing; add regression coverage; verify with `go test ./internal/hashline`.
3. Make prewalk transition conditional on successful persistence; add regression coverage around a testable helper; verify with `go test ./api/contractimpl`.
