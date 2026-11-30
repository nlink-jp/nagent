**Title:** `gem-agent sessions` writes each session's first message to the terminal as it came

**Repository:** nlink-jp/gem-agent (found at 15071ef)

## What happens

`gem-agent sessions` lists each session with a preview of its first user message (`writeSessions`, `cmd/sessions.go:80`). The preview is the first line of that message, clipped (`firstLine`, `internal/session/session.go:816`); control characters are kept. The listing is written to `cmd.OutOrStdout()` as it is, because the inert streams (ADR-0093 §3) are wired only in the session itself (`inertStreams` in `runREPL`, `cmd/root.go:145`), not in the subcommands. A first message that holds an escape sequence — pasted text, or a `-p` prompt built from outside data — reaches the terminal when the sessions are listed: `\x1b]52;c;…\a` can set the clipboard, `\x1b[2J` clears the screen.

## Why this looks unintended

ADR-0093 makes outside text inert where it enters, at the terminal streams, so that no print site has to remember it. A subcommand that prints outside text is such a print site, and it is outside the streams.

## Asked

Please wire `inertStreams` for every subcommand too — for example as the root command's `PersistentPreRun`, which cobra runs before any subcommand (a subcommand that defines its own `PersistentPreRun` calls the same). A test can walk the command tree, run each command's nearest `PersistentPreRun` with a terminal stand-in, and check that an escape written to its output does not come out. nagent did this for the same finding.
