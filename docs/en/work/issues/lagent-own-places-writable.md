**Title:** Under auto-approval, a session whose project contains ~/.config/lagent can rewrite lagent's own configuration and state

**Repository:** nlink-jp/lagent (found at 414e0fe)

## What happens

The project directory of an interactive session is judged only by `broadRoot` (`cmd/trust.go:23`), which refuses `/`, the home directory and its ancestors. Nothing compares the project with lagent's configuration home (`~/.config/lagent`) or its state directory (`~/.local/state/lagent`). `RefuseRoot` (`internal/sandbox/roots.go`) knows both, but it judges only directories added with `--add-dir`, `/add-dir` or `request_directory`.

So when lagent is started in `~/.config` (a common dotfiles repository), in `~/.config/lagent` itself, or in `~/.local`, its own places lie inside the project:

- The write lane's profile allows the whole project (`LaneProfile`, `internal/sandbox/lane.go`); `PersistentFiles` names project files such as `AGENTS.md` and `.mcp.json`, not the global configuration. A write-lane shell command can rewrite `config.toml`.
- `risk.Classify` judges `write_file` / `edit_file` on `lagent/config.toml` as an ordinary edit inside the project (Safe), because `persistentTarget` checks project-relative names only. Under auto-approval it runs without asking.

In the ordinary interactive mode each such write is still asked, and starting there and approving it is the operator's choice. The gap is under auto-approval (`--auto`), and after a tool was allowed with `a` or `p`: then these writes run without asking. A project's `AGENTS.md` and `.mcp.json` are OperatorOnly for exactly this reason (the ADR-0072 rule `persistentTarget` in `internal/risk/risk.go` cites), even in auto mode; the global configuration and the state directory are left out of that rule when the project contains them.

The global `config.toml` holds hooks and MCP servers' commands, which run outside the sandbox at the next start; the state directory holds memory and session transcripts that later sessions read. A page or file that steers the model can therefore plant a hook or an MCP command that runs unconfined in the next session.

Confirmed by reading the code. nagent shares this code; there, a write-lane command in such a project wrote the configuration (and could hard-link it into the project and write through the link) until the fix below.

## Asked

Please treat the configuration home, the state directory and the configuration file in use as protected places, whatever the project contains: deny writes under them in the write and read lanes (a `subpath` deny, plus a `literal` deny on each of their ancestors inside a writable root, so a parent cannot be moved away and back), re-allow the session's own work directory if it lies in the state directory, and make a file tool's write there OperatorOnly. On macOS the kernel then also refuses a case variant of a place not yet created and a hard link to a file in it (measured in nagent).

Links need two more things, both measured in nagent:

- A place reached through a link — a dotfiles layout where `~/.config/lagent` is a link to `~/dotfiles/lagent` — needs the link itself protected. A `subpath` deny on the target does not stop a write-lane command in `~/.config` from replacing the link with a directory of its own, which the next start then reads. Deny each link entry on the way to a place with a `literal` deny, and build the places from the names as lagent reads them, before resolving links (a state directory or a `--config` file that is itself a link too).
- An entry directly inside the configuration home or the state directory that is a link elsewhere (the per-file links a dotfiles manager makes, `config.toml` or `skills`) leads out of the place's `subpath`: treat each such link, and what it leads to, as a place of its own.

A file tool's write also needs to be judged again where it lands, or a directory swapped for a link after the decision moves it into a place; that is a separate issue (the write after a swap). nagent did all of this as its design §12.7 (G1).
