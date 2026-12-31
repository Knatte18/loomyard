# Bug hunt: data races and tests that depend on order

```yaml
date: 2026-12-31
commit: c65337f8f
by: hunt-data-races, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; `run-state-read-unlocked`, `board-read-episode-race`, `spawn-refusal-test-order`, `logger-test-empty-trace-id`,
  `placement-test-drain-count`, `share-test-clock-race` and `stage-reporter-test-race` are fixed;
  the other two filed faults are not yet acted on,
  and whether race runs become a tier of their own is not decided.
```

A hunt for memory that two goroutines of one process share without a lock, and for tests that pass only in one order.
Every package's tests of `tier0` to `tier2` ran once under Go's race detector and twice in shuffled order.

- **Two races are in production code.** Neither was seen to do harm beyond a wrong log line.
- **Four races are in tests alone.** Each fails other tests of its package under the detector.
- **Two tests depend on order**, and one more fails when the machine is busy.
- **No run of the packages as they stand printed a race in production code.**
  Both production races were found by reading and then shown by a temporary test.

## The gate takes the flags

`lym gate test` hands every word after `--` to `go test`, so no option is missing:

```sh
lym gate test --tier 1 ./internal/lock -- -race
lym gate test --tier 1 ./internal/lock -- -shuffle=7177
```

The gate knows `-race` and then judges no cost baseline.
The farm takes such a run, since it has a C compiler.
Tests the farm cannot run are run on the calling machine under the same flags, but only when the farm's part passed.

A `-count=2` would not give two orders: Go shuffles once for the whole process.
So each shuffled round was a run with a seed of its own.

## Filed

Most harmful first. All are in the project `harness-checkup`.

| Note | Fault |
|---|---|
| `run-state-read-unlocked` | `Stop` and `Send` on a session's run touch `Run.state` while `Wait` uses it in another goroutine. The seat engine does both. |
| `board-read-episode-race` | Two board reads at once in the dobby's process race on a counter of failed reads, while a file beside the board does not read. |
| `spawn-refusal-test-order` | A test of `internal/shedtransient` leaves a spawn refusal noted for the whole process, and another fails after it. |
| `logger-test-empty-trace-id` | A test helper of `internal/logger` leaves the process with an empty trace ID, and a later test fails. |
| `placement-test-drain-count` | A row of `TestPlacement` in `internal/gatecli` fails when a grant is held up for some milliseconds. |
| `relay-test-lock-release-race` | Two rows of `internal/slackengine`'s relay test release one lock from a timer and from a cleanup. |
| `relay-test-dial-count-race` | A row of the same test shares a count that only a file lock orders. |
| `share-test-clock-race` | A test of `lymnet/farmserve` moves its clock while a goroutine reads it. |
| `stage-reporter-test-race` | A test of `internal/loomcli` reads a buffer that a goroutine writes to later. |

Each note holds both stacks or the failing output, the command that shows it, and a fix.
Both order faults failed again when their package ran alone with the same seed.
The placement fault failed once by itself, in the second shuffled round.
300 repeats of the test alone passed, and a delay put into its fake gave the same failure.

## Should race runs be a tier of their own?

Yes, as a tier run by hand or once a week, and not at a task's or a landing's gate.

The 308 packages with tests ran in five parts, one after another, on one farm machine that other runs used too.
The figures are the wall seconds of each part as the gate reports them.

| Part | Packages | Race | Shuffled, first round | Shuffled, second round |
|---|---|---|---|---|
| With the tmux tests, `tier0` to `tier2` | 14 | 323.0 | 116.0 | 244.7 |
| Second, `tier0` and `tier1` | 73 | 87.5 | 74.5 | 86.8 |
| Third, `tier0` and `tier1` | 73 | 69.4 | 23.6 | 39.0 |
| Fourth, `tier0` and `tier1` | 74 | 69.5 | 35.5 | 53.5 |
| Fifth, `tier0` and `tier1` | 74 | 91.3 | 41.7 | 99.0 |
| All | 308 | 640.7 | 291.3 | 523.0 |

- The load of other runs moved the times: the second shuffled round took 1.8 times as long as the first.
  The race runs took 2.2 times as long as the first round and 1.2 times as long as the second.
- A part that failed left out the tests the farm lacks a program for, which a passing part ran on the calling machine.
  So the first and fifth race runs did slightly less than their first shuffled round.
  In the first race run `cmd/lym` was also killed partway; alone it later took 33.4 seconds.
- `internal/gatecli` alone took 285 seconds under the detector,
  so a race run of the whole tree in one call takes about five minutes or more.
  That one call was not tried.
  The landing runs of `tier2` in the two days before took 83 to 124 seconds on that machine,
  so a race run at the landing gate would more than double the wait for every landing.

Before such a tier can pass:

- The four races in tests must be fixed, since each fails its package.
- `TestTestOnlyCode_EveryProductionFunctionIsReachableFromAMain` in `cmd/lym` must be left out.
  With it, `cmd/lym`'s test binary passed the gate's limit of 4096 MB and was killed; without it the package passed.
- Rows that cap a child's memory at 256 MB must be left out or given a higher cap:
  three of `TestRunAlone` in `internal/testcover` and two of `TestRunMemoryCapped` in `internal/proc`.
  The detector reserves more memory than that as the child starts, so they fail without any race.

A shuffled run does the same work as a plain one.
Once the two order faults are fixed, the same weekly run can take a new seed each time and so find new ones.

## Tried without a fault

- **The detector over every package.** Apart from the four races in tests, it printed nothing.
  The tests the farm could not run were run on the calling machine under the detector and passed.
- **Shuffled order.** Two seeds over every package gave the two order faults and the placement failure, nothing more.
- **Reading.** Five readers followed the goroutines, locks and package variables of the packages that start goroutines.
  They found the shared state guarded by a mutex, a channel, an atomic or a `sync.Once` in these areas:
  - the gate, its slots, the farm caller and the child processes;
  - the dobby, the orch, the background pushers and the autonomy module;
  - mail, Slack, the hub view and the seat engine's own state;
  - the run loop, landing, fabric, git and the locks;
  - `lymnet`: the farm server, its wire, the listener and the peer service.

## Read and not shown

No note was filed for these.

- `Tied.job` in `internal/proc/tied_windows.go` is written after the child starts, and a cancelled context can read it before that.
  A kill would then miss the child's own children.
  It exists on Windows alone, and no Windows machine was at hand.
- `useDisk` in `lymnet/farmserve/scheduler.go` writes `s.disk` without the lock just after two goroutines started that may read it.
  They reach the read only after a whole release has arrived, so no real way to hit it was found.
- `foreignRecordReads` in `internal/boardengine/foreign.go` has the same fault as the variable in `board-read-episode-race`, and the note names it.

## Not tried

- **`lym` as a child process.** Tests that start `lym` use a binary built without the detector.
  So the dobby, the mail server and the other daemons were watched only where a test runs their code in its own process.
- **The call graph test of `cmd/lym`** named above.
- **The tests of `tier3` and above**, which need a real agent, GitHub, a release or a tent.
- **Windows.** All runs were on Linux.
- **More seeds.** Two orders find a test that depends on one other test about three times in four.
- **Tests in parallel with others.** Shuffling changes the order in which tests start,
  and does not show every way parallel tests can meet.
