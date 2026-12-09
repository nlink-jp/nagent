#!/bin/bash
# drive.sh <terminal|iterm> [tmux|tmux-titles] — the window-title measurement
# of RFP addendum H (docs/{ja,en}/work/measurements-addendumH-2026-12-10*).
#
# Opens a NEW window in the terminal named (the operator's windows are not
# touched), runs probe.sh in it, and at each step reads the window title back
# through AppleScript and takes a window-only screenshot (screencapture -l).
# tmux runs as a private server (-L titleprobe) with no configuration file;
# tmux-titles turns set-titles on in it. Results and screenshots go to
# $TITLEPROBE_OUT (a new temporary directory when unset).
#
# PROBE names the in-window script (default probe.sh) and STEPS its steps:
#   PROBE=probe2.sh STEPS="r0-start r1-pre-title r2-push r3-osc0-title r4-empty-then-pop r5-osc0-title-again r6-empty-then-pop-nopush" ./drive.sh iterm tmux
#
# Needs Automation permission for Terminal/iTerm2 and Screen Recording for
# whatever runs it. The window is left open when the probe ends.
set -u
T="$1"; W="${2:-}"; here="$(cd "$(dirname "$0")" && pwd)"
d="${TITLEPROBE_OUT:-$(mktemp -d)}/run-$T$W"; mkdir -p "$d"; echo "output $d"
cmd="$here/${PROBE:-probe.sh} $d"
TM="env LC_ALL=en_US.UTF-8 /opt/homebrew/bin/tmux -L titleprobe -f /dev/null"
case "$W" in
  tmux) cmd="$TM new-session $cmd" ;;
  tmux-titles) cmd="$TM new-session -d -s x; $TM set -g set-titles on; $TM send-keys -t x '$cmd; exit' Enter; $TM attach -t x" ;;
esac
if [ "$T" = terminal ]; then
  wid=$(osascript -e "tell application \"Terminal\"" -e "set t to do script \"$cmd\"" -e "repeat with w in windows" -e "if (tty of tab 1 of w) is (tty of t) then return id of w" -e "end repeat" -e "end tell")
  read_title() { osascript -e "tell application \"Terminal\" to return (name of window id $wid) & \" | custom=\" & (custom title of tab 1 of window id $wid)"; }
else
  wid=$(osascript -e "tell application \"iTerm2\"" -e "set w to (create window with default profile)" -e "delay 1" -e "tell current session of current tab of w to write text \"$cmd\"" -e "return id of w" -e "end tell")
  read_title() { osascript -e "tell application \"iTerm2\" to return (name of window id $wid) & \" | session=\" & (name of current session of current tab of window id $wid)"; }
fi
echo "window $wid"
pane() { [ -n "$W" ] && echo " | pane=$($TM display -p '#{pane_title}' 2>/dev/null)"; }
for s in ${STEPS:-s0-start s1-push-both s2-osc2-bel s3-osc2-st s4-osc2-ja s5-osc0 s6-osc1 s7-pop-both s8-osc2-nopush s9-push-win s10-osc2-after-push2 s11-pop-win s12-osc2-empty s13-osc1-empty}; do
  for i in $(seq 100); do [ "$(cat "$d/at" 2>/dev/null)" = "$s" ] && break; sleep 0.1; done
  sleep 0.5
  echo "$s: $(read_title)$(pane)"
  screencapture -x -o -l "$wid" "$d/$s.png" || echo "screencapture failed"
  touch "$d/go-$s"
done
for i in $(seq 50); do [ "$(cat "$d/at" 2>/dev/null)" = done ] && break; sleep 0.1; done
sleep 1
echo "after-exit: $(read_title)"
screencapture -x -o -l "$wid" "$d/after-exit.png" || echo "screencapture failed"
echo "$wid" > "$d/wid"
