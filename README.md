# nagent

An agent runtime for macOS that works with Vertex AI Gemini and with local LLMs served over an OpenAI-compatible API, from one command. It brings together what gem-agent and lagent do: an auditable agent loop (read, edit, shell, MCP, approval) behind a kernel-enforced sandbox, with an approval ladder whose model tier evaluates risk.

The design is in [docs/en/INDEX.md](docs/en/INDEX.md).

## Build

```bash
make build
```

The binary is written to `dist/nagent`. `make check` runs vet, lint, the tests, the documentation checks and the release-gate self-test.

## Supported platform

macOS on Apple silicon (arm64) only. The sandbox is built on `sandbox-exec` (Seatbelt).

## License

MIT — see [LICENSE](LICENSE).
