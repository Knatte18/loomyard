// Package driftengine owns regression around a task: the `drift` config module, the drift paths,
// and the records and the runs that the Drift rows read and write.
// Regression is no test tier, and `lym gate test` never runs it.
// It records a profile of the suite's behavior on the task's branch point and compares the task's code with it.
//
// # Config
//
// The `drift` config module is read from `drift.yaml`.
// `LoadConfig` loads the file strictly and refuses an unknown key, naming it.
// `drift.enabled` switches the Drift rows on.
// `drift.capture` and `drift.compare` are command steps, each written as `{command, dir, env, timeout_min}`.
// `drift.diff` is `lines` or `command`; under `command` the declared compare alone decides.
// `drift.key_patterns` are regular expressions with the named groups `key` and `value`, which key a captured line.
// `drift.volatile_files` and `drift.volatile_keys` name the capture files and line keys that the diff ignores.
// `drift.expect_model` and `drift.judge_model` are model specs.
// `drift.judge_interactive` makes the judge a session with the operator in its pane.
// `drift.judge_ask_parent` and `drift.judge_parent_timeout_min` route the judge's rulings to the run's parent.
// `drift.scope` is a task's regression scope, set in its board entry's `run_settings`.
// `drift.diff`, `drift.key_patterns`, `drift.volatile_files` and `drift.volatile_keys` are guard keys:
// only the hub's file sets may set them, and a task's run settings may not.
// `drift.capture` and `drift.compare` are executable keys:
// only the template and the hub's board default layer may set them.
// A step with keys but no command is invalid.
//
// A declared command holds `{baseline_dir}`, the directory the capture writes its profile files to.
// It may also hold `{meta_dir}`, the capture's metadata directory, where a harness writes provenance.
// Drift keeps that directory with the capture and never lists, compares or shows it to an agent.
// The retired `{skip_file}` placeholder is refused before any run.
// A step's `dir` resolves as a gate tier's `dir` does, and must be an existing directory.
// Every row and verb that runs a command takes its step from `Config.StepWithHubEnv`.
//
// # Paths
//
// `Paths` declares the drift paths under the anchor root, and `JudgeSnapshotDir` the judge snapshot's.
// The durable directory `_lym/drift/` holds the records, the expectation, the judgement file,
// the logs and the findings.
// The ephemeral directory `.lym/drift/` holds the rest, such as the capture record, the lock and the directories.
// A profile file holds a test's profile when its path, relative to its profile directory, is the test's name.
// The path may omit its last extension.
//
// # Records
//
// Every record is JSON, and a rewrite keeps the keys it does not know.
// Two durable records are guarded: `scope.json` and `judged.json`.
// `judged.json` holds the judge's stored rulings as exact tuples;
// under `command` it holds the rulings per case and code head.
// `scope.json` holds the recorded scope, `off` or `full`, and when the baseline was awaited or deferred.
// It also holds what the checks record, including the config's `drift.diff`, `drift.key_patterns`
// and volatile lists as first seen.
// Every field is optional, so a record written without one still reads.
// `WriteRecords` commits both files at once with the trailer `Drift-Records: <RecordsDigest>`.
// It holds one lock from its read to its commit, so of two writers at once neither loses the other's change.
// `ReadRecords` returns both files as of the newest commit that carries that trailer,
// and sets `Mismatch` when the files on disk digest differently.
// `WriteRecords` refuses over a mismatch, and only `RestoreRecords` clears one.
// A write stages both files under `.lym/drift/` before it touches the durable ones.
// So a write that stopped before its commit reads as `Interrupted`, not as a mismatch,
// and the next `WriteRecords` drops it.
// Without the staged copies, as after a cleaned `.lym`, it reads as a mismatch.
// `expected.yaml` and `judgement.yaml` lie outside the guard: the expectation is sealed by its own trailer.
//
// # Verdict
//
// `Verdict` renders the `## Regression check` section that a landing carries, and runs no capture.
// With no scope record it renders nothing and creates no directory.
//
// # Capture
//
// `RunCapture` is the main capture.
// It moves a non-empty baseline directory, with its metadata directory, to a numbered backup,
// so no baseline is deleted or overwritten.
// Its record ends `passed` when the command exits 0 with a file under the baseline directory,
// and `failed` otherwise, with the reason.
// `RunCapture`, `CaptureCurrent` and `RunCompare` refuse a command holding `{skip_file}`
// before they take a slot or a lock or move a baseline.
// `CaptureCurrent` takes the current capture that every check runs, in a fresh directory per check.
// It writes no capture record and never touches the baseline directory or its backups.
// A failure, a timeout, no file or a refused step is a result of it that did not pass,
// with the way forward as its reason.
// An I/O failure or an ended context is an error.
// `RunCompare` is the mechanical compare, run on the runner the capture uses, and writes no record.
//
// A capture or a compare counts as activity from before its slot wait until it ends,
// so a run queued for a slot reads as active.
// Concurrent captures share the marker that counts that activity.
// A capture takes its gate slot before the capture lock,
// so a capture waiting for a slot holds no capture lock, and a capture lock holder always holds its slot.
// A row that waits for a capture therefore probes the marker beside the lock.
// A capture judges its precondition again once it holds the lock, through `CheckStartedCaptureFacts`.
// Unlike a new capture, it is then admitted at a running or paused `Drift-Await`, where a resumed run waits.
// A request's `InheritedSlot` is a slot its gate already holds around the run, so the run acquires none.
//
// `StartCapture` starts the capture as a detached child
// and returns the child's pid once the capture record holds it.
// The start window runs only while no gate wait record names the child, since it queues for a gate slot first.
// A child that misses its start window is ended, so it cannot act after the caller has moved on;
// a fresh child is started once.
// The error carries the child's last JSON error when the child ends before the record,
// or misses its window a second time.
// On Windows, a start refused for breakaway is retried as a plain detached start
// when the caller sets `FallbackDetach`; otherwise the error is `ErrBreakawayRefused`.
//
// # Diff
//
// `DiffCaptures` is the pure diff of two capture directories, and reads no config.
// An `Identity` names one line:
// a keyed line by its `Key` and its occurrence `N`, counted from 1 among the file's lines with that key;
// an unkeyed line by its `Line` position among the file's unkeyed lines.
// `Check` drops the cells of the volatile lists and the metadata marks after the diff;
// the baseline digest still covers them.
//
// # Expectation
//
// `ParseExpectation` is the only reader of `_lym/drift/expect/expected.yaml`.
// It decodes strictly and refuses an unknown key; an empty file is the empty expectation.
// Under `drift.diff` set to `command`, a case holds one `why` and nothing else.
// Under both modes, `metadata` marks the capture files and line keys that hold metadata, and no results.
// Every `why` must be non-blank.
// Under `lines`, each case, key, occurrence and mark is also checked against the baseline's listings.
//
// # Judgement
//
// `ParseJudgement` is the only reader of `_lym/drift/judge/judgement.yaml`, which holds the judge's rulings.
// The file is no record: `Drift-Verify` removes it once the rulings are stored in `judged.json`.
// It parses strictly, like the expectation, and its error lists every finding.
//
// # Judge
//
// `JudgeTable` builds the judge's seat: one lead on the `review` segment in role `drift-judge`,
// whose only output is `judgement.yaml`.
// It carries no gate; the row sets its gate to `NewJudgementGate`.
//
// With `drift.judge_ask_parent`, `Drift-Verify` appends the `parent-agreement` entry,
// `ParentAgreementGateEntry`.
// The ask sends the parent the rulings and records a digest of the rulings it presented.
// The entry passes on an answer to those rulings with no findings, on a timeout,
// or on an ask that never reached the parent.
// A judgement changed after the ask gets a new ask.
// Bound: the entry checks only that the judge changed its rulings after the parent's findings,
// not that it took each one.
//
// `drift.judge_ask_parent` and `drift.judge_interactive` apply at every autonomy level,
// and no level forces either.
// An ask that ended in a timeout, was not sent, found no parent or was undelivered halts `Drift-Verify`.
// The parent agreement entry passes then, but the rulings are not stored.
// A resume asks the parent again over the same rulings, with no judge spawned.
//
// `TakeJudgeSnapshot` records the state of both checkouts, the capture's scratch directory
// and the decision record.
// `JudgeSnapshot.Changes` names what the judge session changed since the snapshot, judged by content.
// The snapshot and every comparison with it hold the run's decision lock, `Deps.LockDecisionRecord`.
// Exempt from the comparison are the judgement file and its timestamped siblings,
// what `lym` writes itself around a session,
// and the entries that `lym loom decision add` or `replace` added to the decision record during the session.
// Every file under the kept parent-review ask directory is exempt, since only the ask writes there.
// A records path that only reconcile commits changed, and that holds no uncommitted change, is exempt.
// A records path the snapshot did not record is judged against its content at the snapshot's records head,
// so a committed change that was written back is no change.
// Any other change to the decision record, and any change to a file outside it, is named as a change.
// Bound: an edit under the exempt loom paths, the drift logs or the kept ask copies goes unseen;
// they are the run's own bookkeeping and hold no code, no expectation and neither record.
//
// # Seal
//
// `SealExpectation` commits `expected.yaml` alone, with the trailer `Drift-Seal: <sha256>`
// and any extra trailer.
// `CheckSeal` says what containment reads: the sealed bytes, `Empty`, `NotYet`,
// or a `Fault` that names its way forward.
// `CheckBaseline` checks the baseline's digest against the one the oldest `Drift-Baseline` commit recorded.
// An edit of the baseline after its capture counted is a `Fault` that opens with `DeferHaltPrefix`
// and names `lym drift defer`.
// With no such commit the baseline is `Unguarded`, which skips only the compare.
//
// # Check
//
// `Check` is the containment every drift check runs.
// It writes no tracked record and decides no outcome; `DriftVerify` maps its `CheckReport` to outcomes.
// Whether the capture counted is read from the tracked scope record alone, never from the capture record.
// A cleaned `.lym` loses the capture record.
// A fault in the records or the seal does not end the check:
// it continues over the committed copies or against the sealed copy.
// `NewDriftGate` returns the gate of the `drift` entry on a writer's gate list.
// It passes on a skip and on a baseline fault, which no writer session can clear;
// under `command` it passes whatever the exit.
// It fails on a capture fault and on any unexpected cell left.
// When every unexpected cell is unchangeable by code, the failure is `Terminal`,
// and the findings go to the run's parent.
// `WriterDriftGate` is that gate for a writer that has no other way to hand an intended change to the parent.
// It names each unexpected cell to the writer once:
// a cell that still stands unchanged at the next check is the parent's to amend,
// and a failure with no other unexpected cell left is `Terminal`.
// A passing check clears what the writer was told.
//
// # Verbs
//
// The `lym drift` verbs' rules are functions over a `VerbStatus`.
// A verb run at a row that does not admit it is refused, naming the row and `lym loom status`,
// and writes nothing.
// `Defer` is refused while the capture lock is held.
// `Amend` records the parent's amendment through `WriteRecords` in one commit,
// and never edits the seal commit.
// An `AmendRequest` holds exactly one of `Entries`, `Reject`, `Restore`, `Discard` and `Accept`.
// `Reject` refuses a drift that a batch reported as intended and records why, so the code is fixed instead.
// It changes neither the expectation nor a stored ruling, and it is admitted only at `Weave`.
// `Restore` writes the seal commit's copy back over an edited `expected.yaml`,
// and restores differing records through `RestoreRecords`.
// It is the one form admitted at `Drift-Await` and `Drift-Expect`.
// `Discard` sets the expectation aside, so `CheckSeal` returns the empty expectation.
// `Accept` takes the current state of the paths that the judge guard named into the open judge session's
// snapshot, so a legitimate change needs no revert.
// It is admitted only at `Drift-Verify` and `Drift-Recheck`.
//
// # Agents
//
// The expect seat is never interactive.
// The expect seat's only output is `expected.yaml`, and the judge seat's is `judgement.yaml`;
// the package writes the records itself.
// The task's subject comes from the decision record in a tapestry run (`SubjectDecisionRecord`),
// and from the board entry in a darn run (`SubjectBoardEntry`).
// Neither table carries a gate; `Drift-Expect` and `Drift-Verify` set theirs.
//
// # Drift-Baseline
//
// `Deps` holds the seams the Drift producers share.
// Each seam a producer reads must be set, unless its field says what nil means.
// Each Drift producer checks `drift.enabled` on every pass; when it is off, the pass is Done at once
// and commits nothing.
// `DriftBaseline` spawns no agent.
// It records the scope once through `WriteRecords`: `off` when `drift.scope` is `off`,
// otherwise `full`.
// A recorded scope is kept; a later config change changes neither it nor the recorded mode and patterns.
// It takes no capture with the scope off, with `awaited_at` set, while a capture holds the lock,
// or after a passed capture; otherwise it captures again.
// It first waits out a capture queued for its gate slot, which would be refused once the run left the row.
// The capture runs as a detached child, and the pass is Done once the child's record exists.
// A refused precondition, a child that does not start and a failed capture are each Stuck,
// and each opens with `CaptureHaltPrefix`, then `DeferHaltPrefix`,
// the mark of a way forward through `lym drift defer` and `lym loom resume`.
// An undeclared capture command is Stuck, naming `lym config drift`.
// On Windows, where a breakaway is refused, the capture runs in the step's own process and dies with the step.
// The row carries no `on_stuck`, so each Stuck halts the run.
//
// `Recapture` takes the capture again for `Dependency-Await`, the row that merges the parent before any code change.
// `CheckMainCapture` admits a main capture at that row while it runs, and at its capture halt.
// It takes no capture when drift is off, no scope is recorded, the scope is off or the scope is deferred.
// It waits on a running or queued capture, and takes none when a passed capture on the merged tip exists.
// Otherwise it captures as `DriftBaseline` does, waits for the capture to end, and then reads the record.
// Its Stuck halts open as those of `DriftBaseline` do, and `lym drift defer` is admitted at them.
//
// # Drift-Expect
//
// `DriftExpect` seals the expectation of changes before the writer starts.
// `ExpectTable` builds one non-interactive lead on the `plan` segment, role `drift-expect`.
// The pass is Done at once, spawning no agent, when drift is off or no scope record exists.
// It is also Done at once when an expectation is already sealed, or when the scope is off or the capture
// was deferred; in the last two cases it records `unsealed` first.
// These are Stuck for the run's parent: a capture that never counted, a baseline that is missing or no longer
// matches its digest, and a code HEAD other than the capture's head.
// Each opens with `shedadapters.DecisionHaltPrefix` and then `DeferHaltPrefix`, and names `lym drift defer`.
// A pass that would write over records with a mismatch is Stuck,
// naming `lym drift amend <slug> --restore`.
// An ended session whose `expected.yaml` validates is sealed without a spawn; any other state runs the agent.
// The agent's table is gated by the row's `expectation` entry, `NewExpectationGate`.
// When Done, the pass records the metadata marks in the scope record and seals the file through
// `SealExpectation`, adding the baseline's digest as a second trailer when no commit has recorded it yet.
//
// # Drift-Await
//
// `DriftAwait` is the mechanical row that holds the run until the baseline exists.
// It runs no agent, and commits the whole durable drift directory, the capture log included,
// however a pass with drift on ends.
// It is Done with no scope record, with scope off, and with `awaited_at` set, whatever HEAD is.
// Otherwise a records mismatch is Stuck for the run's parent, naming `lym drift amend <slug> --restore`.
// It waits on a running or queued capture with no bound of its own.
// A passed capture taken at HEAD makes the row Done once it writes `awaited_at` into the scope record
// through `WriteRecords`.
// That write makes the capture the counted one, and its commit carries `Drift-Baseline: <BaselineDigest>`.
// A missing, failed or taken-elsewhere capture record is Stuck, naming the log when there is one.
// While HEAD is the branch point, the Stuck names `lym drift capture` and `lym drift defer`,
// each followed by `lym loom resume`.
// Once HEAD has moved, it names only `lym drift defer`, since no capture may run on changed code.
// Only the Stuck over a mismatch carries the decision halt prefix,
// so the arbiter may settle any other with the way forward it names.
//
// # Drift-Verify
//
// `DriftVerify` is the containment check and the judge.
// It checks the code's captured changes against the sealed expectation.
// It judges the expected changes, and the review range's loosened checks that no stored ruling covers.
// With no scope record, scope off, a deferred capture or a waiver, the pass is Done.
// A records mismatch is Stuck, naming `lym drift amend <slug> --restore`.
// A capture that never counted, a missing baseline directory and an edited baseline are Stuck,
// naming `lym drift defer`.
// A head equal to the last passing check's, with the same number of amendments, is Done.
// An open `judge_session` mark is settled first: a change that `JudgeSnapshot.Changes` names is Stuck.
// A snapshot that is gone is recorded as lost; it is Stuck only under a live chair,
// whose changes cannot be told.
// Then `Check` runs; a seal fault, a failed current capture and any cell the expectation does not cover
// are Stuck.
// A cell whose exact tuple has a stored ruling reuses it; a stored `does not match` is Stuck.
//
// When `Deps.ReviewBase` is set, the pass also lists the review range's files.
// A standalone run records no parent branch, gives no base and lists no file.
// A file's key is the sha256 of its diff, a NUL byte and the range's `Loosened-Check:` trailer lines,
// so a commit that only adds a trailer changes every key.
// The judge rules each file `none` or `loosened`, and each loosened check `caused` or `uncaused`.
// An assertion removed from one test is not loosened when another test still holds it, no looser:
// a test the diff renames or splits the old one into, in the same file, or a test in another file.
// A carrying test in another file is named by its file, under `carried_by` in that file's ruling.
// A loosened check with no measured cause is Stuck.
// Its way forward is a `Loosened-Check:` trailer on a commit of the range, a revert,
// or a commit that adds the dropped checks to a test, then `lym loom resume`.
// A ruling that holds an uncaused check, or names a carrying file, depends on the rest of the range.
// It is reused only while the range's diff, over every file it adds, modifies or deletes, is unchanged.
// A commit to another file may answer such a check, or drop the one that was carried.
// Bound: a trailer's measured cause is the committer's attestation,
// which neither the judge nor the code re-measures.
//
// Otherwise a judge runs under the snapshot guard.
// A session left open by an earlier entry keeps its spawn id, and its snapshot unless that is gone;
// a live chair is resumed, not respawned.
// When the session returns, a change to either checkout or to the scratch directory,
// a snapshot gone while the judge ran, and a baseline that no longer matches its digest are Stuck,
// and leave the mark open.
// Only a change the judge session could have made is named, judged by its file's modification time
// against its window.
// A file modified before the window opened, or after it ended, is left out;
// so is one modified while the judge waited on its ask to the parent.
// A change with no file to date, a moved HEAD or a deleted path, is always named.
// Each change a Stuck names that has a file to date carries its modification time.
// A resumed guard check that finds no change starts a new window, so a file written while the run sat halted
// is not counted as the judge's.
// A judge that ends with no rulings and no live chair ends its window.
// So does the first guard check that names changes with no judge chair live and no such end recorded.
// Bound: a modification time is what the file system holds, so a process that sets one back is not caught by it.
// A later write to the file by another process also takes the change off the judge.
// A resume re-checks the guard against the snapshot before anything else.
// A goto onto `Drift-Verify` or `Drift-Recheck` sets the snapshot aside through `ReopenJudgeWindow` instead,
// so the row's next pass takes a fresh snapshot and opens a fresh window.
// Over records with a mismatch, the goto sets nothing aside and fails, naming the restore.
//
// The rulings are stored in `judged.json` as exact tuples, and `judgement.yaml` is removed after.
// A ruling of `does not match` is Stuck over its cells; all `matches` rulings record the pass, which is Done.
// A Stuck over rulings groups the cells that share a case, key, kind and reason into one finding.
// It names the findings file, which holds every cell's finding.
//
// Under a recorded `command` diff, `Check` runs the declared compare against the baseline directory.
// The compare replaces a capture and a diff.
// An exit 0 with no file left to rule on spawns no judge.
// A nonzero exit at a code head with stored `does not match` or `unexpected` case rulings is Stuck,
// naming them.
// That holds only when no amendment other than a `Reject` came since, and it spawns no new judge.
// Otherwise one judge is spawned, and its `judgement` entry refuses a judge that rules no case
// after a failing compare.
// A `matches` ruling is not stored, and a ruling on a case the metadata marks names counts as `matches`.
// Bound: `command` gives up containment by code, so a drifted case the log does not show goes unjudged.
//
// # Stuck
//
// The route that fixes code, which every Stuck over a regression names, is derived from `Deps.Rows`:
// `lym loom goto --to Sampler-Session` when those rows hold it,
// else `lym loom goto --to Darn-Write` when they hold it, otherwise `lym loom goto --to Weave`,
// then `lym loom resume`.
// Every Stuck for the parent opens with `shedadapters.DecisionHaltPrefix`.
// A Stuck that names `lym drift defer` carries `DeferHaltPrefix` right after it.
// The row carries no `on_stuck`, and the judge edits no code, expectation or record.
// `Drift-Recheck` runs this engine in a second row, after the rows that may commit code once `Drift-Verify`
// has passed.
// It has the same config and no `on_stuck`.
package driftengine
