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

## On the real machine (after pass 1's fixes, the c77707b development build, with the user's consent)

The development build ran as the launchd worker, and the TUI was driven inside tmux on the local model (google/gemma-4-26b-a4b, auto-approval on).

- Asked in conversation, the model read `runbook_options` and drafted with `propose_runbook` (the first draft lacked the completion criteria and was refused; the second was numbered). Asked to use `save_runbook`, it brought up the plain rendering and the question with "Do not save" the default — with auto-approval on. A "2" did not answer it; the arrows and Enter saved.
- After the save, "The worker runs the new set" (the heartbeat's fingerprint matched). The runbook was scheduled for 16:37; the worker started its child then, which ended in 27 seconds with notes.txt's first line as its result. The child ran on the default configuration's paid model (once, with the user's consent).
- On the `/worker` screen, disabling from the confirmation row removed the next schedule and kept the earlier version in `.history`; enabling from the screen went on to `/runbook enable`'s rendering and question, and the fingerprint returned to what it was. `/runbook history` named the versions by hash head.
- Found and fixed there: a worker started without a set kept saying "the runbook set is not in use" after it loaded one (a step 2 defect; 1cd9c73); a runbook's row on the `/worker` screen was cut at the screen's width and lost its state; a question no digit answers numbered its choices (5ad9e04).
- Cleaned up: the worker was installed again from Homebrew, and the runbook set and the check's project were removed by full path, one by one. The ledger entry and the run's and sessions' records stay in the state directory and go after their set days.
- The user's point: a worker's child runs only on the default configuration's (`config.toml`) model, so a conversation on the local model still leads to unattended runs on a paid one. The specification needs another look (left as an item outside step 2b).

## Pass 2 (the fixes' diff, 636c645 to 305c728; one verifier; no high)

Most fixes closed their findings; the verifier itself saw the tests fail with nine of the fixes removed.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | medium (measured; a regression) | Pass 1's fix answered "already enabled" for a runbook whose head says `enabled = false # paused` or uses tabs, so it could not be enabled again | Fixed: "already" is what loading says, and a head the edit cannot change is refused as unsafe (35242dd) |
| 2 | low to medium | A worker locked out of its set at start, with no set to keep, ran nothing until a reload was asked for | Fixed: in that case alone it tries again every 30 seconds (5969f03) |
| 3 | low | A plan took a set it could not read for the lock as no set, and rendered short | Fixed: no plan is made from a set not read for a reason other than absence or faults (35242dd) |
| 4 | low (measured) | Below 22 columns the rendering was not folded | Fixed: folded down to 6 cells (d1758d9) |
| 5 | low (inferred) | A set on a volume without flock no longer loaded | Fixed: a reader reads unlocked there, as before (8fa73b0) |
| 6 | low | Restore read the version once for its mark and once for the plan | Fixed: the mark comes from the bytes the plan read (8fa73b0). The race between two reads cannot be reproduced in a test, so no removal checks it |
| 7 | low (documents) | The design said only a server's description is clipped | Fixed |
| 8 | low (inferred) | A terminal drawing ambiguous characters wide could still wrap a line | Fixed: each grapheme is counted the wider way (d1758d9) |

Of the two tests called weak, the fold test now checks the body arrives whole and measures apart from the code under test (measuring with the same function had let a removal of the ambiguous-width count through).

## Pass 3 (the fixes' diff, 305c728 to f78391f; one verifier, with the user's consent; no high or medium)

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | low (measured) | A start locked out of its set waited again on the first tick, delaying the first heartbeat to about 11 seconds, "not responding" meanwhile | Fixed: retries are spaced from the try that waited |
| 2 | low (measured) | With a fault in another runbook, enabling an enabled runbook said "edit it by hand" (a side effect of pass 2's fix) | Fixed: "already" is read from that runbook's head alone |
| 3 | low (inferred) | A reader still failed on lock errors other than ENOTSUP and EOPNOTSUPP (ENOLCK, say) | Fixed: any failure but the wait running out reads unlocked |
| 4 | low | At 6 columns or fewer a folded line exceeds the TUI's wrap | Written in the design as a terminal not provided for |

The verification stops at pass 3. The fixes after it were not put through an independent pass; each was checked by a test that fails with it removed.

## Removal checks

Over 120 removals were tried across step 2b's implementation and its fixes, and every one was caught. Those not caught at first had their tests strengthened: the fingerprint's MCP part, the intake for a disabled runbook, the tools and lane handed to the spec, the draft's round trip, the doubled cap check (made one), pruning `.history`, comparing `set.toml`, the feeds section, quoting arguments, the `/worker` rows. A removal that did not change the behaviour (the continuation mark: both branches used the same value) was remade in a form that means something. A removal made to wait an hour timed the whole check out; the removal left in the file was put back by hand, and it was checked again with a short wait (the mutation tool now bounds each test run).
