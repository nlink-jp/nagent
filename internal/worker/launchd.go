package worker

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// Service is what launchd says about the worker's job.
type Service struct {
	Registered bool
	PID        int // 0 when not running
	Runs       int
	LastExit   string // launchd's "last exit code"/"last exit reason", as printed
}

// Launchd is the part that talks to launchd; tests replace it (design
// §10.11). Signals go through launchd, which knows the current pid, so
// a reused pid is never hit (design §10.3).
type Launchd interface {
	Print() (Service, error)
	Bootstrap(plist string) error
	Bootout() error
	Kickstart() error
	Kill(signal string) error
}

// Launchctl drives the real launchctl in the logged-in user's domain,
// for the worker's label unless another is given (preflight's job).
type Launchctl struct {
	UID   int
	Label string
}

func (l Launchctl) target() string {
	label := l.Label
	if label == "" {
		label = Label
	}
	return fmt.Sprintf("gui/%d/%s", l.UID, label)
}
func (l Launchctl) domain() string { return fmt.Sprintf("gui/%d", l.UID) }

func (l Launchctl) run(args ...string) (string, error) {
	cmd := exec.Command("/bin/launchctl", args...)
	cmd.Env = sandbox.ChildEnv(os.Environ())
	out, _, err := bounded.CombinedOutput(cmd, 64<<10)
	return string(out), err
}

// Print reads `launchctl print`; a job launchd does not know is not
// registered.
func (l Launchctl) Print() (Service, error) {
	out, err := l.run("print", l.target())
	if err != nil {
		if strings.Contains(out, "Could not find service") || strings.Contains(out, "could not find service") {
			return Service{}, nil
		}
		return Service{}, fmt.Errorf("launchctl print: %v: %s", err, strings.TrimSpace(out))
	}
	return ParsePrint(out), nil
}

// ParsePrint reads the fields the controls use from `launchctl print`.
func ParsePrint(out string) Service {
	s := Service{Registered: true}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(line, " = ")
		if !ok {
			continue
		}
		switch k {
		case "pid":
			if s.PID == 0 {
				s.PID, _ = strconv.Atoi(v)
			}
		case "runs":
			s.Runs, _ = strconv.Atoi(v)
		case "last exit code", "last exit reason":
			if s.LastExit == "" {
				s.LastExit = v
			} else {
				s.LastExit += ", " + v
			}
		}
	}
	return s
}

func (l Launchctl) Bootstrap(plist string) error {
	if out, err := l.run("bootstrap", l.domain(), plist); err != nil {
		return fmt.Errorf("launchctl bootstrap: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (l Launchctl) Bootout() error {
	if out, err := l.run("bootout", l.target()); err != nil {
		return fmt.Errorf("launchctl bootout: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (l Launchctl) Kickstart() error {
	if out, err := l.run("kickstart", l.target()); err != nil {
		return fmt.Errorf("launchctl kickstart: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (l Launchctl) Kill(signal string) error {
	if out, err := l.run("kill", signal, l.target()); err != nil {
		return fmt.Errorf("launchctl kill %s: %v: %s", signal, err, strings.TrimSpace(out))
	}
	return nil
}
