# The independent pre-release passes over v0.7.1 (the review of the protections and the upstream reconciliation): findings and handling (2026-12-03)

> Subject: the changes after v0.7.0 (889f2b3): the design §12.7 addendum "Changed by the upstream reconciliation" and §17 "Review of the protections" built, the notification command's placement check removed, and tests that make nothing in the real home
> Checked against: the §12.7 addendum and §17 (both approved), the records `review-protections-2026-12-03` and the 2026-12-03 rows of `upstream-fixes`
> How: one independent verifier per pass (ADR-029). The verifier was told not to report what the §17.1 line and §12.7 accept as remaining, and not asked for new protections

## What tests made in the real home (fixed in this version at the user's instruction)

The kind of v0.7.0's L7: tests made directories under the real home, and a test killed mid-run left them there. `TestVerifyWriteLane` (9cc3c9a), cmd's shared helper `underHome` and four other tests (978c638), and twelve places in sandbox and one in runbook (6ba2bb8). They went to the home because the sandbox treats `$TMPDIR` as shared scratch and `RefuseRoot` refuses a root inside it. The tests now point `TMPDIR` at a fresh directory and use its sibling, both inside the system's temporary directory. On the way, an order dependence was found and fixed: the read lane's per-process fallback scratch stayed inside a deleted temporary directory, and a later test's read lane failed. Tests that only read the home, and the runtime's own probe files made for an instant when the real home is passed, were left as out of scope.

## Pass 1 (889f2b3 to 675869b; one verifier; no high or medium)

`go vet ./...`, `go test ./...`, `-race` (worker, cmd, tools, sandbox, agent) and `make docs-check` passed (but for one flaky test in `internal/mcp`, P8). The implementation did not differ from the §12.7 addendum or §17. Of 27 counted mutations, 25 failed and 2 survived (P1).

| # | Severity | Finding | Handling |
|---|---|---|---|
| P1 | Low | No test holds the caps the launch passes for a child's output | Fixed (e26d8e6): the launch opens them through `openChildOutputs`, and the test checks the caps passed; mutations of them fail |
| P2 | Low | The session test in the configuration directory does not take the work-directory path | Fixed (e26d8e6): it runs with and without a work directory, and checks the probes leave nothing |
| P3 | Low | In a protected project, a failed check in the work directory still says "project file" | Fixed (e26d8e6): it names the work directory, and the test checks the words |
| P4 | Low | A comment of the removed check remained | Fixed (e26d8e6) |
| P5 | Low | Design §16.7 and §16.9 kept the removed check unmarked | Marked |
| P6 | Info | The root-streams test did not reset stdout | Fixed (e26d8e6) |
| P7 | Info | `preflight` says it uses a command that does not exist | As §17.2 decided; left (a notice that did not get through shows in `status`'s count) |
| P8 | Info | `internal/mcp`'s `TestCloseDuringAStartKillsIt` flakes under load (a fixed 300ms) | Fixed (4dddafe): the stand-in's answer is held by the test |
| P9 | Info | The README's "two levels" (English) can be misread | Changed to "more than two levels" |
