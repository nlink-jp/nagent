# Findings and handling of the independent verification of nagent's design (2026-11-30)

> Translated from the Japanese original ([verification-design-2026-11-30.ja.md](../../../ja/work/appendix/verification-design-2026-11-30.ja.md)), which is the record.

> Scope: architecture.ja.md, design.ja.md and development-plan.ja.md (drafts), and the RFP
> What was checked: (1) gaps and inconsistencies against the RFP and the operator's decisions, (2) the design's concrete claims, checked in the code, (3) whether anything goes against recorded lessons. Run once
> Handling: all 15 findings were taken. F1, F2, F3, F4 and F5 I checked in the code myself before taking them

| # | Severity | Finding | Handling |
|---|---|---|---|
| F1 | high | The assignment of uses differed from gem-agent. In gem-agent, risk and summary with no slot specified use the same as main (main's thinking level included), and librarian uses the same as risk (gem-agent `cmd/startup.go:716-755`). The design was about to change, without notice, the thinking level of a gem-agent operator's risk evaluation | Detailed design §2.1 and §2.2 and architecture §3.1 were corrected to gem-agent's rule. import copies gem-agent's use settings as they are |
| F2 | medium to high | The design said telemetry "does not include tool argument values", but gem-agent puts a clipped argument summary and purpose into `tool.call` (the specification of ADR-0035 §3) | Detailed design §6.2 and architecture §3.7 were corrected to gem-agent's rule, stating that clipped command lines remain in the local log |
| F3 | medium | `policy.toml` sits next to the configuration file, not in the state directory. The location of riskbook's project layer was also inaccurate | Detailed design §4.1 was corrected |
| F4 | medium | gem-agent's `[telemetry]` has a `backend` with three values, gcp, otlp-grpc and otlp-http, and also `insecure` and `headers_file`. The design's new shape would not be a superset | The outward destinations keep gem-agent's keys, and only `[telemetry.local]` is added (detailed design §6.1, §4.2) |
| F5 | medium | `approval.decision`'s `source` is already filled on every path. The vocabulary the design wrote differed from today's | Today's vocabulary is kept unchanged (detailed design §6.3) |
| F6 | medium | The count of tests with the same name and different bodies covered only area A, agent, session and llm, and left out the other packages | Counts are not copied in; a script builds the list (detailed design §7 item 1, development plan Phase 2 item 7) |
| F7 | low | The archtest rule TestADRCitationsResolve, which only lagent has, was missing | Added to detailed design §7 item 8 |
| F8 | medium | Using nagent with the old lagent's `LAGENT_API_KEY` still in the environment, that key reaches child processes | The older runtimes' own environment variables (fixed names) were also put in the list removed from child processes (detailed design §2.4) |
| F9 | medium | Whether `import --project` falls within the operator's decision. The list of exceptions for new features in Phase 2 was incomplete | Detailed design §4.4 records that the wording of the option the operator chose included "show the import steps". The exception list in architecture §5 was corrected |
| F10 | low to medium | The GCS role is not settled. Which use's kind decides the built-in web tools is not written | For the GCS role, a step to confirm it on real infrastructure was added to development plan Phase 2 (8a). The web tools are written in detailed design §3.3 (web_search is main, web_fetch is summary) |
| F11 | low | `mcp_load` is registered in gem-agent's on-request too | The sentence in detailed design §5.2 was corrected |
| F12 | low | `checkRiskModel` is not in openai.go but in lagent `cmd/risktier.go` | Detailed design §3.3 was corrected |
| F13 | low | gem-agent's configuration file does not accept `thinking = "default"`. The `none` that import copies collides with the guidance to redirect to Vertex | Detailed design §2.3 states that the vocabulary is widened. The guidance now also says to rewrite `none` (§2.2) |
| F14 | low | `*_STATE_DIR` and `*_MCP_STDERR` are not in the environment-variable table. gem-usage-lens reads its sibling tools' STATE_DIR | Added to detailed design §2.4, and to the development plan's "Dependencies" |
| F15 | low | For Phase 3's measurement of the evaluators, a cost estimate is not among the completion criteria | Added to development plan Phase 3 item 3 |

The verifier also found that RFP §1's "lagent only: `--version`" was wrong (cobra adds `--version` to both). The RFP's table was corrected.

## Second pass (the corrected parts only, 2026-11-30)

No high-severity findings; 8 findings. Verification stops here (development plan Phase 1 item 2).

| # | Severity | Finding | Handling |
|---|---|---|---|
| N1 | medium | librarian's default (the same as risk) contradicts RFP §2's "the main model's profile if not specified" | The design follows gem-agent, so the RFP's wording was corrected to gem-agent's assignment rule |
| N2 | medium | F4's fix made the outward destination a single one, which does not match the RFP's "enable each destination on its own". How Cloud Logging's project is obtained was missing | Back to a per-destination table, with the keys F4 named (protocol, insecure, headers_file). How project is looked for was decided (detailed design §6.1) |
| N3 | medium | F8's fix (removing the old environment variables from child processes) goes against gem-agent ADR-0087's "only your own namespace may be removed" and against the plan's completion criteria. Variables that gem-agent or gem-usage-lens under nagent need would no longer reach them | Withdrawn. Replaced by the `unset` list in the migration guide and import's notice (names only) (detailed design §2.4) |
| N4 | low | The vocabulary of thinking levels differs between the architecture and the detailed design | Architecture §3.1 was corrected |
| N5 | low | The list of `source` values includes `allowlist`, which never appears in telemetry | Detailed design §6.3 was corrected |
| N6 | low | It said "counts are not copied in" and yet wrote counts. The RFP's "23 tests" reads as a total | The counts were removed. The RFP's sentence was changed to "23 in area A alone" |
| N7 | low | For a use with only `backend` written, a Gemini model name could be sent to an OpenAI-compatible server | `name` is required when the use points to a profile of a different kind (detailed design §2.2) |
| N8 | low | A misspelled path, and how the variable gem-usage-lens reads was written | Fixed |
