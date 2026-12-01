# v0.4.0 pre-release independent verification: findings and their handling (2026-12-01)

> Scope: from v0.3.3 to the implementation and documents of step 2b (making and managing runbooks from the TUI, design §12; 636c645). The fixes start at 1458f41
> Checked against: design §12 (approved; §12.13 the details settled in the implementation), RFP addendum A
> Method: an independent verifier per pass, one run each (ADR-029). The verifier only read; to measure, it put tests in a temporary directory of its own and added them with `go test -overlay`. Findings were triaged before fixing, never applied automatically
> Handling: each fixed finding got a test that fails when the fix is removed, and removing it was seen to fail (a removal that does not build, or does not change the behaviour, was not counted, and was remade in a form that means something)

## Pass 1 (the whole diff, v0.3.3 to 636c645; one verifier; no high)

No path writes the runbook set without the operator's "Save" (only save and change write, each only when the question only the operator answers is answered "Save"; auto-approval, the allowlist and policies do not reach that question).

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | medium (measured) | In a hand-written head, an `enabled =` line inside a multi-line string made disabling rewrite the string and report the runbook disabled while it kept running | Fixed: the text edit skips multi-line strings, and the result as loaded must be what was asked, or it is refused (a9695b9) |
| 2 | medium (measured and inferred) | Anything that can read `.lock` can hold a lock on it, and loads and saves waited without end; the worker waited holding its dispatcher's lock, so its steps, the awake cap and the heartbeat stopped | Fixed: the lock is waited on for at most 5 seconds; a load that gives up fails (the worker keeps its set), a save writes nothing; the worker reads outside its dispatcher's lock (1458f41) |
| 3 | medium (code read) | The save question took one digit, so a "2" typed into the input box could save | Fixed: the save and change questions take, in the TUI, only the arrows and Enter (081fe00) |
| 4 | medium to low (measured) | A body line padded to the terminal's edge with U+2800 wrapped in the terminal, its second row starting at column 0 without `│ `; the unbounded description could do the same inside the summary | Fixed: every rendered line is folded below the terminal's width before it is shown, a body or diff continuation keeping `│ `; the description is clipped (ff280aa) |
| 5 | low (measured) | A CRLF file, and one saying `enabled = true`, did not return to their bytes after disable then enable | Fixed: line endings are kept; `enabled = true`'s handling is written in the manual and the design (the safe side: back to review) (a9695b9) |
| 6 | low (measured) | The time was read before the lock, so two saves at once could list earlier versions in the wrong order | Fixed: a version is named after the newest kept (7c347c5) |
| 7 | low | A save after the listing makes `/runbook restore`'s number name another version | Fixed: the listing and restore name each version by number and hash head (729f8a1) |
| 8 | low | In a new set, a failed `set.toml` write after the runbook's left a set that did not load while saying nothing was written | Fixed: `set.toml` is written first (7c347c5) |
| 9 | low (inferred) | `propose_runbook`'s errors let the model learn whether any path exists, its owner and kernel name, and bring up an access dialog for a protected folder | Not a vulnerability; not fixed (decided by the user): the read-lane shell learns the same without approval, and the dialog is a nuisance. Written in design §12.13 |
| 10 | low | Missing tests: G8's wiring, the once-per-message wiring, copying the earlier version before replacing, SetEnabled's edges, G3's network | Added: the wiring pinned by source tests, the order by failing the copy, the edges with multi-line strings, CRLF and `enabled = true`. G3's network is held by internal/sandbox's existing tests (the profile and a real connection) |

## Removal checks

Over 120 removals were tried across step 2b's implementation and its fixes, and every one was caught. Those not caught at first had their tests strengthened: the fingerprint's MCP part, the intake for a disabled runbook, the tools and lane handed to the spec, the draft's round trip, the doubled cap check (made one), pruning `.history`, comparing `set.toml`, the feeds section, quoting arguments, the `/worker` rows. A removal that did not change the behaviour (the continuation mark: both branches used the same value) was remade in a form that means something. A removal made to wait an hour timed the whole check out; the removal left in the file was put back by hand, and it was checked again with a short wait (the mutation tool now bounds each test run).
