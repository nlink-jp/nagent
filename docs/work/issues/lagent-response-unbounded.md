**Title:** A streamed response from the server can grow without bound

**Repository:** nlink-jp/lagent (found at 8c9ad65; still there at 10237de, which the line numbers below refer to)

## What happens

The SSE reader bounds one line at 16 MiB (`internal/llm/openai.go:525`), but the accumulator appends every chunk's text and every tool call's argument delta (`:599`, `:618`) with no bound on the total. A server that keeps streaming — a misbehaving one, or something else answering on the configured port — grows the response in memory until the operator stops the turn.

## Why this looks unintended

The rest of the client treats the server's output as untrusted and bounded: error bodies are read to 64 KiB and 4 MiB and cut at 600 bytes, and a single line is capped. Only the sum of the lines has no cap, and no answer a turn can use is larger than a few tens of megabytes.

## Asked

Please count the bytes of text and arguments held and stop reading past a cap (nagent uses 64 MiB), with an error that says the response did not end. A test whose server streams past the cap would pin it.
