// Command telemetry-bench runs two nagent binaries on the same fixed,
// read-only prompts and compares what they record (design §19.8): the
// version-by-version report of agent-report, and its own tally of the
// records design §19 added — the prompt's composition, whether the
// prefix and the conversation changed, and how long each call took.
//
//	telemetry-bench -a <binary> -b <binary> -config <file> [-config-a <file>] [-mcp off|on] [-runs N] -max-calls N -call-tokens N [-yes]
//
// Without -yes it prints the estimate and what it would run, and runs
// nothing: the operator reads it and, agreeing, runs it again with -yes.
// The configuration decides the models, paid or local; the estimate
// names them and says whether the children's audit events also go to a
// remote destination.
//
// The estimate reads -config as this tree reads it: config.toml and the
// model settings file it names. A version from before the model settings
// file (v0.11.0 and earlier) cannot read that pair, so -config-a hands A
// a configuration of its own; the bench cannot read it and does not
// compare the two.
//
// Each run copies the fixture project to a directory of its own, gives
// the child a state root of its own (NAGENT_STATE_DIR) and runs
// `<binary> --config <file> --read-only --mcp <off|on> -p <prompt>` there,
// A and B taking turns. A run's main calls are counted when it ends; once
// -max-calls is reached no further run starts. A child over -timeout, or
// running when the bench is interrupted, is sent SIGINT and killed if it
// has not ended five seconds later; it runs in a process group of its own,
// so a terminal's Ctrl-C reaches the bench, not the child. A second
// interrupt or SIGTERM is not acted on while the bench waits for the
// children (five seconds) and agent-report (one minute).
//
// What it leaves: everything it makes is under one directory from
// os.MkdirTemp, removed at the end, also after an interrupt. The children's
// usage records are copied to the real state root's sessions, under the
// project <working directory>/telemetry-bench, so that gem-usage-lens sees
// the spend. It never runs `nagent worker` and never touches launchd.
//
// Limits (design §19.12): a child, like any session, runs the sandbox's
// self-check at its start, which places probe files in the project copy,
// directly under home and in /private/tmp and removes them. The bench
// does not separate these: doing so would change what is measured.
//
// Build with `make telemetry-bench` (dist/telemetry-bench). The report
// needs agent-report v0.5.0 or later (--by-version); -agent-report names
// another binary.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	o, err := parseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "telemetry-bench:", err)
		os.Exit(2)
	}
	if err := bench(ctx, o, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "telemetry-bench:", err)
		os.Exit(1)
	}
}
