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
