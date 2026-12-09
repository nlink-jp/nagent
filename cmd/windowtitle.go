package cmd

import (
	"sync"
)

// The window title's sequences (design §26.8, nagent ADR-0006). OSC 0
// sets the window's title and its icon's — in iTerm2 the tab's session
// title too — ended by BEL, as Bubble Tea's own SetWindowTitle is.
// XTWINOPS 22;0 saves the title the window had, 23;0 restores it.
const (
	titleSave    = "\x1b[22;0t"
	titleRestore = "\x1b[23;0t"
	titleClear   = "\x1b]0;\a"
)

// titleSeq is the sequence that sets the window title to title, which
// the holder has tidied: it holds no character that drives a terminal.
func titleSeq(title string) string { return "\x1b]0;" + title + "\a" }

// windowTitle writes the session's title to the terminal window
// ([tui].window_title, the TUI only). It saves the title the window had
// before its first write, and gives it back when the title goes away
// and at the end: an empty title first, which returns Terminal.app to
// its default, then the restore, which returns iTerm2 and tmux to the
// title before (measured, design §26.2). Nothing is restored that was
// not saved: a restore with nothing saved left iTerm2 at its default
// and tmux empty.
type windowTitle struct {
	mu    sync.Mutex
	write func(string) error
	saved bool
	// done is set by Restore: a title that arrives after the end (an
	// automatic one finishing late) is not written over the restore.
	done bool
}

func newWindowTitle(write func(string) error) *windowTitle {
	return &windowTitle{write: write}
}

// Show writes title, or gives the window its title back when title is
// empty (after /clear).
func (w *windowTitle) Show(title string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done {
		return
	}
	if title == "" {
		w.giveBack()
		return
	}
	seq := titleSeq(title)
	if !w.saved {
		seq = titleSave + seq
		w.saved = true
	}
	_ = w.write(seq)
}

// Restore gives the window its title back at the end. Written after the
// TUI has returned, whatever ended it; a hangup leaves no terminal to
// write to, and the error is not worth a word.
func (w *windowTitle) Restore() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.giveBack()
	w.done = true
}

// giveBack writes the empty title and the restore when a title was
// saved, and forgets the save. The caller holds mu.
func (w *windowTitle) giveBack() {
	if !w.saved {
		return
	}
	_ = w.write(titleClear + titleRestore)
	w.saved = false
}
