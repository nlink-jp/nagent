# Independent verification of RFP addendum B's design (§14): findings and their handling (2026-12-01)

> Scope: the draft of design §14 (RFP addendum B: the model a worker's child uses)
> Checked against: RFP addendum B (approved), design §2.2, §11 and §12, the code
> Method: one independent verifier, one run (ADR-029). The verifier only read. Findings were triaged before being applied to the design, never applied automatically; what was the user's to decide was asked

No high; 6 medium, 10 low. Every fact the design labelled "confirmed in the code" matched the code. Step 2b's promise — only the operator's "Save" writes a runbook — holds.

| # | Severity | Finding | Handling |
|---|---|---|---|
| D1 | medium | Taking `model_set_changed` as a failed attempt repeats the same failure up to the cap and loses the approved work without review | Not counted; the entry goes back to review and the set is reloaded (decided by the user, Q14-4) |
| D2 | medium | `applyEnv` rewrites main's profile itself, so a set naming that profile takes the environment's values; the child loads with the environment; a foreground worker's children get `GOOGLE_CLOUD_*` and `GOOGLE_VERTEX_BASE_URL` | Sets resolve against a copy of the profiles made before `applyEnv`; the child loads with `LoadAsWorker`; those variables are dropped from the child's environment |
| D3 | medium | Re-approving an entry back in review shows no new destination | `ledger show`, `approve` and `/ledger` show the set and its destinations |
| D4 | medium | Applying a set moves Cloud Logging's destination with the set's main; whether `validateUses`'s rules hold for sets was not written | Cloud Logging is decided once from `[model.*]` (decided by the user, Q14-5b); the rules hold each set |
| D5 | medium | A discovery's targets showed only their main's destination | All their destinations are shown |
| D6 | medium | Main's `bucket` (the GCS attachments go to) is a destination but was not in the fingerprint — a fault at the RFP's level | It is a destination (decided by the user, Q14-5); the RFP is corrected |
| D7 | low | A set that does not resolve stops the configuration's load, never reaching `model_set_missing` | That case removed; it ends as `exit_<n>` |
| D8 | low | `Resolve`'s errors cannot name a set; that a set inherits nothing from `[model.*]` was not written | The table's name is passed; a set is complete in itself |
| D9 | low | The web tool notice was judged on the `can` words | Judged on the resolved tools |
| D10 | low | No normalization of a base URL, nothing on userinfo | Userinfo, path and query are left out and never shown; other differences count as changes |
| D11 | low | The manual's points from RFP B.2 were missing from the documents list | Added |
| D12 | low | No handling for an unreachable backend | No fallback; main's ends the run, the risk use's fails closed to denial (confirmed in the code) |
| D13 | low | Missing tests | Added to §14.11 |
| D14 | low | An enum of names built at registration goes stale | The enum is a hint; the name is checked when the tool is called |
| D15 | low | The librarian is not used by a worker's child | Said in the rendering; kept in the fingerprint, the safe side |
| D16 | low | The design's names are `model_set` while the key was `models` | The user chose `model_set` (Q14-1) |

The verification stopped after one pass.

## The supplement §14.13 (2026-12-01; one verifier; one high)

The draft of §14.13 (2a6b6d6), the supplement closing M2: runs no ledger approval stands behind were bound to nothing the save had shown.

| # | Severity | Finding | Handling |
|---|---|---|---|
| V1 | High | A child reads the MCP definitions live when it starts, so a server redefined without a reload is reached under the old fingerprint (ledger tasks too, since v0.4.0) | The user decided (Q14-6): the spec carries the definitions' hashes, and the child compares them and stops `mcp_changed` (§14.13.3) |
| V2 | Medium | Counting a ledger approval as a confirmation weighs too little: no rendering and no question | The user decided (Q14-7): approving a task of an unconfirmed runbook is refused, pointing to confirming |
| V3 | Medium | Hand-written runbooks no longer run until confirmed, against RFP A-Q2 and B.4 | The user decided (Q14-8): accepted, B-Q4 added to the RFP, and `nagent worker runbooks confirm` for the shell |
| V4 | Medium | "Held as a disabled one is" invites holding approved ledger tasks too | Fixed: written as a rule per run (§14.13.2) |
| V5 | Medium | After an upgrade everything stops quietly, and confirming does not show what changed | The user decided (Q14-9): show what changed, confirm one by one without a name, show the count |
| V6 | Low (measured) | A `Timed` entry left over makes misses read `previous_running` (L1's `model_set_held` too) | Fixed: the scheduler asks first whether a runbook is held and why |
| V7 | Low | A `Timed` entry held for days runs late when confirmed | Fixed: stopped at the load that finds it unconfirmed; a bounced `Timed` entry is stopped rather than sent to review (§14.6 amended) |
| V8 | Low | No way back from a broken `.confirmed` | Fixed: one that does not decode counts as nothing confirmed and the next write rewrites it; a 64 KiB cap |
| V9 | Low | `.confirmed`'s bytes in the set's fingerprint make `Apply`'s returned fingerprint drift | Fixed: the normalized confirmations go in, carried by the overlay |
| V10 | Low | Saving and the like do not say a runbook is unconfirmed | Fixed: the same heading and changes, and the question says it also confirms |
| V11 | Low, info | Details of what is shown (overlap with disabled, confirm on a confirmed or disabled runbook, idle events, install, `run.start`'s clearance, which view each shows) | Fixed (§14.13.5, §14.13.6) |
| V12 | Info | The safety side is closed. Disable sets `Want` too, so recording must follow the operation | Fixed: decided by the operation; a test holds that the worker and children never write it |

The verification stopped after one pass.
