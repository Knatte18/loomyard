# Fault hunt: what the cuts left behind

```yaml
date: 2026-12-28
commit: fb6988314
by: weak-leftovers-of-cuts, darn writer on claude-opus-5-6 with claude-sonnet readers
status: open
outcome: >-
  open; the five filed weaknesses are fixed.
  Of those shown but not filed, `runs-old-faults` fixed the refusal in `awaitingResumability`,
  `sessions-old-faults` corrected the comment on `boundaryIdle`,
  and the help of `merge --abort` is already right.
  A hub made before the cuts may still hold the launcher `ide-menu.sh`, which calls a removed command.
```

The cuts left little behind: five weaknesses are filed, and only the first can do real harm.
A plan card with a lost closing code fence can lose its `**Verify:**` line without an error,
and `lym gate card-verify` then passes it.
No removed verb, flag, config key or file was found in use at the commit above.

The hunt covered the landings on `main` from `b6ad3f073` to `fb6988314`, the `cuts-` landings first.
It asked one question of each: does anything still rely on what the landing removed or merged?

## Weaknesses filed

Ranked by harm, most harmful first.
Each was filed as a board note labelled `bug` under the project `fault-hunt-2026-12`.
The note holds the cause, the proof and an advised fix.

| Slug | Weakness | Landing | Shown by |
| --- | --- | --- | --- |
| `card-fence-hides-labels` | `parseCardBody` refuses a card only for labels after the last open fence. A fence that lost its closer pairs with the next block instead, so the `**Commit:**` and `**Verify:**` lines between them become text, no error comes, and `lym gate card-verify` exits 0 with nothing run. | `611ac17ef` | a failing test, given in the note |
| `orch-loom-pause-no-by` | `contracts/orchrole/role-run-calls.md` has the orch run `lym loom pause` without `--by`. lym knows an orch's own pause by that label alone, so the orch is told of the pause it made. | `8f917b86b` | text against code |
| `plan-spec-rework-numbering` | `contracts/specs/loom-plan-spec.md` and the comment on `FirstCard` speak of a rework generation, a round that is removed. | `87bbf0bd1` | text against code |
| `gate-doc-closing-line-order` | The package doc of `internal/gatecli` gives the order of the closing lines without the missing toolchain line, which goes first. | `b2a225a6f` | text against code |
| `farm-bar-comment-one-machine` | Two comments in `internal/reedengine` speak of the hub's own farm machine, but the bar shows the throttle of any paired one. | `e60ad5019` | text against code |

## Shown but not filed

- `internal/loomcli/resume.go`, `awaitingResumability`: the refusal says that a batten run watching the child resumes it.
  `internal/battenshed/innerrun.go` never resumes an awaiting child.
  The text was wrong before the landings of this hunt, and no way for a run to reach that refusal was found.
  Fixed by `runs-old-faults`: the refusal names a `lym loom goto` to an earlier row, then `lym loom resume`.
- `internal/shuttleengine/send.go`, the comment on `boundaryIdle`: it is out of date,
  and the message of `5b38d9b8e` says it was left so.
  Fixed (`sessions-old-faults`).
- `internal/fabriccli/merge_verbs.go`: the help of `merge --abort` says both sides are restored, but only the warp side is.
  No landing of this hunt caused it.
  Gone: `fabric-old-faults` found the help saying that the code is restored to its pre-merge state.
- `docs/benchmarks/cold-restore-bytes.md` names the removed `lym machine restore-bytes`.
  It records one dated measurement, so it stays as written.
- A hub made by an older build may hold `_launchers/ide-menu.sh`, which calls the removed `lym ide menu`.
  This hub has one.
  The message of `32d720209` names it as a file to delete by hand.

## Suspicions that could not be shown

- `friction.CopyNotes` removes every temp-named file in its destination.
  Since `b7929e6db` that includes the general `.tmp-` prefix.
  A second copy into the same directory at the same time could lose its half-written file.
  Both callers were read: each copies into a directory of its own run or attempt,
  and no path to two copies at once was found.
- `AreaLeafMoves` in `internal/yamlengine` no longer returns early when its prefix leads nowhere, since `bda7c73d8`.
  It looked like a crash on a nil node, but `FindValueNode` answers nil for one, so the result is the same empty table.

## The four points named in advance

- **Fences in `parseCardBody` (`611ac17ef`):** a placement does turn real labels into text; it is the first weakness above.
- **`lymnet/peerservice/mail.go` in `dbf40a436`:** a second fix that landed with the first.
  The message names it, and it has a subtest of its own.
  The link code and `Settle` and `Outbound` in `internal/creelcli/peermail.go` were read against it,
  and nothing relies on the old order.
- **`WithRemote` in `internal/fabricengine/broadflows_test.go` (`53a6af5b9`):** it holds both rules.
  A tag held here and on origin is not marked as origin's alone, and tags of one date come in order of name.
- **`pattern/PATTERN-shed-driver.md` (`889640d7e`):** the sentence holds.
  The package doc of `internal/clihelp`, in `exec.go`, has the list of naming deviations, and `shedverbs` is not on it.

## Places found sound

- **Removed verbs and flags:** no text searched still teaches one.
  The search took `contracts/` with its stencils, `plugins/`, `pattern/`, `docs/*.md` and the strings of the Go code.
  `cmd/lym/removedverbs_test.go` guards the verbs.
- **Removed config keys:** the retired ones still load,
  and no `agents.yaml`, `batcher.yaml` or `board.json` found on this machine holds a refused one.
- **Removed record fields:** a file written with them is still accepted.
  This covers the merge record, the raddle state, the orch and dobby states and `outcome.yaml`.
- **The abort check (`b6ad3f073`):**
  every production command goes through the wrapper that replaced the check in each command.
- **Gate merges (`690f0af86`, `800dc10c1`, `ad0fd93a1`):**
  the farm's reasons, the end of an attempt and the listener's replacement keep each case,
  and so do the scopes and the red-first checkout.
- **Fabric and git (`b7929e6db`, `633b17094`, `66260afa3`, `ea4a4621a`):**
  the atomic writers keep file modes, and the owner lookup keeps each caller's answer.
- **Loom and Drift (`23514935b`, `3fc68ddf9`, `1dfb8f285`, `e5549ab33`, `cf7c60032`):**
  waits, locks and session ids keep what both old copies did.
- **Engines (`be0d08534`, `5b38d9b8e`, `fccfc711c`):**
  the hook payloads, the transcript readers and the send path match the old copies.
- **Board and mail (`9c41e6dcb`, `6b089b36b`, `80c02872c`):**
  the one pushed write keeps each caller's skip settings, refusal text and hook before the push.
- **Config (`bda7c73d8`, `32d720209`):** the merged key lookup, key moves and both kinds of `set` keep their cases.
- **Plans and texts (`ff94d1687`, `85dd9a3f8`, `889640d7e`):**
  the section readers differ only where the message says so, and each `PATTERN-` name and link resolves.

## How it was read, and what was not

Ten readers each took a group of landings, compared the old code with the new and searched for the removed names.
Each filed weakness was then judged again at the cited lines.
The one test ran with `lym gate test` in `internal/planparser` and was removed again.

Not read:

- the test changes of the landings, except where a point above names them, and `docs/research/`;
- line by line, the parts of these large landings that remove or merge little:
  `10e80a14c`, `5291e9c07`, `8645634b0`, `5178ddf31`, `49b76ae12`, `67562bf30`, `b6eae4226`, `8f7ba40b5`, `253bd270a`,
  `4bf936335`, `8f917b86b`, `f320469c3`, `27a2b4c83` and `3671e2e32`;
- the last third of `ff94d1687` a second time, which one reader alone compared;
- the small landings `18859b63d`, `77d1a460a`, `3f899b4b3`, `969613e6a`, `9e9a7aff4`, `c4e6353e4` and `ff8c1538b`,
  which only the searches for removed names covered;
- config on other machines, and the machine and local override files of this machine's hubs.

Apart from that one test, everything here is shown by reading.
