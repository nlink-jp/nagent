#!/bin/sh
# probe2.sh <syncdir> — the restore order: a title written before, then
# save, write, an empty title followed by restore; and restore with nothing saved.
d="$1"
step() { printf '%b' "$2"; printf 'step %s\n' "$1"; echo "$1" > "$d/at"; while [ ! -e "$d/go-$1" ]; do sleep 0.1; done; }
step r0-start ''
step r1-pre-title '\033]2;PRE-existing\007'
step r2-push '\033[22;0t'
step r3-osc0-title '\033]0;NP-session\007'
step r4-empty-then-pop '\033]0;\007\033[23;0t'
step r5-osc0-title-again '\033]0;NP-session2\007'
step r6-empty-then-pop-nopush '\033]0;\007\033[23;0t'
echo done > "$d/at"
