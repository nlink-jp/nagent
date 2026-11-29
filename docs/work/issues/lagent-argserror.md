**Title:** ArgsError is set by the OpenAI client but never read, so a tool runs with nil arguments

**Repository:** nlink-jp/lagent (found at 8c9ad65)

## What happens

When the model's tool-call arguments are not a JSON object, the OpenAI-compatible client sets `ToolCall.Args = nil` and records the reason in `ToolCall.ArgsError` (`internal/llm/openai.go:636`). The field's comment states the contract: the executor returns the reason to the model and does not run the tool (`internal/llm/types.go:34-39`).

No code outside `internal/llm` and the session tests reads `ArgsError`. The agent passes the call on as usual, so the approval ladder and the tool see a call with no arguments.

## Evidence

```
$ grep -rn ArgsError --include='*.go' . | grep -v _test.go
internal/llm/types.go:34:	// ArgsError is set when the model's arguments were not a JSON
internal/llm/types.go:39:	ArgsError string `json:"args_error,omitempty"`
internal/llm/openai.go:636:			tc.ArgsError = fmt.Sprintf("arguments are not a JSON object: %v", err)
```

## Proposed change

Read `ArgsError` in the executor before the approval ladder. For a call that has it, return the reason to the model as the tool result, record it in the transcript, and run neither the approval nor the tool. Add a test that pins all three.
