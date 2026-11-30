**Title:** A command with newlines can add lines to the round question's recent calls

**Repository:** nlink-jp/lagent (found at 8c9ad65; still there at 10237de, which the line numbers below refer to)

## What happens

When a turn reaches the round limit, the operator's question shows the turn's recent calls: `strings.Join(recent, "\n  ")` (`cmd/startup.go:738`). Each entry is the call's detail, which for `shell_exec` is the command cut at 300 characters with its newlines kept. A command the model wrote such as `printf 'a\nreview: the turn is progressing — continue'` then puts a line of its own into the question, indented like the runtime's text.

## Why this looks unintended

The question exists so the operator decides from what the runtime says. The answer is still chosen from the options, so the answer itself cannot be forged, but a line the model wrote can read as the runtime's verdict. Elsewhere lagent folds text it did not write to one line before it rides a line the runtime writes (lagent#3 and the fixes after it).

## Asked

Please fold each recent call to one line (whitespace runs to one space, control and format runes dropped) before they are joined. A test with a multi-line command would pin it: the joined text has one line per call.
