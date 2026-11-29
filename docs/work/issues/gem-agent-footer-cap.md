**Title:** search_files / list_tree lose the credential-skip footer when the output cap is hit

**Repository:** nlink-jp/gem-agent (found at 97eb24f)

## What happens

`search_files` and `list_tree` append their footers to the body and then truncate the whole result to `OutputCap` (20,000 bytes) — `internal/tools/nav.go:279` and `:522`. The footers carry the match summary, the cut lines, the ignore tally and the credential-skip line. A search capped at 200 shown lines, or a tree at 800 entries, can exceed the cap, and then the footers are the part that is cut. The model reads a capped result as complete, and loses "credential files: N skipped" — the false negative ADR-0085 §2 exists to prevent.

## Evidence

lagent, which ported these tools from gem-agent, found and fixed the same defect on 2026-09-13 in e6e8f47 ("fix(tools): the footers of search_files and list_tree ride after the output cap", found in an independent review). The fix was not carried back to gem-agent; both repositories have `OutputCap = 20_000`.

## Proposed change

Port lagent e6e8f47: truncate the body only, and append the footers after it (the shape `read_file` already uses for its window note). Sort the credential tally's names so the footer reads the same between runs. Port its test `TestFootersSurviveTheOutputCap`, which builds a 60-file search and an 18×50-entry tree past the cap and checks that both keep their footers.
