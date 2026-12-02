# Development plan: nagent

> Date: 2026-11-30
> Status: Approved (2026-11-30)
> Parents: [nagent-rfp.md](nagent-rfp.md), [architecture.md](architecture.md), [design.md](design.md)

Every step of this plan completes inside the nagent repository (ADR-025). Other repositories' work is under "Dependencies" at the end. Each step ends with `make check` (tests, vet, archtest) passing, and each step is a small typed commit.

## Phase 1: Design

1. Put the RFP, architecture, detailed design and development plan (English and Japanese) in place, with the appendices (coverage table, settlement tables).
   - Completion: all four documents exist in both languages, and the appendices' rebuild steps run.
2. Run one independent pass.
   - Its questions are limited to: "Is anything missing or inconsistent against the RFP? Are the detailed design's claims right against the appendix tables and the code? Does anything go against the organization's recorded lessons?"
   - Findings are triaged here, never applied automatically. A second pass runs only if findings changed the design, and only over what changed.
   - Completion: every finding has a decision to take it or not, with the reason.
3. Put the three issue drafts (design §8) in `docs/en/work/issues/`.
   - Completion: the drafts exist (they are filed only after the operator has checked the wording).
4. Get the operator's approval.
   - Completion: the four design documents are approved.

## Phase 2: Core (reaching functional parity)

1. **Scaffold**: create `_wip/nagent` from CONVENTIONS' Phase 2 templates (go.mod, Makefile, README, AGENTS.md, CHANGELOG, LICENSE, ADR-0001).
   - Completion: `make build` and `make check` pass on empty code, and CONVENTIONS' scaffold checklist (Go structure and documentation) holds. check-org.sh examines only repositories registered in an umbrella and never looks at `_wip/`, so it is run in Phase 2 step 12, after registration in lab-series (corrected 2026-11-30, when step 1 was done).
2. **Move gem-agent over**: move gem-agent 97eb24f's `cmd/` and `internal/`, renaming product-specific values to `nagent`. Also move the operator documents (the manual and eight reference documents, English and Japanese), the configuration samples (`config.example.toml`, `nagent.example.project.toml`, `mcp.example.json`) and the development tools (`tools/`: labels and the terminal probes) (2026-11-30, the operator's decision when step 2 began, because some gem-agent tests read the reference documents). drill and promotion are gem-agent's records and are not moved. ADR references in comments and documents are qualified with `gem-agent`.
   - Completion:
     - Every gem-agent test passes (with product names rewritten).
     - The characterization test passes on kind=vertex.
     - No non-test code contains the strings `gem-agent` or `GEMAGENT_`, except the list of protected configuration files and import's read paths.
3. **Backend profiles**: build `internal/backend`, the `[backend.*]` and `[model.*]` configuration, what each input in §2.4 sets, and the display in §2.5.
   - Completion: the tests in design §7 item 5 pass.
4. **Add kind=openai**: move lagent's `internal/llm/openai.go`. Merge the types in §3.1, implement ArgsError as in §3.2, and keep the stall warning on kind=openai as in §3.3.
   - Completion:
     - Every lagent llm test passes.
     - The characterization test passes on kind=openai.
     - The ArgsError test passes.
5. **Add what only lagent has, and the text improvements**: the settlement tables' "additions"; the three text improvements in design §5.3 (pointing to request_directory, telling the model about a reference that could not be attached, images without `@`); `/remember` and `/forget`.
   - Completion:
     - The corresponding lagent tests pass.
     - Each row of §5.3 has a test that pins its settlement.
6. **Fix the defects**: the three in design §5.4.
   - Completion: each has a test that fails before the fix and passes after.
7. **Reconcile the tests**: design §7 item 1. Make what only lagent's bodies checked into separately named tests, and list the tests not moved.
   - Completion:
     - Every test with the same name and different bodies has a recorded decision. The full list is built by the script in design §7 item 1.
     - Each test not moved refers to its settlement-table row.
8. **Import and the notice for old projects**: design §4.
   - Completion: the tests in design §7 item 6 pass. Run on real gem-agent and lagent configurations with `--dry-run`, the list matches §4.2.
8a. **Confirm the GCS permission**: confirm on real infrastructure the role the GCS attachment relay needs, and write it in the README and in the RFP §5 row (RFP §5 said "fixed in the design"). gem-agent's documents name no role, so it is not written from guesswork.
   - Completion: with the least role, both the upload and Vertex's read are confirmed to work.
9. **Telemetry**: design §6 (the local log and Phase 2's events).
   - Completion: the tests in design §7 item 7 pass.
10. **The coverage-table test**: design §7 item 3.
    - Completion: all 324 rows of the coverage table hold in nagent's code as their "handling in nagent" says, and the test passes.
11. **Pre-release verification**: one independent pass over the whole diff, and one more over the diff of the fixes only (ADR-029).
    - Completion: every finding has a decision to take it or not, with the reason.
12. **Release v0.1.0**: in lab-series; sign and notarize; publish to the tap and the umbrella.
    - Completion: every item of the release checklist.
13. **Use in earnest**: the operator uses it for real. The operator decides the period and the bar for judging that it can replace the older runtimes.

**Phase 2's completion criteria** (RFP §4):

- Every row of the coverage table is filled (the test in Phase 2 step 10).
- Both runtimes' existing tests pass in nagent (Phase 2 steps 2, 4 and 7).
- The characterization test passes on profiles of both kinds.
- The operator has used it in earnest and judges that it can take the older runtimes' place.

At the end of this phase come the decisions on promotion to cli-series and on archiving the two older runtimes.

## Phase 3: The digital worker

Each step begins by adding its detailed design, running one independent pass over it and getting it approved, before any code. Each step's release is preceded by independent verification (two passes). Each step adds its own telemetry events in the same step.

1. **Resident process, scheduler and triggers**
   - First, measure on real hardware: starting and restarting a launchd LaunchAgent, sleep, TCC prompts while nobody is there, and the keychain with and without a logged-in user.
   - Completion:
     - The measurements are in the added design.
     - `nagent worker status|pause|resume|stop` works from every state, confirmed by tests and on real hardware.
2. **The runbook set and the ledger**
   - Completion:
     - The runtime enforces a runbook's head declarations: undeclared tools cannot be used, and a runbook set without a budget does not start.
     - A test confirms that each task runs in a new child process.
     - The state triggers (when it goes idle, when the ledger reaches a state) are added to step 1's scheduler (design §10.1, decision P4).
2b. **Creating and managing runbooks from the TUI** (RFP addendum A, design §12)
   - First, as v0.3.2, fix and release §12.7's "protected places" (refusing the model's writes to the runbook set, configuration and state directories) (decision Q12-5; a defect already in step 2). Completion: tests and the real sandbox show that when the project holds them, the file tools become `OperatorOnly` and a write-lane shell cannot write there.
   - Completion criteria:
     - Tests show that a runbook made in conversation is written to the runbook set only on the operator's approval, and that the approval question cannot be answered by auto-approval, a standing allowlist or a policy.
     - Tests show that turning "what it can do" into tool names gives the same result as step 2's checks of the declaration.
     - The ledger's review and runbook management work from the TUI.
     - Step 2's hand-written runbooks run unchanged.
3. **Multi-view intake evaluation**
   - Build a test corpus of attack examples, and choose the evaluators' model by measurement.
   - The measurement calls paid models repeatedly. Before running it, estimate the number of calls and the cost, tell the operator, and get agreement (the organization's lesson: estimate before running a measurement that calls paid models repeatedly).
   - Completion:
     - The per-viewpoint evaluators and the "one rejection rejects" combination exist, and an evaluator that does not answer also rejects.
     - The verdicts on the attack examples are recorded per viewpoint and per model.
     - Whether several viewpoints fail together on the same example has been checked.
4. **Budget, circuit breaker and notifications**
   - Completion:
     - It stops when the daily budget is exceeded.
     - It stops when refusals or failures keep coming.
     - It notifies that it stopped.
     - Each of these is confirmed by tests.

Each step's release raises the version (v0.2.0 onward).

## Phase 4: Release

1. Write the README (English and Japanese), AGENTS.md and CHANGELOG.
2. Write the migration guide: `nagent import`, the configuration mapping, what happens to old transcripts, the change lists in design §5.2 and §5.3, and the renamed child-process environment variables.
3. Plan the notice to the third-party user (the organization's breaking-change process: operator confirmation → compatibility plan → implementation).
4. Publish to the org profile and the site catalogue, and feed back to knowledge.
5. Pass check-org.sh.

## Not part of this plan (dependencies)

Under ADR-025, the following are not done as nagent's work.

| Party | What | When |
|---|---|---|
| lagent | issue: ArgsError is not read by the executor (design §8 item 1) | after Phase 1's approval, once the operator has checked the wording |
| gem-agent | issue: the credential note disappears at the output cap (§8 item 2) | as above |
| gem-agent | issue: auto-compaction switched off by failures does not come back (§8 item 3) | as above |
| gem-agent, lagent | archiving, the migration notice, amending their records (gem-agent's charter, lagent ADR-0001) | after the decision at the end of Phase 2 |
| gem-usage-lens, agent-report | reading nagent's transcripts and usage records (the fields in design §6.3); the state-directory variable becoming `NAGENT_STATE_DIR` (gem-usage-lens reads `GEMAGENT_STATE_DIR` today) | after Phase 2's v0.1.0 |
| gem-usage-lens | reading the intake evaluation's usage records (source `intake`; design §15.7) apart | after step 3's release |
| `.github` | whether the organization keeps its own record (an ADR) | the operator's decision |

Safety fixes made in the older runtimes during development are tracked in `docs/en/work/upstream-fixes.md`, recording whether nagent has taken each one in. The base commits are gem-agent 97eb24f and lagent 8c9ad65.
