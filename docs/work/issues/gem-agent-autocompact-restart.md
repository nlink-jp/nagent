**Title:** Auto-compaction switched off after repeated failures stays off after /clear and in new sessions

**Repository:** nlink-jp/gem-agent (found at 97eb24f)

## What happens

After `maxCompactFailures` consecutive compaction failures, `maybeAutoCompact` turns auto-compaction off with `SetAutoCompact(false)` (`internal/agent/compact.go:256`). Neither `/clear` (`Reset`) nor a new session (`Restart`) turns it back on. `Restart` clears the failure count (`internal/agent/agent.go:477`) but leaves the switch off; `Reset` keeps both. From then on, a session the operator starts fresh runs without automatic compaction, while the configuration still says it is on.

## Why this looks unintended

The comment on `Restart` (`internal/agent/agent.go:459-470`, review round 4) says that what belongs to the session that ends is dropped, naming "the compaction failure count and its one-time warning". The count is dropped, but the switch those failures turned off is carried into the new session, which contradicts that. lagent, ported from gem-agent, restores the configured value on `/clear` and in a new session (`internal/agent/agent.go:466`) and clears the count, and pins this in `TestAutoCompactGivesUpAfterRepeatedFailures` (`internal/agent/compact_test.go:435`).

## Asked

Please confirm whether ADR-0006 intends the switch to stay off for the rest of the process. If it does not, restore `[agent].auto_compact` and clear the failure count on `/clear` and when a new session starts, as lagent does.
