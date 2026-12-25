# PATTERN-file-length

A production Go file stays short, since an agent reads a file whole and a long one costs every run that touches it.

## Rule

- A production Go file under `internal/`, `cmd/` or `lymnet/`, one whose name does not end in `_test.go`,
  holds at most 1000 lines.
- A file over the cap when the cap came in is listed in a ratchet with its line count, and may only shrink.
  A change that shrinks a listed file lowers its entry to the new count.
  A listed file that reaches the cap or less, or is split or removed, leaves the list.
- No file joins the list: a new file, or one at or under the cap, stays at or under it.

## Enforcement

`cmd/lym/filelength_test.go` counts the lines of every production Go file under `internal/`, `cmd/` and `lymnet/`.
It fails for a file past the cap that the ratchet does not list, and for a listed file past its entry.
It also fails for an entry whose file shrank below it, reached the cap, or is gone, naming the edit to the list.
The guard runs in the `card` and `batch` gates of a change that touches a Go file, and at landing,
so a break fails the card that brings it.

- Bound: a test file, a file under `testdata` and a Go file outside `internal/`, `cmd/` and `lymnet/` are not counted.
- Bound: the guard cannot tell a new ratchet entry from one listed when the cap came in,
  so a new file past the cap with its own entry passes;
  review holds the list closed.
