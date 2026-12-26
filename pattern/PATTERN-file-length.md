# PATTERN-file-length

A production Go file under `internal/`, `cmd/` or `lymnet/`, one whose name does not end in `_test.go`,
holds at most 1000 lines, since an agent reads a file whole and a long one costs every run that touches it.

A file over the cap when the cap came in is listed with its line count in `fileLengthRatchet`, and may only shrink.
A change that shrinks a listed file lowers its entry to the new count.
A listed file that reaches the cap or less, or is split or removed, leaves the list.
No file joins the list: a new file, or one at or under the cap, stays at or under it.

## Enforcement

`cmd/lym/filelength_test.go` fails for an unlisted file past the cap, a listed file past its entry
and a stale entry, naming the edit to make.
It runs in the `card` and `batch` gates of a change that touches a Go file, and at landing.

- Bound: a test file, a file under `testdata` and a Go file outside those directories are not counted.
- Bound: the guard cannot tell a new ratchet entry from an original one,
  so a new file past the cap with its own entry passes; review holds the list closed.
