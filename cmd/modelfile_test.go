package cmd

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/configtest"
	"github.com/nlink-jp/nagent/internal/worker"
)

// --model is gone (design §23.5): the flag answers before any
// configuration is read, with what decides the models now and the
// configuration file in effect, and it is not in the help.
func TestModelFlagIsRefused(t *testing.T) {
	e := newCharEnv(t)
	r := runCharacterize(t, e, nil, nil, "--model", "other", "-p", "hi")
	for _, want := range []string{"--model is no longer a flag", "[model] set names in " + e.config, "models/<name>.toml"} {
		if r.status == 0 || !strings.Contains(r.stderr, want) {
			t.Fatalf("status %d, want %q in:\n%s", r.status, want, r.stderr)
		}
	}
	if strings.TrimSpace(r.calls) != "" {
		t.Fatalf("a model was called: %s", r.calls)
	}
	// Before the configuration is read: one that does not parse gets the
	// same answer, not its own error.
	if err := os.WriteFile(e.config, []byte("[approval\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := runCharacterize(t, e, nil, nil, "--model", "other", "-p", "hi")
	if broken.status == 0 || broken.stderr != r.stderr {
		t.Fatalf("with a configuration that does not parse:\n%s\nwant:\n%s", broken.stderr, r.stderr)
	}
	// An empty value is the flag given all the same.
	if empty := runCharacterize(t, e, nil, nil, "--model", "", "-p", "hi"); empty.status == 0 || !strings.Contains(empty.stderr, "--model is no longer a flag") {
		t.Fatalf("--model \"\": status %d\n%s", empty.status, empty.stderr)
	}
	if help := runCharacterize(t, e, nil, nil, "--help"); help.status != 0 || strings.Contains(help.stdout+help.stderr, "--model") || !strings.Contains(help.stdout+help.stderr, "--thinking") {
		t.Fatalf("the help: status %d\n%s%s", help.status, help.stdout, help.stderr)
	}
}

// With no --config the answer names the default file by its place, and
// is the same with no home directory to find.
func TestModelFlagRefusalNeedsNoHome(t *testing.T) {
	with := modelFlagRemoved("").Error()
	t.Setenv("HOME", "")
	without := modelFlagRemoved("").Error()
	if with != without || !strings.Contains(with, "~/.config/nagent/config.toml") {
		t.Errorf("with a home:\n%s\nwithout:\n%s", with, without)
	}
	if got := modelFlagRemoved("/x/alt.toml").Error(); !strings.Contains(got, "[model] set names in /x/alt.toml") {
		t.Errorf("a named file: %s", got)
	}
}

// A child whose model settings file cannot be used — not there, or not
// loading — stops with model_set_missing before any backend is called,
// the child on the default file like the one on a named file, and says
// which file and why (design §23.4).
func TestWorkerChildStopsWhenItsModelSettingsFileCannotBeUsed(t *testing.T) {
	for i, tc := range []struct {
		name, set string
		spoil     func(t *testing.T, path string)
		words     []string
	}{
		{"a named file gone", "alt", remove, []string{"does not exist", "now: main"}},
		{"a named file that does not parse", "alt", garble, []string{"parse "}},
		{"a named file that does not resolve", "alt", unresolve, []string{"[backend.<name>]"}},
		{"the default file gone", config.DefaultModelSet, remove, []string{"does not exist", "now: alt"}},
		{"the default file that does not parse", config.DefaultModelSet, garble, []string{"parse "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newCharEnvWith(t, altSet)
			spec := setSpec(t, e, tc.set)
			spec.RunID = fmt.Sprintf("20261208T100000Z-0000f0%02d", i)
			file := tc.set
			if file == config.DefaultModelSet {
				file = configtest.Main
			}
			path := config.ModelSetPath(e.config, file)
			tc.spoil(t, path)
			r, runDir := runWorkerChildProc(t, e, reportTurns, spec, "")
			if r.status == 0 || strings.TrimSpace(r.calls) != "" {
				t.Fatalf("status %d, calls %q\n%s", r.status, r.calls, r.stderr)
			}
			if info, _ := worker.ReadChildInfo(runDir); info.Stopped != worker.ReasonModelSetMissing {
				t.Fatalf("%+v\n%s", info, r.stderr)
			}
			for _, want := range append(tc.words, path, bounceSettles, fmt.Sprintf("model_set %q", tc.set)) {
				if !strings.Contains(r.stderr, want) {
					t.Errorf("want %q in:\n%s", want, r.stderr)
				}
			}
		})
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func garble(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("[backend.x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func unresolve(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("[model.main]\nname = \"m\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A child reads the one model settings file its run uses: on a named
// file it runs though the file [model] set names is broken or gone
// (design §23.4).
func TestANamedChildRunsBesideABrokenDefault(t *testing.T) {
	for i, spoil := range []func(*testing.T, string){garble, remove} {
		e := newCharEnvWith(t, altSet)
		spec := setSpec(t, e, "alt")
		spec.RunID = fmt.Sprintf("20261208T100000Z-0000f1%02d", i)
		spoil(t, config.ModelSetPath(e.config, configtest.Main))
		if _, err := config.Load(e.config); err == nil {
			t.Fatal("the fixture loads whole; it must not")
		}
		r, runDir := runWorkerChildProc(t, e, reportTurns, spec, "")
		if r.status != 0 {
			t.Fatalf("status %d\n%s", r.status, r.stderr)
		}
		if calls := recordedCalls(t, r.calls); len(calls) == 0 || calls[0].Model != "alt-model" {
			t.Fatalf("the child ran on %+v", calls)
		}
		if info, _ := worker.ReadChildInfo(runDir); info.Stopped != "" {
			t.Fatalf("%+v", info)
		}
	}
}

// config.toml's own faults stop a child as a configuration that does not
// load, whatever its model settings file (design §23.4).
func TestAChildStopsOnAFaultInConfigToml(t *testing.T) {
	e := newCharEnvWith(t, altSet)
	spec := setSpec(t, e, "alt")
	spec.RunID = "20261208T100000Z-0000f200"
	text, err := os.ReadFile(e.config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.config, append(text, []byte("\n[agent]\nmax_turns = -1\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	r, runDir := runWorkerChildProc(t, e, reportTurns, spec, "")
	if r.status == 0 || strings.TrimSpace(r.calls) != "" || !strings.Contains(r.stderr, "max_turns") {
		t.Fatalf("status %d, calls %q\n%s", r.status, r.calls, r.stderr)
	}
	if info, _ := worker.ReadChildInfo(runDir); info.Stopped != "" {
		t.Fatalf("a fault in config.toml was recorded as %q", info.Stopped)
	}
}

// An evaluation child reads each perspective's model settings file by its
// name: one that cannot be used stops the child with model_set_missing
// before any call, naming the perspective whose own file it was (design
// §23.4).
func TestIntakeChildStopsWhenAPerspectivesFileCannotBeUsed(t *testing.T) {
	for i, tc := range []struct {
		name  string
		spoil func(*testing.T, string)
		word  string
	}{
		{"gone", remove, "does not exist"},
		{"does not parse", garble, "parse "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newCharEnvWith(t, altSet)
			spec := intakeSpec(t, e, fmt.Sprintf("20261208T100000Z-0000f3%02d", i))
			alt := setSpec(t, e, "alt")
			spec.Intake.Perspectives[1].ModelSet = "alt"
			spec.Intake.Perspectives[1].Dests = alt.Dests
			path := config.ModelSetPath(e.config, "alt")
			tc.spoil(t, path)
			r, runDir := runWorkerChildProc(t, e, []scriptTurn{{Text: approveJSON}}, spec, "x")
			if r.status == 0 || strings.TrimSpace(r.calls) != "" {
				t.Fatalf("status %d, calls %q", r.status, r.calls)
			}
			if info, _ := worker.ReadChildInfo(runDir); info.Stopped != worker.ReasonModelSetMissing || info.Perspective != "scope" {
				t.Fatalf("%+v\n%s", info, r.stderr)
			}
			for _, want := range []string{tc.word, path, `the perspective "scope"`} {
				if !strings.Contains(r.stderr, want) {
					t.Errorf("want %q in:\n%s", want, r.stderr)
				}
			}
		})
	}
	// The default file broken: the perspectives that follow the taking
	// runbook stop the same way, and no perspective is named.
	e := newCharEnvWith(t, altSet)
	// The destinations are taken while the file still loads, as the
	// worker took them.
	spec := asTheWorkerWrites(t, e, intakeSpec(t, e, "20261208T100000Z-0000f399"))
	garble(t, config.ModelSetPath(e.config, configtest.Main))
	r, runDir := runWorkerChildProc(t, e, []scriptTurn{{Text: approveJSON}}, spec, "x")
	if info, _ := worker.ReadChildInfo(runDir); r.status == 0 || strings.TrimSpace(r.calls) != "" || info.Stopped != worker.ReasonModelSetMissing || info.Perspective != "" {
		t.Fatalf("status %d, calls %q, %+v\n%s", r.status, r.calls, info, r.stderr)
	}
}

// A runbook naming a model settings file that does not load makes the
// whole set invalid, like one naming a file that is not there; the
// problem says the file and why, or the place and the names there
// (design §23.4).
func TestARunbookSetNamingAFileThatCannotBeUsedIsInvalid(t *testing.T) {
	tg, proj := opsTargetWith(t, modelSetsConfig)
	for _, name := range []string{"onlocal", "onmixed"} {
		p, err := tg.planSave(name, fixRunbook(proj, "can = [\"read_project\"]\nmodel_set = \""+strings.TrimPrefix(name, "on")+"\""), 1000, 5)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tg.apply(p, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := loadRunbookSet(); err != nil {
		t.Fatal(err)
	}
	path, _ := config.DefaultPath()
	local := config.ModelSetPath(path, "local")
	garble(t, local)
	_, err := loadRunbookSet()
	if err == nil || !strings.Contains(err.Error(), `onlocal: model_set "local" cannot be used`) || !strings.Contains(err.Error(), "parse "+local) {
		t.Fatalf("a file that does not parse: %v", err)
	}
	if strings.Contains(err.Error(), "onmixed") {
		t.Errorf("a runbook on a file that loads is called a problem: %v", err)
	}
	remove(t, local)
	_, err = loadRunbookSet()
	for _, want := range []string{`onlocal: model_set "local" cannot be used`, local + " does not exist", "now: main, mixed", `or "default" for the one its [model] set names`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("a file that is not there: want %q in: %v", want, err)
		}
	}
	out, err := runCmd(t, "worker", "runbooks")
	if err == nil || !strings.Contains(out, local+" does not exist") {
		t.Fatalf("`nagent worker runbooks`: %v\n%s", err, out)
	}
}

// A config.toml of the shape before the model settings had their own
// file does not load, so the worker starts nothing — and what it says
// names `nagent migrate` (design §23.10).
func TestTheWorkerSaysToMigrateAnOldShapeConfiguration(t *testing.T) {
	ledgerHome(t, "")
	path, _ := config.DefaultPath()
	// The whole configuration in config.toml, as before.
	if err := os.WriteFile(path, []byte(ledgerConfigText("")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRunbookSet(); err == nil || !strings.Contains(err.Error(), "nagent migrate") || !strings.Contains(err.Error(), path) {
		t.Fatalf("the worker's load: %v", err)
	}
	if _, err := preflightDirs(); err == nil || !strings.Contains(err.Error(), "nagent migrate") {
		t.Fatalf("preflight: %v", err)
	}
	out, err := runCmd(t, "worker", "runbooks")
	if err == nil || !strings.Contains(out+err.Error(), "nagent migrate") {
		t.Fatalf("`nagent worker runbooks`: %v\n%s", err, out)
	}
	if _, err := runCmd(t, "worker", "install"); err == nil || !strings.Contains(err.Error(), "nagent migrate") || !strings.Contains(err.Error(), "does not load") {
		t.Fatalf("`nagent worker install`: %v", err)
	}
}
