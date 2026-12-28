# PATTERN-tolerant-records

No reader of a Go-written JSON record refuses an unknown key, and a rewrite keeps the keys it does not know,
so a long-lived process on an older binary neither halts on nor drops a key a newer binary wrote.

- A rewrite goes through `internal/state`, whose package doc holds the merge rules and their bound.
  A type that keeps unknown keys itself is the other way, as `board.json`'s `storeFile` and `Task` do;
  it reads and writes them through the functions of `lymnet/jsonkeep`, which also holds the merge.
- A read-only decode outside `internal/state`, such as batten cleanup's judge of committed bytes, is allowed.
- Agent-written contract files stay strict where a run acts on them, since no binary rewrites them:
  a batch attempt's `report.yaml`, the arbiter's `verdict.yaml`, plan and recipe files.
  The one tolerant read is `loomengine.ParseArbiterAttemptDir`, over finished runs that other builds wrote,
  and nothing acts on the verdict.
- Bound: the scan covers only `encoding/json`'s `DisallowUnknownFields`, not `yaml.v3`'s `KnownFields`.
  An agent-written JSON contract that needs strictness validates its keys some other way.

`TestTolerantRecords_NoStrictJSONDecode` in `cmd/lym` fails on a production call of `DisallowUnknownFields`.
