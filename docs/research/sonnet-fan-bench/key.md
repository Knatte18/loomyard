# Blind key

Each `verdict.md` labels its two reviews A and B.
The order was drawn from the first hex digit of `sha256("sonnet-fan-bench:judge:<input>")`:
`0` to `7` put the Opus round under A, `8` to `f` put it under B.

| Input | Digit | A | B |
| --- | --- | --- | --- |
| code-spawn-fits-window | 4 | Opus | Sonnet |
| code-sensitive-path-commit-guard | 3 | Opus | Sonnet |
| discussion-push-retry-not-halt | 9 | Sonnet | Opus |
| plan-push-retry-not-halt | c | Sonnet | Opus |
| discussion-raddle-recipe | 9 | Sonnet | Opus |
| plan-raddle-recipe | 3 | Opus | Sonnet |
