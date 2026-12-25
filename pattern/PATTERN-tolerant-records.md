# PATTERN-tolerant-records

No reader of a Go-written JSON record refuses an unknown key, and a rewrite keeps the keys it does not know.
A long-lived process on an older binary then neither halts on, nor drops, a key a newer binary wrote.

- A rewrite goes through `internal/state`, which keeps the keys its type does not know;
  its package doc holds the merge rules and their bound.
  A type that keeps them itself is the other way, as `board.json`'s `storeFile` and `Task` do.
- A read-only decode outside `internal/state`, such as batten cleanup's judge of committed bytes, is allowed.
  It rewrites nothing.
- Agent-written contract files stay strict where a run acts on them, since no binary rewrites them:
  a batch attempt's `report.yaml`, the arbiter's `verdict.yaml`, plan and recipe files.
  The one tolerant read is `loomengine.ParseArbiterAttemptDir`, which reads a `verdict.yaml` from a finished run's commit:
  it serves a report over runs that other builds wrote, and nothing acts on the verdict.
- The scan covers only `encoding/json`'s `DisallowUnknownFields`;
  `yaml.v3`'s `KnownFields` is outside it.
  An agent-written JSON contract that needs strictness validates its keys some other way.

## Enforcement

`cmd/lym/tolerantrecords_test.go` parses every production `.go` file.
It fails, naming file and line, on a call expression whose selector is `DisallowUnknownFields`.
A comment or a string naming the method is never a finding.
