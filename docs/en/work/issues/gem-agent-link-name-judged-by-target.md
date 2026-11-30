**Title:** Under auto-approval, an AGENTS.md (or .claude file) kept as a link to an ordinary project file can be rewritten without asking

**Repository:** nlink-jp/gem-agent (found at 1cbbb21)

## What happens

`decide` judges `write_file` and `edit_file` on the path with links resolved (`withRealPaths`, so a link named `notes.md` pointing at `AGENTS.md` is judged as `AGENTS.md`). The reverse is not judged: when the name itself is one only the operator may write — `AGENTS.md`, `CLAUDE.md`, `.claude/settings.json` — and it is kept as a link to an ordinary project file, the call is judged as that ordinary file (Safe). `replaceFile` then writes a new file and renames it over the name, so the link is replaced and the guarded name now holds what the model wrote.

Under auto-approval (`--auto`), or after the tool was allowed with `a` or `p`, this runs without asking. In the ordinary mode it is asked, as an ordinary edit. A `.claude/settings.json` written this way can carry hooks that run outside the sandbox; an `AGENTS.md` steers every later session.

Confirmed by reading the code: the judgment is the same as nagent's before its fix. In nagent, `AGENTS.md`, `.claude/settings.json` and a runbook kept as links to `docs/guide.md` were each judged Safe (measured).

## Asked

Please judge the name a write replaces as well as where a link there leads, and keep the stricter verdict. nagent's fix: the name with its directory resolved (the last component as written) is classified too, and the stricter of the two verdicts stands.
