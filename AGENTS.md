# AGENTS.md — nagent

An agent runtime for macOS that merges gem-agent (Vertex AI Gemini) and
lagent (local LLMs over an OpenAI-compatible API) into one superset product,
and later adds a resident digital worker. The approved design is being
implemented step by step (`docs/en/development-plan.md`); `git log` and the
CHANGELOG say which step is done.

- **Module:** `github.com/nlink-jp/nagent`
- **Series:** lab-series while it reaches parity; promoted to cli-series
  after Phase 2 (RFP §6).
- **Spec:** `docs/en/nagent-rfp.md` / `docs/ja/nagent-rfp.ja.md` (canonical)
- **Docs entry point:** `docs/en/INDEX.md` / `docs/ja/INDEX.ja.md`
- **Starting points:** gem-agent 97eb24f and lagent 8c9ad65 (ADR-0001)

## Build / test

- `make build` — builds `dist/nagent` (never `go build` directly)
- `make test` — `go test ./...`
- `make check` — vet, lint, test, docs-check, gate-check, build
- `make vuln` — govulncheck (needs the network; `make package` runs it first)
- `make package` / `make verify-release` — the notarized darwin-arm64 zip and
  its gate

## Structure

```
main.go               calls cmd.Execute(version)
cmd/                  the command line (Phase 2 step 1: --version only)
internal/             private packages (filled from gem-agent in Phase 2 step 2)
scripts/              signing, notarization, release gate, Homebrew, docs check
docs/en, docs/ja      RFP, design documents, ADRs (an en/ja mirror)
docs/work/            Japanese-only working material: coverage table,
                      settlement tables, verification records, issue drafts,
                      the list of upstream safety fixes
```

## Gotchas

- Behaviour differences between gem-agent and lagent are already settled in
  design §5 and the tables in `docs/work/appendix/`. Do not re-decide one
  while moving code; if a case is not covered, it is a design question.
- `docs/work/appendix/tools/` holds the comparison scripts used to build the
  tables. Each has its own `go.mod`, so `go test ./...` here does not build
  them.
- The concept-coverage part of `scripts/docs-mirror-check.sh` is removed until
  gem-agent's packages and reference documents arrive (Phase 2 step 2).
- Changing gem-agent, lagent or any other repository from this one is out of
  bounds (ADR-025); write an issue draft in `docs/work/issues/` instead.
