# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/).

## [0.1.0] - Unreleased

### Added

- The project scaffold: the root command answers `--version`.
- gem-agent 97eb24f's `cmd/` and `internal/`, the manual and reference
  documents, the configuration samples and the development tools, with
  product names, environment variables and the project file renamed to
  `nagent`, `NAGENT_` and `.nagent.toml`. The write lane and the file tools
  keep protecting `.gem-agent.toml` and `.lagent.toml` too, since the older
  runtimes may open the same projects.
- The RFP, architecture, detailed design and development plan (English and
  Japanese), and ADR-0001 (gem-agent and lagent are the starting points,
  pinned by commit).
