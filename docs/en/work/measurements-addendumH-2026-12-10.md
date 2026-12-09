# Addendum H's measurement (2026-12-10)

> The record of RFP addendum H (H.4, "measured before the design"). Whether a terminal's window title can be written, whether the previous title can be restored, and what is left when nothing restores it, measured on real terminals before the design. No model was called, so nothing was paid.

## 1. What was measured

- Machine: the development machine (macOS 27.2.1).
- Terminals: Terminal.app 2.15, iTerm2 3.7.9, tmux 3.8.
  - Both terminals were measured with the operator's usual default profile. The shell is zsh, with a starship prompt. starship does not write a title (confirmed by the title before the measurement being the terminal's default).
  - tmux ran as a private server (`-L titleprobe`) with no configuration file (`-f /dev/null`). The operator's tmux was not touched.
- Tool: `tools/work/titleprobe/`.
  - `drive.sh` opens a **new window** in the terminal under test and runs `probe.sh` in it. The operator's windows are not touched.
  - `probe.sh` writes one sequence per step, announces it, and waits.
  - At each step `drive.sh` reads the window title through AppleScript and takes a screenshot of that window only (`screencapture -l`). Under tmux it also reads the title inside tmux (`#{pane_title}`).
  - What is read: in Terminal.app the window's `name` and the tab's `custom title`; in iTerm2 the window's `name` and the session's `name`. The Japanese title was also checked on the screenshot.
- Steps (in the order written):

| Step | Sequence written | Meaning |
|---|---|---|
| s1 | `CSI 22;0 t` | save the title (both the window title and the icon title) |
| s2 | `OSC 2 ; NP-osc2-BEL BEL` | write the window title (ended by BEL) |
| s3 | `OSC 2 ; NP-osc2-ST ST` | write the window title (ended by ST) |
| s4 | `OSC 2 ; NP-題の確認 BEL` | a Japanese title |
| s5 | `OSC 0 ; NP-osc0 BEL` | write both the window title and the icon title |
| s6 | `OSC 1 ; NP-osc1 BEL` | write the icon (tab) title only |
| s7 | `CSI 23;0 t` | restore the saved title (both) |
| s8 | `OSC 2 ; NP-left-behind BEL` | write a title without saving first |
| s9 | `CSI 22;2 t` | save the window title only |
| s10 | `OSC 2 ; NP-after-push2 BEL` | write a title |
| s11 | `CSI 23;2 t` | restore the window title only |
| s12 | `OSC 2 ; BEL` | write an empty window title |
| s13 | `OSC 1 ; BEL` | write an empty icon title |

- The case of ending without restoring (as when nagent ends abnormally) was read from the title after the steps above, once the probe had ended and the shell was back. In iTerm2 it was also read after a separate one-liner (`printf`) that writes a title and returns to the shell at once.

## 2. Results

### 2.1 Terminal.app

| Step | Window title (`name`) |
|---|---|
| before | `magi — <command> — 180×80` (the terminal's default composition; `custom title` is the default "ターミナル") |
| s1 save | unchanged |
| s2, s3 | `magi — NP-osc2-BEL — …`, `magi — NP-osc2-ST — …` (written whether ended by BEL or ST) |
| s4 | `magi — NP-題の確認 — …` (shown in Japanese on screen as well) |
| s5 OSC 0 | `magi — NP-osc0 — …` |
| s6 OSC 1 | `magi — NP-osc0 — NP-osc1 — …` (the tab title is added after the window title) |
| s7 restore | **unchanged** (`CSI 23;0 t` has no effect) |
| s11 restore | **unchanged** (`CSI 23;2 t` has no effect either) |
| s12 empty OSC 2 | the window title goes, and `custom title` returns to the default "ターミナル" |
| s13 empty OSC 1 | the tab title goes too, and the title is back in its form before the measurement |
| ending without restoring | **left behind**: after the shell is back it is still `magi — NP-left-behind — NP-osc1 — -zsh — …` |

- A title written with OSC 2 lands, as AppleScript sees it, in the tab's `custom title`: the same place as a title the operator sets by hand.

### 2.2 iTerm2

| Step | Window title (`name`) | Session title |
|---|---|---|
| before | `sleep` (the name of the running command) | `sleep` |
| s2 to s4 | `NP-osc2-BEL`, `NP-osc2-ST`, `NP-題の確認` | unchanged |
| s5 OSC 0 | `NP-osc0` | `NP-osc0 (sleep)` |
| s6 OSC 1 | `NP-osc0` | `NP-osc1 (sleep)` |
| s7 restore (both) | `sleep` (**back to the saved title**) | `sleep` |
| s8 | `NP-left-behind` | unchanged |
| s11 restore (window only) | `NP-left-behind` (**back to the title saved at s9**) | unchanged |
| s12 empty OSC 2 | back to the default (the command's name) | unchanged |
| ending without restoring | **left behind** (after a `printf` wrote `NP-crash` and the shell was back, still `NP-crash`) | the shell's name |

### 2.3 tmux 3.8

**Default settings (`set-titles off`).** The same results inside iTerm2 and inside Terminal.app.

- The outer window title did not change at any step. Nothing reached the outer terminal.
- The title inside tmux (`#{pane_title}`) became the title written with OSC 2 and OSC 0. It is shown, in quotes, at the right of the default status line (Japanese was shown correctly on screen too).
- OSC 1 does not change the title inside tmux.
- Saving and restoring (`CSI 22 t`, `CSI 23 t`) are taken by tmux: s7 restored the first title (tmux's default, `<host name>`), and s11 restored s9's.
- An empty OSC 2 makes the title inside tmux **empty**. It does not return to the first title (`<host name>`).
- When the probe ended, tmux ended too, and the outer window title was the terminal's default again (nothing had been written to the outside).

**`set-titles on`** (inside iTerm2).

- The outer window title becomes the one tmux composes, `x:0:bash - "<title inside tmux>"`. nagent's sequences do not reach the outside directly; they reach it through the title inside tmux.
- Saving and restoring work on the title inside tmux, and the outer title follows it.
- An empty OSC 2 makes the outer title `x:0:bash - ""`.
- After tmux had ended, the outer window title stayed as tmux last wrote it. That is tmux's behaviour, whether nagent writes a title or not.

### 2.4 An empty title, then restoring (an added measurement for the design)

Measured the same day, to answer §4's question (`probe2.sh`). A title written before was set up (r1, `OSC 2 ; PRE-existing`), and after saving (`CSI 22;0 t`) and a title (`OSC 0`), an empty title and the restore were written **in this order, at once** (`OSC 0 ; BEL` followed by `CSI 23;0 t`). Last, the same two were written with nothing saved.

| Step | Terminal.app | iTerm2 (window / session) | tmux (inside iTerm2, default settings; the title inside) |
|---|---|---|---|
| r1 the title before | `PRE-existing` | `PRE-existing` / `sleep` | `PRE-existing` |
| r3 a title by `OSC 0` | `NP-session` | `NP-session` / `NP-session (sleep)` | `NP-session` |
| r4 empty title, then restore | the terminal's default (the title before does not come back) | **`PRE-existing`** / `sleep` | **`PRE-existing`** |
| r6 empty title, then restore, nothing saved | the terminal's default | the terminal's default | empty |

- In iTerm2 and tmux, the restore after the empty title brings back the title before. Terminal.app ignores the restore, so the empty title returns it to the terminal's default.
- Restoring with nothing saved leaves iTerm2 at its default and tmux empty. The restore is written only when something was saved.
- `OSC 0` changes the session (tab) title in iTerm2 as well. Saving and restoring (`22;0`, `23;0`) bring both back.

## 3. What was learned

- **Writing a title**: OSC 2 works in every terminal, whether ended by BEL or ST, and Japanese is shown as it is. Under tmux's defaults the title appears only inside tmux, not in the outer window.
- **Restoring it**:
  - Saving with `CSI 22;2 t` and restoring with `CSI 23;2 t` works in iTerm2 and tmux, and **does not work in Terminal.app**.
  - An empty OSC 2 returns Terminal.app and iTerm2 to the terminal's default title. When the title before was the terminal's default, that is the same as before. When something had written a title before, that title does not come back. In tmux it empties the title inside tmux (it does not return to the default `<host name>`).
  - Sending an empty OSC 2 after restoring would, in iTerm2 and tmux, wipe the title just restored. The two cannot both be sent.
- **Ending without restoring**: in Terminal.app and in iTerm2 alike, nagent's title stays on the window. H.3's reason for "not shown by default" holds in the measurement too.
- **There is an order that restores without telling terminals apart** (§2.4): an empty title followed by the restore brings iTerm2 and tmux back to the title before, and Terminal.app back to the terminal's default. Under every terminal it is as good as, or better than, each of §4's (a) to (c).

## 4. For the design to decide (questions the measurement raised)

Not decided here. The design writes the option chosen and why.

- **What to send on exit**:
  - (a) restore only: iTerm2 and tmux return to the previous title; Terminal.app keeps nagent's title.
  - (b) an empty OSC 2 only: Terminal.app and iTerm2 return to the terminal's default (a title written before is lost); in tmux the title inside becomes empty.
  - (c) tell the terminal apart and choose (for instance by `TERM_PROGRAM`): (b) in Terminal.app, (a) elsewhere. What happens when the guess is wrong has to be decided.
- **On abnormal exit**: under every option, ending without writing the restoring sequence leaves the title. Whether the restoring sequence is written when ending on a signal is to be decided.
- **Which sequences to write**: OSC 2 only, or the tab title (OSC 1) as well. Terminal.app adds OSC 1 after the window title, iTerm2 makes it the session title, and under tmux it has no effect.
