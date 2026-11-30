# CLAUDE.md — nagent

Project-specific rules for AI agents. Org rules: nlink-jp/.github CONVENTIONS.md.

## Canonical specification

- The RFP (`docs/{en,ja}/nagent-rfp*.md`) is the canonical spec, and the
  approved design (`architecture`, `design`, `development-plan`) says how it
  is built. Implementation is judged against the design; a change outside it
  is a design change, raised with the operator before any code (ADR-029).
- Non-obvious design decisions get an ADR in `docs/{en,ja}/adr/` (four-digit,
  `Binds: nagent`) **before** implementation.
- gem-agent and lagent are starting points, not upstreams (ADR-0001). Code
  comes over from the pinned commits (gem-agent 97eb24f, lagent 8c9ad65); a
  package brought over names its source repository and commit in its doc
  comment. Where they differ, the settlement in design §5 decides — never
  re-decide a difference while moving code.
- Never change gem-agent, lagent or any other repository from here (ADR-025).
  A defect found in them goes into an issue draft in `docs/en/work/issues/`
  (its Japanese in `docs/ja/work/issues/`),
  filed only after the operator has checked the wording.

## Build & test

- `make build` only — never `go build` directly (outputs to `dist/`).
- Tests are mandatory and written with the implementation.
- `make check` gates on vet, the linter, the tests, the docs checks and the
  release-gate self-test.
- macOS-only by design (sandbox-exec). Do not add linux/windows build targets
  (gem-agent ADR-0115).

## Implementation rules

- Vertex AI via `google.golang.org/genai`; OpenAI-compatible servers via the
  standard library's `net/http` (lagent's approach). No OpenAI SDK and no
  community client library (org supply-chain policy).
- Model names, base URLs and context windows are config-driven — never
  hardcoded.
- Untrusted data (tool output, file contents, ingested tasks) is wrapped with
  nlk/guard nonce-tagged XML before entering the prompt; defensive
  instructions sit at the top of the system prompt.
- No secrets or environment-specific values (GCP project IDs, SA emails) in
  code, docs, or tests — placeholders only.
- Consult `nlink-jp/knowledge` docs (llm-integration, security,
  config-and-io, mcp-server-design) before implementing in those domains.

## Docs

- README.md / README.ja.md and docs/{en,ja} stay in sync in the same commit.
- English docs carry no language suffix; Japanese docs use `.ja.md`.
- The working material (coverage table, settlement tables, test
  reconciliation, verification records, issue drafts, upstream fixes) is in
  `docs/{en,ja}/work/` and is a mirror pair like every other document. The
  Japanese is the record — the issue drafts excepted, whose English is the
  text as filed — and the other language is updated in the same commit.
  The scripts that built the tables are in `tools/work/`.
- `make docs-check` enforces the mirror, the ADR index, and identifier parity
  across each en/ja pair.
