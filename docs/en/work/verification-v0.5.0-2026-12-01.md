# Findings of the independent verification before v0.5.0, and their handling (2026-12-01)

> Scope: from the approval of detailed design §14 (79980e9) to the implementation and documents of RFP addendum B, the model sets a worker's children use (b91a23e). Fixes from ed42c2f on
> Held against: detailed design §14 (approved), RFP addendum B
> Method: an independent verifier, one pass at a time (ADR-029). The verifier only read; to measure, it ran tests in its own temporary copy of the repository. Nothing touched launchd, the real worker or a paid model. Findings were triaged before fixing, never applied automatically
> Handling: each fixed finding has a test that fails with the fix taken out, checked by taking it out (a removal that does not build, or that changes no behaviour, was not counted, and was remade into a meaningful one and checked again)

## Pass 1 (the whole diff from 79980e9 to b91a23e; one verifier; one high)

`go vet`, `go test ./...`, `-race`, the linter and `make docs-check` passed. §14.2 to §14.9 are largely as designed. No path was found by which a child reaches a backend without the set's comparison, no read of `cfg.Uses` before `adjust` (other than Cloud Logging's, as designed), and no change of destination that leaves the fingerprint.

| # | Severity | Finding | Handling |
|---|---|---|---|
| H1 | High (measured) | A set on a profile with `api_key_file` gets an empty key. Sets resolve against a copy taken before the environment, and that copy is taken before validation reads the key file | Fixed. A set's use on a profile with a key file gets the file's key; `NAGENT_API_KEY` still never reaches a set (ed42c2f) |
| M1 | Medium (read in the code) | `nagent worker install` does not check the runbook set and says "installed" over an invalid one (a runbook naming a set the configuration lacks, say). The worker starts nothing and its runbooks' directories are not asked about | Fixed (the user decided: refuse). install loads the set as the worker will and stops before registering anything. It reaches launchd through `workerLaunchd`, so tests never touch the machine's (a7ff515) |
| M2 | Medium (a hole in the design) | Timed, discovery and idle runbooks have no ledger approval; their approval is the save. When a set's destination changes, after the reload they run on the new destination unapproved | The user decided: bind them to the fingerprint at the save. A supplement to design §14, one independent pass, then the implementation |
| L1 | Low (measured) | With a set gone, every timed fire starts a child that bounces, and the bounces use up the day's runs | Fixed. A bounced run is given back to the day's count, and while the reload fails the runbook is held as a disabled one is (its times missed as `model_set_held`) (db17ae7) |
| L2 | Low (read in the code) | A worker of an older version starting a newer child counts the runs the child refuses as failures (with Homebrew's relinking the window is close to none) | Documented: after replacing nagent in place, stop and resume the worker (46e7740) |
| L3 | Low (read in the code) | A worker that dies right after a child bounced counts the run at start as `worker_restarted` | Fixed. The cleanup reads the reason the child recorded and sends the entry back to review (7ed2e55) |
| I1 | Info (existing) | The error refusing a `base_url` quotes it whole, so a URL's user name, password or query can reach `worker runbooks` and `ledger show`; `/settings` too | Fixed. A URL is shown without its user name, password, query and fragment (bdb2d45) |
| I2 | Info (measured) | With no `[backend.*]` and the project from the environment, a set's error says to set NAGENT_PROJECT | Fixed. It says a set needs a profile in the file (8fd1b94) |
| I3 | Info | `runbook_options` could call a `ModelSets` it was not given | Fixed (8fd1b94) |
| T1 | Low | Missing tests: the fingerprint against the real configuration, a set's risk use in the child, the notice for `tools = ["web_search"]`, install, a set with `api_key_file` | Added (f94a302 and others). That an unreachable risk backend fails closed is held by the agent's existing test (`TestAutoModelErrorFailsClosed`) |
| I4 | Info | `workerSink` still uses `config.Load` | Not changed: where telemetry goes, outside §14 |

## On the real machine (after §14 and §14.13, the d73dfc2 to b5c51ca development builds, with the user's consent)

To leave the real configuration and state alone, a directory made under the home directory was the HOME of a plist that ran the development build as the launchd worker (the job's label is the same: Homebrew's job was taken out for the while. The real plist was not touched, and compared the same afterwards). The configuration had one set, `small` (a local server, google/gemma-4-26b-a4b), and one hand-written timed task runbook every 3 minutes. No paid model was called.

- The hand-written runbook was unconfirmed from the start. Its fires did not enter the ledger and were recorded as `missed check ×1 (unconfirmed)` (`trigger.missed`, reason `unconfirmed`).
- Confirmed with `nagent worker runbooks confirm check`, `.confirmed` was written, and at the next fire the child ran on the set `small` and ended `done` (`run.start`'s `model_set` `small`, `cleared_by` `confirmed`).
- With the set's destination moved to another origin (localhost to 127.0.0.1) and no reload asked of the worker, the next run's child called neither model nor MCP server and stopped `model_set_changed`. The timed task was `stopped`, the day's run given back, and the worker reloaded and held the runbook. The next fire was recorded `unconfirmed`.
- The confirmation's rendering headed with the date it was last confirmed and each of the four uses' destination changes (or "the body"). Confirmed, it ran `done` on the new destination.
- In the TUI, the start said "1 runbook(s) are held until confirmed" (the one line the tests had not reached). `/runbook confirm check` asked, choosing to confirm wrote it, and the next run ended `done` with the new body.
- Found and fixed there:
  - `nagent worker runbooks confirm` refused every real terminal. The worker command wraps stdout in an inert writer before it runs, and the check asked the wrapper whether it was a terminal; the test had replaced the check. The stream beneath is asked now, and a pseudo-terminal test drives the real check (9211b84).
  - A child stopped before the work said, for every run, that the work goes back to review. A timed run is stopped (§14.13.2). It says what the worker does with each kind now (dea6e80).
  - A confirm's `runbook.change` had the same earlier fingerprint as its new one, since a confirm writes no version. It records the fingerprint confirmed before, empty when never (b5c51ca; design §14.13.6 and manual 16).
- Stepped on by the procedure (not defects of the product): overwriting the running executable in place (the same inode) made macOS refuse the next start for its code signature (`OS_REASON_CODESIGNING`); removing it and copying it again works. Under `script`'s pseudo-terminal nobody answers the terminal's colour query, so the query's read took the answer sent ahead; `expect` waited for the question before answering.
- Cleaned up: Homebrew's job was installed again from the original plist (v0.4.0; nothing was added to the real state directory or configuration). The check's directory was removed, with the user's consent, as 79 files and 58 directories one by one by full path.
