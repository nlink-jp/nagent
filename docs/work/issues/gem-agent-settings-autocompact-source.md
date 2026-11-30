**Title:** /settings credits the configuration for auto_compact after the runtime switched it off

**Repository:** nlink-jp/gem-agent (found at 97eb24f; still there at 0b5de93, which the line numbers below refer to)

## What happens

After repeated compaction failures the runtime switches automatic compaction off (`giveUpAutoCompact`, `internal/agent/compact.go:262`). The `agent.auto_compact` row of `/settings` then shows `false`, but its source column still names where the configured value came from, such as `config.toml` or `default` (`cmd/settings.go:247-248`). The row reads as if the configuration said `false`, while the file says `true` or says nothing.

The row takes its source from `settingSource`, which knows only the panel's own edits (`sessionEdits`). The rows for `agent.auto_approve`, `agent.read_only` and `agent.read_only_auto` use `liveSource` instead (`cmd/settings.go:245`, `256`, `259`). `liveSource` compares the live value with the one the panel read at startup (`startValues`) and answers `session` when the two differ.

## Why this looks unintended

The comment on `startValues` (`cmd/settings.go:60-66`) describes the same mistake for the ceiling: a value moved outside the panel was shown with its startup provenance, "a live "true" attributed to a config.toml that says false". `liveSource` was the fix, but `agent.auto_compact` is also a value the runtime can move, and it was left on `settingSource`.

lagent, ported from gem-agent, pins this case in `TestSettingsCompactionRows` (`cmd/settings_test.go:379-388` at lagent 8c9ad65): a runtime switch-off reads `session`.

## Asked

Please give `agent.auto_compact` the same treatment as the ceiling rows: record its value in `startValues` and take the row's source from `liveSource`. A test that switches automatic compaction off through the runtime and not the panel would pin it: the row shows `false` with the source `session`.
