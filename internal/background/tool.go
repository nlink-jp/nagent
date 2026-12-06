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
