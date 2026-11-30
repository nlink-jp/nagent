**Title:** A tool call whose arguments are `null` runs on the tool's defaults

**Repository:** nlink-jp/lagent (found at 8c9ad65; still there at 10237de, which the line numbers below refer to)

## What happens

`accumulator.response` decodes each tool call's arguments with `json.Unmarshal([]byte(raw), &args)` into a `map[string]any` (`internal/llm/openai.go:644`). For the text `null`, `json.Unmarshal` returns no error and leaves the map nil. `ArgsError` stays empty and `Args` is nil, so the executor runs the tool as if it had been called with no arguments: on its defaults.

## Why this looks unintended

ArgsError exists so that a call whose arguments are not a JSON object is refused with the reason, never run on guessed or default arguments (lagent#2). `null` is not an object, and the call is not refused. The neighbouring case — arguments that never began, cut by the output limit — is already refused with `ArgsNotBegun` for the same reason.

## Asked

Please treat a nil map after a successful decode as an ArgsError, for example "arguments are null, not a JSON object". A test with a streamed tool call whose arguments are `null` would pin it: the call carries an ArgsError and no Args.
