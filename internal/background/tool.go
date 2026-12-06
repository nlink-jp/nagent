package background

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nlink-jp/nagent/internal/tools"
)

// AlarmToolName is the model's name for the alarm tool (design §20.7).
const AlarmToolName = "alarm"

// AlarmTool is the model's way to set, list and cancel alarms: one tool
// with an action, since every declaration rides in each request's
// prefix (design §19, §20.7). It changes no file and nothing outside,
// so it asks for no approval; the bound on notice-started turns limits
// how far it carries the model on its own (design §20.6).
func AlarmTool(m *Manager) *tools.Tool {
	return &tools.Tool{
		Name: AlarmToolName,
		Description: "Set, list or cancel an alarm. When an alarm fires, nagent starts a new turn with a note naming it and carrying its memo. " +
			"Use it to wait for something slow — an asynchronous MCP job, a build, a remote process — instead of polling it or sleeping: " +
			"set an alarm for when it should be done, then END YOUR TURN; calling tools to wait defeats it. " +
			"The memo is for you: say what to check when it fires. Alarms end with the session.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"set", "list", "cancel"},
					"description": "set a new alarm, list the alarms not yet fired, or cancel one"},
				"after_sec": map[string]any{"type": "integer", "minimum": int(MinAlarm / time.Second), "maximum": int(MaxAlarm / time.Second),
					"description": "set: seconds from now until it fires"},
				"memo": map[string]any{"type": "string", "maxLength": MaxMemoRunes,
					"description": "set: what to do when it fires, for yourself (at most 200 characters)"},
				"id": map[string]any{"type": "string", "description": "cancel: the alarm's id, such as a1"},
			},
			"required": []string{"action"},
		},
		Mutating: false,
		Run: func(_ context.Context, args map[string]any) (string, error) {
			action, _ := args["action"].(string)
			switch strings.TrimSpace(action) {
			case "set":
				secs, err := intArg(args, "after_sec")
				if err != nil {
					return "", err
				}
				memo, _ := args["memo"].(string)
				info, err := m.SetAlarm(time.Duration(secs)*time.Second, memo)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("alarm %s set; it fires in %s. A note arrives when it fires: end your turn now rather than calling tools to wait.",
					info.ID, FormatDuration(info.Remaining)), nil
			case "list":
				return listAlarms(m.Alarms()), nil
			case "cancel":
				id, _ := args["id"].(string)
				id = strings.TrimSpace(id)
				if id == "" {
					return "", errors.New("id is required to cancel")
				}
				if err := m.CancelAlarm(id, ByModel); err != nil {
					return "", err
				}
				return fmt.Sprintf("alarm %s cancelled.", id), nil
			default:
				return "", errors.New(`action must be "set", "list" or "cancel"`)
			}
		},
	}
}

func listAlarms(list []AlarmInfo) string {
	if len(list) == 0 {
		return "no alarms are set."
	}
	var b strings.Builder
	for _, a := range list {
		fmt.Fprintf(&b, "%s fires in %s", a.ID, FormatDuration(a.Remaining))
		if a.Origin != "" {
			b.WriteString(" (set in the previous conversation)")
		}
		if a.Memo != "" {
			fmt.Fprintf(&b, " — memo: %s", a.Memo)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// intArg reads a whole number the model sent as a JSON number or a
// numeric string.
func intArg(args map[string]any, key string) (int, error) {
	switch v := args[key].(type) {
	case float64:
		if v != math.Trunc(v) || math.IsInf(v, 0) || math.IsNaN(v) {
			return 0, fmt.Errorf("%s must be a whole number of seconds", key)
		}
		if v > math.MaxInt32 || v < math.MinInt32 {
			return 0, fmt.Errorf("%s is out of range", key)
		}
		return int(v), nil
	case int:
		return v, nil
	case int64:
		return int(v), nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, fmt.Errorf("%s must be a whole number of seconds", key)
		}
		return n, nil
	case nil:
		return 0, fmt.Errorf("%s is required", key)
	default:
		return 0, fmt.Errorf("%s must be a whole number of seconds", key)
	}
}

// JobToolName is the model's name for the background-work tool
// (design §20.9).
const JobToolName = "background_job"

// defaultTailBytes is what output returns when no size is asked.
const defaultTailBytes = 4000

// JobTool lists, reads and stops the session's background jobs, which
// shell_exec starts with background: true. It changes nothing outside
// this session's own jobs, so it asks for no approval (design §20.9).
func JobTool(m *Manager) *tools.Tool {
	return &tools.Tool{
		Name: JobToolName,
		Description: "List, read or stop the background jobs that shell_exec started with background: true. " +
			"A note arrives by itself when a job ends, so do not call this to wait for one; use output to look at a job's progress when you need it, and stop for one no longer wanted. " +
			"Ended jobs stay listed with their exit status and output file.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"list", "output", "stop"},
					"description": "list the jobs, show the end of one's output so far, or stop one"},
				"id": map[string]any{"type": "string", "description": "output, stop: the job's id, such as j1"},
				"tail_bytes": map[string]any{"type": "integer", "minimum": 1, "maximum": tools.OutputCap,
					"description": fmt.Sprintf("output: how many bytes from the end (default %d)", defaultTailBytes)},
			},
			"required": []string{"action"},
		},
		Mutating: false,
		Run: func(_ context.Context, args map[string]any) (string, error) {
			action, _ := args["action"].(string)
			action = strings.TrimSpace(action)
			if action == "list" {
				return listJobs(m.Jobs()), nil
			}
			if action != "output" && action != "stop" {
				return "", errors.New(`action must be "list", "output" or "stop"`)
			}
			id, _ := args["id"].(string)
			id = strings.TrimSpace(id)
			if id == "" {
				return "", fmt.Errorf("id is required to %s", action)
			}
			if action == "stop" {
				info, err := m.StopJob(id, ByModel)
				if errors.Is(err, ErrJobEnded) {
					return "", fmt.Errorf("%s had already ended: %s", id, jobLine(info))
				}
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("%s stopped: %s", id, jobLine(info)), nil
			}
			n := defaultTailBytes
			if _, ok := args["tail_bytes"]; ok {
				v, err := intArg(args, "tail_bytes")
				if err != nil || v < 1 {
					return "", fmt.Errorf("tail_bytes must be a whole number from 1 to %d", tools.OutputCap)
				}
				n = min(v, tools.OutputCap)
			}
			info, tail, total, err := m.JobOutput(id, n)
			if err != nil {
				return "", err
			}
			return OutputText(info, tail, total), nil
		},
	}
}

// OutputText is a job's output as the tool and /jobs show it.
func OutputText(info JobInfo, tail []byte, total int64) string {
	head := jobLine(info)
	switch {
	case total == 0:
		return head + "\n(no output yet)"
	case int64(len(tail)) == total:
		return fmt.Sprintf("%s\nall %d bytes of output:\n%s", head, total, tail)
	default:
		return fmt.Sprintf("%s\nthe last %d of %d bytes of output:\n%s", head, len(tail), total, tail)
	}
}

func listJobs(list []JobInfo) string {
	if len(list) == 0 {
		return "no background jobs in this session."
	}
	var b strings.Builder
	for _, j := range list {
		b.WriteString(jobLine(j))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// jobLine describes a job on one line: id, state, time, lane, command,
// and for an ended job its output file.
func jobLine(j JobInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s", j.ID, JobState(j))
	fmt.Fprintf(&b, " [%s] %s", j.Lane, j.Command)
	if j.Origin != "" {
		b.WriteString(" (started in the previous conversation)")
	}
	if !j.Running() && j.Path != "" {
		b.WriteString(" — output: " + j.Path)
		if j.Left {
			b.WriteString(LeftBehind)
		}
	}
	return b.String()
}

// JobState says a job's state and time in a few words: "running 1m3s",
// "exited 0 after 4m12s", "stopped after 10s".
func JobState(j JobInfo) string {
	ran := FormatDuration(j.Ran)
	switch {
	case j.Running():
		return "running " + ran
	case j.State == StateExited && j.Exit != nil:
		return fmt.Sprintf("exited %d after %s", *j.Exit, ran)
	case j.State == StateExited:
		return fmt.Sprintf("ended by signal %s after %s", j.Signal, ran)
	case j.State == StateTimedOut:
		return "timed out after " + ran
	}
	return j.State + " after " + ran
}
