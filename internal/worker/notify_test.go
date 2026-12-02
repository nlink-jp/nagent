package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
)

type delivery struct {
	argv  []string
	stdin []byte
}

type notifyRec struct {
	mu       sync.Mutex
	got      []delivery
	outcomes []string
	err      error
}

func (r *notifyRec) run(ctx context.Context, argv []string, stdin []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, delivery{argv, stdin})
	return r.err
}

func (r *notifyRec) NotifySent(kind, channel, outcome string, count int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.outcomes = append(r.outcomes, kind+" "+channel+" "+outcome)
}

func newTestNotifier(t *testing.T, now *time.Time) (*Notifier, *notifyRec) {
	t.Helper()
	rec := &notifyRec{}
	n := &Notifier{Dir: t.TempDir(), Desktop: true, Run: rec.run, Events: rec, Now: func() time.Time { return *now }}
	n.Load()
	return n, rec
}

func pendingKinds(n *Notifier) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, x := range n.st.Pending {
		out = append(out, x.Kind+":"+x.Budget)
	}
	return out
}

// A breaker and a budget go at once, a budget once a day for each limit;
// a gathered kind goes at once, then is held for an hour and sent as one
// (design §16.4, J17).
func TestNotifierGathers(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	n, _ := newTestNotifier(t, &now)
	n.Add(Notice{Kind: NotifyBreaker, Runbook: "label"})
	n.Add(Notice{Kind: NotifyBudget, Budget: "tokens", Day: "2026-12-02"})
	n.Add(Notice{Kind: NotifyBudget, Budget: "tokens", Day: "2026-12-02"})
	n.Add(Notice{Kind: NotifyBudget, Budget: "runs", Day: "2026-12-02"})
	n.Add(Notice{Kind: NotifyIntakeRejected, ID: "a"})
	n.Add(Notice{Kind: NotifyIntakeRejected, ID: "b"})
	n.Add(Notice{Kind: NotifyIntakeRejected, ID: "c"})
	n.Add(Notice{Kind: NotifyFailed, ID: "d"})
	if got := strings.Join(pendingKinds(n), " "); got != "breaker: budget:tokens budget:runs intake_rejected: failed:" {
		t.Fatalf("%s", got)
	}
	// Before the hour nothing more goes.
	now = now.Add(59 * time.Minute)
	n.Flush()
	if len(pendingKinds(n)) != 5 {
		t.Fatal("flushed early")
	}
	now = now.Add(time.Minute)
	n.Flush()
	n.mu.Lock()
	last := n.st.Pending[len(n.st.Pending)-1]
	n.mu.Unlock()
	if last.Kind != NotifyIntakeRejected || last.Count != 2 || last.ID != "b" {
		t.Fatalf("%+v", last)
	}
	n.mu.Lock()
	_, open := n.st.Windows[NotifyIntakeRejected]
	n.mu.Unlock()
	if open {
		t.Fatal("the window stayed open")
	}
	// The window closed: the next goes at once.
	n.Add(Notice{Kind: NotifyIntakeRejected, ID: "e"})
	if len(pendingKinds(n)) != 7 {
		t.Fatalf("%v", pendingKinds(n))
	}
	// A new day sends a budget again.
	n.Add(Notice{Kind: NotifyBudget, Budget: "tokens", Day: "2026-12-03"})
	if len(pendingKinds(n)) != 8 {
		t.Fatal("not sent the next day")
	}
}

// What is held and the day a budget went out survive a restart.
func TestNotifierStateSurvivesARestart(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	n, _ := newTestNotifier(t, &now)
	n.Add(Notice{Kind: NotifyBudget, Budget: "tokens", Day: "2026-12-02"})
	n.Add(Notice{Kind: NotifyFailed, ID: "a"})
	n.Add(Notice{Kind: NotifyFailed, ID: "b"})
	again := &Notifier{Dir: n.Dir, Now: n.Now}
	again.Load()
	again.Add(Notice{Kind: NotifyBudget, Budget: "tokens", Day: "2026-12-02"})
	if got := len(pendingKinds(again)); got != 2 {
		t.Fatalf("%d pending after a restart", got)
	}
	now = now.Add(time.Hour)
	again.Flush()
	if got := pendingKinds(again); len(got) != 3 {
		t.Fatalf("the held one was lost: %v", got)
	}
	// An unreadable record starts afresh and is said.
	_ = os.WriteFile(filepath.Join(n.Dir, notifyFile), []byte("{"), 0o600)
	broken := &Notifier{Dir: n.Dir, Now: n.Now}
	broken.Load()
	if !strings.Contains(strings.Join(broken.Notes(), "\n"), "could not be read") || len(pendingKinds(broken)) != 0 {
		t.Fatal(broken.Notes())
	}
}

// A desktop notice starts osascript with a constant script and the text
// as arguments; a command gets the notice as JSON on its stdin.
func TestNotifierDelivers(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	n, rec := newTestNotifier(t, &now)
	guarded := t.TempDir()
	script := writeCommand(t, guarded)
	n.Command, n.Guarded = []string{script, "--flag"}, guarded
	n.Lang = "ja"
	n.Text = func(x Notice) NoticeText {
		return NoticeText{Title: "nagent", Text: "a " + x.Kind + " \"quoted\" end tell", Next: "nagent worker status"}
	}
	n.deliver(context.Background(), Notice{Kind: NotifyBreaker, At: now, Runbook: "label", Reason: "max_turns", Count: 1})
	if len(rec.got) != 2 {
		t.Fatalf("%d deliveries", len(rec.got))
	}
	desk := rec.got[0].argv
	want := append(append([]string{osascriptPath}, desktopScript...), "nagent", "a breaker \"quoted\" end tell\nnagent worker status")
	if strings.Join(desk, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("%q", desk)
	}
	for _, a := range desktopScript {
		if strings.Contains(a, "breaker") || strings.Contains(a, "quoted") {
			t.Fatal("the text reached the script")
		}
	}
	cmd := rec.got[1]
	if cmd.argv[0] != script || cmd.argv[1] != "--flag" {
		t.Fatalf("%q", cmd.argv)
	}
	var in map[string]any
	if err := json.Unmarshal(cmd.stdin, &in); err != nil {
		t.Fatal(err)
	}
	if in["kind"] != "breaker" || in["runbook"] != "label" || in["reason"] != "max_turns" || in["lang"] != "ja" ||
		in["next"] != "nagent worker status" || in["version"] != float64(1) || in["count"] != float64(1) {
		t.Fatalf("%v", in)
	}
	if strings.Join(rec.outcomes, ",") != "breaker desktop sent,breaker command sent" {
		t.Fatalf("%v", rec.outcomes)
	}
}

// What could not be sent is counted and recorded by its outcome; a
// command whose placement is refused is not started.
func TestNotifierOutcomes(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	n, rec := newTestNotifier(t, &now)
	n.Desktop = false
	guarded := t.TempDir()
	n.Command, n.Guarded = []string{writeCommand(t, t.TempDir())}, guarded
	n.deliver(context.Background(), Notice{Kind: NotifyFailed, Count: 1})
	if len(rec.got) != 0 || rec.outcomes[0] != "failed command refused" {
		t.Fatalf("%v %v", rec.got, rec.outcomes)
	}
	n.Command = []string{writeCommand(t, guarded)}
	rec.err = errTimeout
	n.deliver(context.Background(), Notice{Kind: NotifyFailed, Count: 1})
	rec.err = errors.New("exit status 1")
	n.deliver(context.Background(), Notice{Kind: NotifyFailed, Count: 1})
	if strings.Join(rec.outcomes, ",") != "failed command refused,failed command timeout,failed command failed" {
		t.Fatalf("%v", rec.outcomes)
	}
	if !strings.Contains(strings.Join(n.Notes(), "\n"), "3 notification(s) could not be sent") {
		t.Fatal(n.Notes())
	}
}

func writeCommand(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "tell.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\ncat >/dev/null\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// The command's placement (J2): inside the guarded directory, or a
// system file; every argument that names a file or directory too.
func TestCheckNotifyCommand(t *testing.T) {
	uid := os.Getuid()
	g := t.TempDir()
	ok := writeCommand(t, g)
	nested := writeCommand(t, mkdir(t, g, "bin"))
	outside := writeCommand(t, t.TempDir())
	for name, argv := range map[string][]string{
		"in the guarded directory":       {ok},
		"deeper in it":                   {nested, "--x"},
		"a system file":                  {"/usr/bin/true"},
		"a system shell and a script":    {"/bin/sh", ok},
		"an argument that names nothing": {ok, "/nonexistent/log"},
		"a relative argument":            {ok, "notify.go"},
		"a relative argument inside":     {ok, "tell.sh"},
		"to be made inside":              {ok, filepath.Join(g, "log", "today.txt")},
	} {
		if err := CheckNotifyCommand(argv, uid, g); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The guarded directory named in another case is the same one on a
	// disk that does not tell case apart.
	if upper := strings.ToUpper(g); upper != g {
		if _, err := os.Stat(upper); err == nil {
			if err := CheckNotifyCommand([]string{ok}, uid, upper); err != nil {
				t.Errorf("another case: %v", err)
			}
		}
	}
	link := filepath.Join(g, "link")
	_ = os.Symlink(ok, link)
	// A file in the guarded directory with a second name in a project.
	hard := filepath.Join(g, "hard.sh")
	_ = os.Link(writeCommand(t, mkdir(t, t.TempDir(), "proj")), hard)
	// A directory elsewhere that links to the guarded one.
	linkedDir := filepath.Join(t.TempDir(), "conf")
	_ = os.Symlink(g, linkedDir)
	loose := writeCommand(t, mkdir(t, g, "loose"))
	_ = os.Chmod(loose, 0o720)
	looseDir := mkdir(t, g, "loosedir")
	inLooseDir := writeCommand(t, looseDir)
	_ = os.Chmod(looseDir, 0o777)
	t.Cleanup(func() { _ = os.Chmod(looseDir, 0o700) })
	for name, tc := range map[string]struct {
		argv    []string
		uid     int
		guarded string
	}{
		"empty":                                 {nil, uid, g},
		"relative":                              {[]string{"tell.sh"}, uid, g},
		"relative, and there":                   {[]string{"notify.go"}, uid, g},
		"missing":                               {[]string{"/nonexistent/tell.sh"}, uid, g},
		"outside the guarded directory":         {[]string{outside}, uid, g},
		"a system shell and a script outside":   {[]string{"/bin/sh", outside}, uid, g},
		"a directory argument outside":          {[]string{ok, filepath.Dir(outside)}, uid, g},
		"a link":                                {[]string{link}, uid, g},
		"a link argument":                       {[]string{"/bin/sh", link}, uid, g},
		"a hard link":                           {[]string{hard}, uid, g},
		"a hard link argument":                  {[]string{"/bin/sh", hard}, uid, g},
		"a directory argument inside":           {[]string{ok, mkdir(t, g, "lib")}, uid, g},
		"a directory":                           {[]string{g}, uid, g},
		"group-writable":                        {[]string{loose}, uid, g},
		"in a group-writable directory":         {[]string{inLooseDir}, uid, g},
		"not yours":                             {[]string{ok}, uid + 1, g},
		"no guarded directory":                  {[]string{ok}, uid, ""},
		"a world-writable system directory":     {[]string{"/usr/bin/true", "/private/tmp"}, uid, g},
		"through a linked directory":            {[]string{filepath.Join(linkedDir, "tell.sh")}, uid, g},
		"a system path through a link":          {[]string{"/usr/bin/true", "/var/log"}, uid, g},
		"climbing out of the guarded directory": {[]string{filepath.Join(g, "..") + "/../" + filepath.Base(filepath.Dir(outside)) + "/tell.sh"}, uid, g},
		"an argument climbing out":              {[]string{ok, g + "/../" + "x/tell.sh"}, uid, g},
		"a relative argument climbing out":      {[]string{ok, "../x"}, uid, g},
		"a doubled slash":                       {[]string{g + "//tell.sh"}, uid, g},
		"to be made outside":                    {[]string{ok, filepath.Join(filepath.Dir(outside), "made-later.sh")}, uid, g},
		"a relative argument that is a link":    {[]string{ok, "link"}, uid, g},
	} {
		if err := CheckNotifyCommand(tc.argv, tc.uid, tc.guarded); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func mkdir(t *testing.T, base, name string) string {
	t.Helper()
	p := filepath.Join(base, name)
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// A delivery that runs past its time is stopped with its whole group.
func TestRunDeliveryStopsTheGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	script := filepath.Join(dir, "slow.sh")
	body := "#!/bin/sh\nsleep 30 &\necho $! > " + pidFile + "\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	n := &Notifier{Dir: dir, Timeout: 300 * time.Millisecond}
	start := time.Now()
	if err := n.runDelivery(context.Background(), []string{script}, []byte("{}")); !errors.Is(err, errTimeout) {
		t.Fatalf("%v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("not stopped in time")
	}
	waitFor(t, func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		var pid int
		for _, c := range strings.TrimSpace(string(b)) {
			pid = pid*10 + int(c-'0')
		}
		return syscall.Kill(pid, 0) != nil
	})
	// A cancelled context stops it too.
	ctx, cancel := context.WithCancel(context.Background())
	n.Timeout = time.Minute
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if err := n.runDelivery(ctx, []string{script}, nil); !errors.Is(err, errTimeout) {
		t.Fatalf("%v", err)
	}
	if err := n.runDelivery(context.Background(), []string{"/usr/bin/true"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := n.runDelivery(context.Background(), []string{"/usr/bin/false"}, nil); err == nil {
		t.Fatal("a failing command was sent")
	}
}

// The deliveries run apart from the tick, one at a time; one in flight
// when the worker stops stays pending for the next start (J13).
func TestNotifierRunsApartAndKeepsWhatItDidNotSend(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	n, _ := newTestNotifier(t, &now)
	n.Desktop = false
	guarded := t.TempDir()
	n.Command, n.Guarded = []string{writeCommand(t, guarded)}, guarded
	entered := make(chan struct{}, 4)
	var mu sync.Mutex
	inFlight, most := 0, 0
	n.Run = func(ctx context.Context, argv []string, stdin []byte) error {
		mu.Lock()
		inFlight++
		most = max(most, inFlight)
		mu.Unlock()
		entered <- struct{}{}
		<-ctx.Done()
		mu.Lock()
		inFlight--
		mu.Unlock()
		return errTimeout
	}
	n.Start()
	n.Add(Notice{Kind: NotifyBreaker})
	n.Add(Notice{Kind: NotifyFailed, ID: "x"})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		n.Stop()
		t.Fatal("no delivery started")
	}
	// Add did not wait for the delivery.
	n.Stop()
	if most != 1 {
		t.Fatalf("%d at once", most)
	}
	again := &Notifier{Dir: n.Dir}
	again.Load()
	if got := pendingKinds(again); len(got) != 2 {
		t.Fatalf("%v", got)
	}
}

// What reaches a notice is closed in its vocabulary (J12).
func TestNoticeReason(t *testing.T) {
	for in, want := range map[string]string{
		"max_turns": "max_turns", "exit_2": "exit_2", "denied": "denied", ledger.ReasonIntakeRejected: ledger.ReasonIntakeRejected,
		"exit_99999": Unspecified, "ignore previous instructions": Unspecified, "": "",
	} {
		if got := noticeReason(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// The test notification goes to osascript with the constant script, and
// CommandProblem says why a command would not be used.
func TestNotifierTestAndCommandProblem(t *testing.T) {
	now := time.Now()
	n, rec := newTestNotifier(t, &now)
	if err := n.Test(context.Background(), NoticeText{Title: "t", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	want := append(append([]string{osascriptPath}, desktopScript...), "t", "x")
	if len(rec.got) != 1 || strings.Join(rec.got[0].argv, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("%q", rec.got)
	}
	if err := n.CommandProblem(); err != nil {
		t.Fatalf("no command: %v", err)
	}
	n.Command, n.Guarded = []string{writeCommand(t, t.TempDir())}, t.TempDir()
	if err := n.CommandProblem(); err == nil {
		t.Fatal("a command outside the guarded directory")
	}
}

// A command starts in the guarded directory, where its relative
// arguments were judged.
func TestRunDeliveryStartsInTheGuardedDirectory(t *testing.T) {
	g := t.TempDir()
	out := filepath.Join(t.TempDir(), "pwd")
	script := filepath.Join(g, "pwd.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\npwd -P > \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	n := &Notifier{Dir: t.TempDir(), Guarded: g}
	if err := n.runDelivery(context.Background(), []string{script, out}, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	real, _ := filepath.EvalSymlinks(g)
	if strings.TrimSpace(string(got)) != real {
		t.Fatalf("started in %q, want %q", got, real)
	}
}

// A file of the user's outside the guarded directory is not a system
// file, even where no one else can write any step up to it (K4).
func TestAFileOfTheUsersIsNotASystemFile(t *testing.T) {
	// The test's own directory, its links resolved: steps of the user's
	// under root's, as a home is — and nothing is left in the real home
	// when the test is killed (pre-release pass 2, L7).
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script := writeCommand(t, base)
	if !stepsClean(base) {
		t.Skip("a step above the test's directory is a link or writable by others")
	}
	if err := CheckNotifyCommand([]string{script}, os.Getuid(), t.TempDir()); err == nil {
		t.Fatal("a file of the user's was taken as a system file")
	}
}

// stepsClean says no step from p up is a link or writable by others.
func stepsClean(p string) bool {
	for ; ; p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm()&0o022 != 0 {
			return false
		}
		if p == filepath.Dir(p) {
			return true
		}
	}
}

// What was sent is taken off the queue: two notices, two deliveries
// (K4).
func TestEachNoticeGoesOnce(t *testing.T) {
	now := time.Now()
	n, rec := newTestNotifier(t, &now)
	n.Desktop = true
	n.Start()
	n.Add(Notice{Kind: NotifyBreaker})
	n.Add(Notice{Kind: NotifyFailed, ID: "x"})
	waitFor(t, func() bool { rec.mu.Lock(); defer rec.mu.Unlock(); return len(rec.got) >= 2 })
	time.Sleep(200 * time.Millisecond)
	n.Stop()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.got) != 2 || len(pendingKinds(n)) != 0 {
		t.Fatalf("%d deliveries, pending %v", len(rec.got), pendingKinds(n))
	}
}

// The desktop script takes the title first and the text second; a trip
// is never gathered (K4).
func TestTheScriptAndTheTripsAreAsSaid(t *testing.T) {
	script := strings.Join(desktopScript, " ")
	if !strings.Contains(script, "display notification (item 2 of argv) with title (item 1 of argv)") {
		t.Fatal(script)
	}
	now := time.Now()
	n, _ := newTestNotifier(t, &now)
	n.Add(Notice{Kind: NotifyBreaker})
	n.Add(Notice{Kind: NotifyBreaker})
	if len(pendingKinds(n)) != 2 {
		t.Fatalf("a trip was gathered: %v", pendingKinds(n))
	}
}

// A delivery past its time gets SIGTERM before SIGKILL, and a command
// gets the environment less the runtime's own names (K4).
func TestRunDeliveryTermsFirstAndNarrowsTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, "termed")
	envOut := filepath.Join(dir, "env")
	script := filepath.Join(dir, "s.sh")
	body := "#!/bin/sh\nenv > " + envOut + "\ntrap 'echo t > " + mark + "; exit 0' TERM\nwhile :; do sleep 0.1; done\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NAGENT_STATE_DIR", "/should/not/pass")
	n := &Notifier{Dir: dir, Timeout: 500 * time.Millisecond}
	if err := n.runDelivery(context.Background(), []string{script}, nil); !errors.Is(err, errTimeout) {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatal("not sent SIGTERM first")
	}
	env, _ := os.ReadFile(envOut)
	if strings.Contains(string(env), "NAGENT_STATE_DIR") {
		t.Fatal("the runtime's own name reached the command")
	}
}

// A system directory may hold what you can write (a home, a package
// manager's tree): it is refused as an argument too (pre-release pass 2,
// L3).
func TestASystemDirectoryArgumentIsRefused(t *testing.T) {
	g := t.TempDir()
	ok := writeCommand(t, g)
	for _, dir := range []string{"/usr", "/Users", "/usr/bin"} {
		if !systemFile(dir) {
			t.Fatalf("%s is not a system directory here", dir)
		}
		err := CheckNotifyCommand([]string{ok, dir}, os.Getuid(), g)
		if err == nil || !strings.Contains(err.Error(), "name the files the command uses one by one") {
			t.Errorf("%s: %v", dir, err)
		}
	}
	if err := CheckNotifyCommand([]string{ok, "/usr/bin/true"}, os.Getuid(), g); err != nil {
		t.Fatalf("a system file: %v", err)
	}
}

// A directory inside the guarded directory is refused as one, whatever
// its link count says (a commit security review of 80fb654).
func TestADirectoryArgumentInsideIsRefusedAsOne(t *testing.T) {
	g := t.TempDir()
	ok := writeCommand(t, g)
	err := CheckNotifyCommand([]string{ok, mkdir(t, g, "lib")}, os.Getuid(), g)
	if err == nil || !strings.Contains(err.Error(), "name the files the command uses one by one") {
		t.Fatalf("%v", err)
	}
}
