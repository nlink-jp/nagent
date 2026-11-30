package worker

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Label is the worker's launchd label (design §10.2).
const Label = "jp.nlink.nagent.worker"

// ExitTimeOut is how long launchd waits after SIGTERM before SIGKILL:
// longer than the 30 s the worker gives its children (design §10.2;
// launchd's default is 20 s, documented).
const ExitTimeOut = 45

// EnvAllowlist is the variables install copies from the operator's login
// shell into the plist: none of them holds a secret, since the plist is
// readable by anyone (design §10.6). HTTPS_PROXY is left out because it
// can carry credentials.
var EnvAllowlist = []string{"PATH", "LANG", "LC_ALL", "GOOGLE_APPLICATION_CREDENTIALS", "CLOUDSDK_CONFIG", "NO_PROXY"}

// PlistSpec is what the worker's plist says.
type PlistSpec struct {
	Program    string
	Env        map[string]string
	StdoutPath string
	StderrPath string
}

// StablePath turns an executable inside a Homebrew Cellar
// (<prefix>/Cellar/nagent/<version>/bin/nagent) into the link that
// points at it (<prefix>/bin/nagent) when that link does resolve to it:
// brew upgrade repoints the link and deletes the old file, so the plist
// must name the link (design §10.2; B1). Any other path is kept.
func StablePath(exe string) string {
	clean := filepath.Clean(exe)
	i := strings.Index(clean, "/Cellar/nagent/")
	if i < 0 {
		return clean
	}
	link := filepath.Join(clean[:i], "bin", filepath.Base(clean))
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return clean
	}
	real, err := filepath.EvalSymlinks(clean)
	if err != nil || target != real {
		return clean
	}
	return link
}

// FilterEnv keeps the allowlisted variables of env (NAME=value strings).
func FilterEnv(env []string) map[string]string {
	allowed := map[string]bool{}
	for _, n := range EnvAllowlist {
		allowed[n] = true
	}
	out := map[string]string{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && allowed[k] && v != "" {
			out[k] = v
		}
	}
	return out
}

// RenderPlist writes the plist: RunAtLoad, KeepAlive restarting on
// anything but exit 0 (L2, L6, L7), ExitTimeOut, `nagent worker run`.
func RenderPlist(spec PlistSpec) []byte {
	var b bytes.Buffer
	esc := func(s string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(s))
		return e.String()
	}
	str := func(s string) { b.WriteString("    <string>" + esc(s) + "</string>\n") }
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + Label + `</string>
  <key>ProgramArguments</key>
  <array>
`)
	str(spec.Program)
	str("worker")
	str("run")
	b.WriteString(`  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>ExitTimeOut</key>
  <integer>` + strconv.Itoa(ExitTimeOut) + `</integer>
  <key>ProcessType</key>
  <string>Interactive</string>
`)
	if len(spec.Env) > 0 {
		b.WriteString("  <key>EnvironmentVariables</key>\n  <dict>\n")
		keys := make([]string, 0, len(spec.Env))
		for k := range spec.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString("    <key>" + esc(k) + "</key>\n    <string>" + esc(spec.Env[k]) + "</string>\n")
		}
		b.WriteString("  </dict>\n")
	}
	if spec.StdoutPath != "" {
		b.WriteString("  <key>StandardOutPath</key>\n  <string>" + esc(spec.StdoutPath) + "</string>\n")
	}
	if spec.StderrPath != "" {
		b.WriteString("  <key>StandardErrorPath</key>\n  <string>" + esc(spec.StderrPath) + "</string>\n")
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes()
}

// PlistPath is ~/Library/LaunchAgents/<Label>.plist.
func PlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", Label+".plist"), nil
}
