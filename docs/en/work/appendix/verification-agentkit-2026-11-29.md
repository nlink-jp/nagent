# Findings of the independent verification of the agentkit design (2026-11-29)

> Translated from the Japanese original ([verification-agentkit-2026-11-29.ja.md](../../../ja/work/appendix/verification-agentkit-2026-11-29.ja.md)), which is the record.

> Scope: agentkit-rfp.ja.md, architecture.ja.md, design.ja.md and development-plan.ja.md (all withdrawn)
> What was checked: (1) gaps and inconsistencies against the RFP, (2) the measured claims, recounted in the code, (3) whether anything goes against recorded lessons. Run once
> Versions measured: gem-agent 97eb24f, lagent 8c9ad65
> Use: material for nagent's Phase 1 (the coverage table and the settlement tables). The agentkit design was withdrawn, so the findings written here are not carried back into agentkit's documents

| # | Severity | Confidence | Finding | Basis |
|---|---|---|---|---|
| F1 | medium | confirmed | No design document deals with the "check that its role does not overlap with nlink-jp/pathguard" that RFP §3 asked for. pathguard has a list of credentials and `pathguard/workdir`, which overlap sandbox's credentialDirs and CredentialPath, and workdir | pathguard's README |
| F2 | medium | confirmed | Nothing puts the changes the operator can see (in S1, paths appear in lagent's reason text; in S2, writes that lagent stopped go through) on the breaking-change process | record feedback_breaking_changes |
| F3 | medium | confirmed | S9's "both let it through alike" is wrong. lagent recognises JSON that is not a verdict before denies() and does `continue`. So for a pair such as `deny` with a misspelled `decision`, gem-agent stops it while lagent notifies and lets it through. Bringing in lagent's behaviour would loosen gem-agent | lagent internal/hooks/hooks.go:298, 469 |
| F4 | medium | confirmed | The difference in the hooks that inject context (SessionStart, PromptSubmit) is not in the table. lagent notifies about JSON that is not a verdict and does not inject it. gem-agent injects `additionalContext`. lagent is the stricter | lagent hooks.go:428, gem-agent hooks.go:410 |
| F5 | medium | confirmed | S9 called gem-agent's behaviour "a safety hole", but it is documented as the specification. It applies only when the operator has placed a misspelled hook themselves | gem-agent ADR-0044 (the 2026-09-13 amendment), record feedback_audit_finding_check_spec_first |
| F6 | medium | confirmed | Removing the list of tool names leaves no replacement for the roles of the public functions built from that list (resolving the real path, redoing the judgment inside the process). gem-agent's `JudgesPath` and lagent's `PathJudged` also cover different sets | gem-agent agent/decision.go:105, agent.go:1724, lagent decision.go:98, knowledge development-process.md |
| F7 | medium | inferred | The tool property `Mutating` was made a fixed value, but today it is decided per call by `tool.MutatesFor(args)`. With "a tool not in the table is treated as mutating", a read tool left out of the table moves from Safe to Review | tools.go:87, 1909 |
| F8 | medium | inferred | The check of how environment variables are partitioned scans literals of `GEMAGENT_`. A name built like `p.Env("STATE_DIR")` is not caught, and the property that the build fails until a new variable is classified is lost | archtest/envpartition_test.go:41-66, knowledge security.md |
| F9 | low | confirmed | Two omissions from the table. In sandbox's LaneProfile, ApprovedCacheRoot and Added are in reverse order (the meaning is the same; the profile string differs). The reason text for risk's save_memory differs | gem-agent risk.go:192, lagent risk.go:198 |
| F10 | low | inferred | lagent has a model stage for shells in the write lane (lagent ADR-0032). Under S3's handling of "calls with no model stage", lagent's text may change | lagent agent/riskreview.go |
| F11 | low | confirmed | The counterpart of lagent's leftovers.go is in gem-agent's roots.go, not lane.go | gem-agent roots.go:160, 172 |
| F12 | low to medium | confirmed | There are 23 tests with the same name and different bodies (sandbox 11, risk 5, hooks 3, trustpin 3, skills 1). Example: lagent's TestCredentialReadsAreOperatorOnly checks path examples that gem-agent's version does not | — |
| F13 | low | confirmed | The merged table of llm types lacks gem-agent's `RetryEvent`, `SourceWebSearch`, `SourceWebFetch` and `WithSource`, and lagent's `Response.Truncated()` | — |
| F14 | low | confirmed | The archtest rules only lagent has, TestUnwrappedToolResultsAreOnlyTheSkillTool (tool results are nonce-wrapped, except skill's) and TestADRCitationsResolve, are not in the partition table | lagent archtest/unwrap_test.go |
| F15 | low | confirmed | memory calls `statedir.Root()`, but memory is not among the receivers of product values. Limits are already arguments of Load and Save | memory.go:51, 96, 169 |
| F16 | low | confirmed | Some steps have no completion criteria (settling area A's archtest table; area B's session and tools) | — |

## What the verifier checked and found right

- The table of per-product values covered every product-name string in the code.
- The 12 packages with zero differences outside comments (bounded, pathid, inert, approve, policy, repl, mcpfilter, statedir, workdir, instructions, ignore, trustpin).
- The settlement table's statements for S1, S2, S4–S8, S10 and S11.
- The list of tests only one side has, the number of archtest files, the items listed in the table of llm types, and the shape of `Backend`.
- That the plan has no step that changes other repositories (ADR-025).
