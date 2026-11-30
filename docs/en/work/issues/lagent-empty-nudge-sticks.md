**Title:** The nudge after an empty response rides every later round of the turn

**Repository:** nlink-jp/lagent (found at 8c9ad65; still there at 10237de, which the line numbers below refer to)

## What happens

After an empty completion the loop re-sends the request with `emptyNudge` appended ("Reply now: give your final answer as text, or call a tool."), when `emptyAsked > 0` (`internal/agent/agent.go:893`). `emptyAsked` is set by the re-ask (`:943`) and never reset. Once one re-ask has happened, every later round of the same turn — after the model answered with a tool call, after the tool's result — is sent with the nudge too.

## Why this looks unintended

The comment beside it, and ADR-0007's second amendment, describe the line as the re-send's: "A re-send after an empty completion carries a transient nudge". After a response with content there is nothing to nudge, and the line pushes the model to end the turn while it is working through tool calls.

## Asked

Please send the nudge with the re-send alone — for example a flag set by the re-ask and cleared when the request carrying the nudge goes out — keeping `emptyAsked` as the per-turn bound. A test where an empty response is followed by a tool call and then text would pin it: the request after the tool's result carries no nudge.
