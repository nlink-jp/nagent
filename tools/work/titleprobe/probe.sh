#!/bin/sh
# probe.sh <syncdir> — run by drive.sh inside the terminal under test.
# Each step writes one sequence, then announces it and waits for the driver.
d="$1"
step() { # name, bytes
  printf '%b' "$2"
  printf 'step %s\n' "$1"
  echo "$1" > "$d/at"
  while [ ! -e "$d/go-$1" ]; do sleep 0.1; done
}
step s0-start ''
step s1-push-both '\033[22;0t'
step s2-osc2-bel '\033]2;NP-osc2-BEL\007'
step s3-osc2-st '\033]2;NP-osc2-ST\033\\'
step s4-osc2-ja '\033]2;NP-題の確認\007'
step s5-osc0 '\033]0;NP-osc0\007'
step s6-osc1 '\033]1;NP-osc1\007'
step s7-pop-both '\033[23;0t'
step s8-osc2-nopush '\033]2;NP-left-behind\007'
step s9-push-win '\033[22;2t'
step s10-osc2-after-push2 '\033]2;NP-after-push2\007'
step s11-pop-win '\033[23;2t'
step s12-osc2-empty '\033]2;\007'
step s13-osc1-empty '\033]1;\007'
echo done > "$d/at"
