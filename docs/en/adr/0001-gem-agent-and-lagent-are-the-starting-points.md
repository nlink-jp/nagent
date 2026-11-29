# ADR-0001: gem-agent and lagent are the starting points, pinned by commit

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-11-30 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | The approved RFP and design (docs/en/nagent-rfp.md, architecture.md, design.md): nagent merges gem-agent and lagent into one superset runtime, and the first code cannot be brought over until its relationship to them is fixed |

## Context

nagent is one agent runtime that does what gem-agent (Vertex AI Gemini) and lagent (local LLMs over an OpenAI-compatible API) do today, and then adds a resident digital worker (RFP §1). The two runtimes share a design and most of their code: lagent's packages were ported from gem-agent with their source commits recorded (lagent ADR-0001), and since then a fix in one has reached the other only by hand. lagent fixed the credential note lost at the output cap in e6e8f47 on 2026-09-13, and gem-agent never received it.

Three shapes were weighed during planning (RFP Discussion Log):

1. **A shared library** (agentkit) both runtimes import. Withdrawn: a runtime that does not raise the library's version does not receive the fix, which is the same failure in a new place.
2. **gem-agent v1.0.0 and lagent v1.0.0** developed together. Set aside: the contents become something else, so carrying the old names means little.
3. **A new product** whose first code is moved from both, in one module.

## Decision

nagent is a new repository and one Go module. gem-agent and lagent are **starting points, not upstreams**.

- The sources are pinned to the commits the design measured: gem-agent **97eb24f** (v0.110.1) and lagent **8c9ad65**.
- gem-agent is the base. Where the two behave differently, gem-agent's behaviour is kept (the operator's decision, 2026-11-29 and 2026-11-30), with the exceptions the design names: features only lagent has, lagent's measured improvements to the text the model sees, the defects found while comparing them, and what the backends themselves require (design §5).
- A package brought over records, in its doc comment, the repository and commit it came from. A reference to an ADR of another repository names that repository ("gem-agent ADR-0073"); the archtest that lagent carries for this (TestADRCitationsResolve) comes over with it (design §7 item 8).
- Nothing here follows later changes in gem-agent or lagent automatically. Safety fixes made in them while nagent is being built are tracked in `docs/work/upstream-fixes.ja.md`, each marked as taken in or not (development plan, "Dependencies").

## Consequences

- Shared code lives under `internal/`, so a safety fix reaches every backend in one commit and one release.
- The older runtimes keep their own repositories, records and releases. Archiving them, amending their records (gem-agent's one-backend charter, lagent ADR-0001) and fixing their defects are their own work (ADR-025); nagent files issues only when the operator has checked the wording.
- Until gem-agent and lagent are archived, a fix may land in one of them after the base commit. The upstream-fixes list is how such a fix is not lost a second time.

## Alternatives considered

- **Shared library (agentkit)** — withdrawn, for the version-bump path above.
- **v1.0.0 of both runtimes** — set aside, for the naming reason above.
- **Track gem-agent as an upstream** — rejected: nagent's behaviour diverges by design (backend profiles, the merged settlements), so merging later gem-agent changes would mean re-deciding each one; a list of safety fixes to take in is the part of tracking that matters.

## References

- RFP: `docs/en/nagent-rfp.md`
- Design: `docs/en/architecture.md`, `docs/en/design.md`, `docs/en/development-plan.md`
- lagent ADR-0001 (the same shape, for lagent's relationship to gem-agent)
