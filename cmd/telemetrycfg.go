package cmd

import (
	"path/filepath"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/telemetry"
)

// telemetryConfig is the sink's configuration from [telemetry] (design
// §6.1): the local log under the state root, the collector, and Cloud
// Logging with the project its table names.
func telemetryConfig(cfg *config.Config) (telemetry.Config, error) {
	t := cfg.Telemetry
	out := telemetry.Config{
		OTLP: telemetry.OTLPConfig{Enabled: t.OTLP.Enabled, Protocol: t.OTLP.Protocol, Endpoint: t.OTLP.Endpoint,
			Insecure: t.OTLP.Insecure, HeadersFile: t.OTLP.HeadersFile},
		CloudLogging: telemetry.CloudLoggingConfig{Enabled: t.CloudLogging.Enabled, Project: t.CloudLogging.Project},
	}
	if t.Local.Enabled {
		root, err := statedir.Root()
		if err != nil {
			return out, err
		}
		out.Local = telemetry.LocalConfig{Enabled: true, Dir: telemetryDir(root),
			MaxFileBytes: t.Local.MaxFileBytes, RetainDays: t.Local.RetainDays}
	}
	return out, nil
}

// telemetryDir is the local log's directory under a state root.
func telemetryDir(stateRoot string) string { return filepath.Join(stateRoot, "telemetry") }

// sessionUses is the assignment as a transcript records it (design §6.3).
func sessionUses(a backend.Assignment) []session.UseRef {
	var out []session.UseRef
	for _, u := range a.Uses() {
		d := backend.DestOf(u, u.Purpose == backend.Main)
		out = append(out, session.UseRef{Purpose: string(u.Purpose), Backend: u.Profile.Name,
			BackendKind: string(u.Profile.Kind), Model: u.Model, Dest: sessionDest(d)})
	}
	return out
}

// sessionDest is d as a transcript records it (design §30.3).
func sessionDest(d backend.Dest) *session.Dest {
	return &session.Dest{Kind: string(d.Kind), Project: d.Project, Location: d.Location, Bucket: d.Bucket, Origin: d.Origin}
}

// telemetryUses is the assignment as session.start names it (design §6.3).
func telemetryUses(a backend.Assignment) []telemetry.Use {
	var out []telemetry.Use
	for _, u := range a.Uses() {
		out = append(out, telemetry.Use{Purpose: string(u.Purpose), Backend: u.Profile.Name,
			BackendKind: string(u.Profile.Kind), Model: u.Model, Thinking: u.Thinking})
	}
	return out
}
