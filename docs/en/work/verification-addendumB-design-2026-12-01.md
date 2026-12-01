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
