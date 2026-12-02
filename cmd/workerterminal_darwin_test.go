package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openTestPTY is a pseudo-terminal pair: the test holds the master and
// plays the operator, the command gets the slave as its standard input
// and output. macOS only, like the runtime (the same as termimg's).
func openTestPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	if err := unix.IoctlSetInt(m, unix.TIOCPTYGRANT, 0); err != nil {
		t.Fatalf("grantpt: %v", err)
	}
	if err := unix.IoctlSetInt(m, unix.TIOCPTYUNLK, 0); err != nil {
		t.Fatalf("unlockpt: %v", err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(m, &st); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev)))
	s, err := os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open slave %s: %v", name, err)
	}
	master = os.NewFile(uintptr(m), "ptmx")
	t.Cleanup(func() { _ = s.Close(); _ = master.Close() })
	return master, s
}

// unanswered is how long the operator waits for the question before
// typing "n": a command that asks something else, or nothing, then ends
// and the test fails, instead of waiting until go test's timeout kills
// it with its cleanups not run (found when a mutant hung the test and
// left its home directory behind).
const unanswered = 10 * time.Second

// operator reads what the command writes to the terminal and, once the
// question is on the screen, types answer.
type operator struct {
	mu   sync.Mutex
	seen bytes.Buffer
}

func (o *operator) screen() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.seen.String()
}

func playOperator(master *os.File, question, answer string) *operator {
	o := &operator{}
	giveUp := time.AfterFunc(unanswered, func() { _, _ = master.Write([]byte("n\n")) })
	go func() {
		buf := make([]byte, 4096)
		answered := false
		for {
			n, err := master.Read(buf)
			o.mu.Lock()
			o.seen.Write(buf[:n])
			ask := !answered && strings.Contains(o.seen.String(), question)
			o.mu.Unlock()
			if ask && giveUp.Stop() {
				answered = true
				_, _ = master.Write([]byte(answer))
			}
			if err != nil {
				return
			}
		}
	}()
	return o
}

// At a real terminal `nagent worker runbooks confirm` asks and confirms:
// the worker command wraps the terminal's stdout in an inert writer
// before it runs, and the terminal check must see through it. Found on
// the real machine, where the check refused every terminal; the test
// before it replaced the check (TestWorkerRunbooksConfirm).
func TestWorkerRunbooksConfirmAtARealTerminal(t *testing.T) {
	savedAndEdited(t)
	master, slave := openTestPTY(t)
	leaf, _, err := rootCmd.Find([]string{"worker", "runbooks", "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rootCmd.SetIn(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		// inertStreams set the leaf's own streams; later tests write
		// through rootCmd's.
		leaf.SetOut(nil)
		leaf.SetErr(nil)
	})
	op := playOperator(master, "[y/N]", "y\n")
	rootCmd.SetIn(slave)
	rootCmd.SetOut(slave)
	rootCmd.SetErr(slave)
	rootCmd.SetArgs([]string{"worker", "runbooks", "confirm", "label"})
	err = rootCmd.Execute()
	if _, wrapped := leaf.OutOrStdout().(*os.File); wrapped {
		t.Fatal("the terminal's stdout was not wrapped: the test does not reach the case it is for")
	}
	if err != nil || !confirmedNow(t, "label") {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) && op.screen() == "" {
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%v\n%s", err, op.screen())
	}
}

// Either stream not a terminal is refused: piped input could type the
// answer, and output to a pipe is no operator reading it.
func TestWorkerRunbooksConfirmRefusesHalfATerminal(t *testing.T) {
	savedAndEdited(t)
	master, slave := openTestPTY(t)
	leaf, _, err := rootCmd.Find([]string{"worker", "runbooks", "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
		rootCmd.SetIn(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		leaf.SetOut(nil)
		leaf.SetErr(nil)
	})
	// Both ends type "yes": a check that let either case through confirms
	// and fails the test at once, rather than waiting on an answer.
	if _, err := w.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := master.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	// The terminal's screen is read, or a rendering longer than its
	// buffer blocks the command's write for ever.
	go func() { _, _ = io.Copy(io.Discard, master) }()
	var buf bytes.Buffer
	for name, ends := range map[string][2]any{
		"piped input":  {r, slave},
		"piped output": {slave, &buf},
	} {
		rootCmd.SetIn(ends[0].(*os.File))
		if f, ok := ends[1].(*os.File); ok {
			rootCmd.SetOut(f)
			rootCmd.SetErr(f)
		} else {
			rootCmd.SetOut(&buf)
			rootCmd.SetErr(&buf)
		}
		leaf.SetOut(nil)
		leaf.SetErr(nil)
		rootCmd.SetArgs([]string{"worker", "runbooks", "confirm", "label"})
		err := rootCmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "only when standard input and output are both a terminal") || confirmedNow(t, "label") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
