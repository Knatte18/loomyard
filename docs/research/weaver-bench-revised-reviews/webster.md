---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: internal/boardserve/run.go#watchBoard
    summary: "The board server's watch loop wakes on every fswatch event with no one-second floor, against PATTERN-daemon-wakeups"
    fix: "In `watchBoard`, record `opts.Now()` as the start of each handled wake (initially `started`). When an event arrives less than `watchBase` after that start, wait the remainder through `opts.After` (leaving `events` unread meanwhile, still returning on `ctx.Done()`) before running `changed`, `Replaced` and the idle check. Add to the board server's bullet in `pattern/PATTERN-daemon-wakeups.md` that an event wakes it never within a second of the previous wake's start. In `run_test.go`, the `AnEventWakesAWaitingPoll` row must then advance the fake clock by a second (without firing the timer) before sending its event, and gains a case where an event sent inside the second is handled only after the floor timer fires."
    origin: lens:code-correctness
  - id: F2
    severity: MEDIUM
    class: design
    location: internal/boardengine/board.html:576
    summary: "An action answer advances a dirty edit form's revision without showing the fresh entry, so the next Save silently overwrites another writer's change"
    fix: "In `actionsFor`, replace `if (form && answer.entry) form.revision = answer.entry.revision;` with an advance only when the action succeeded and the form was current at the action: `if (form && answer.ok && answer.entry && form.revision === entry.revision) form.revision = answer.entry.revision;`. Otherwise the form keeps its old revision, so its Save is refused as stale and the existing submit handler shows the fresh entry beside the unsent edit."
    origin: lens:code-correctness
  - id: F3
    severity: MEDIUM
    class: design
    location: internal/boardcli/open.go#spawnServer
    summary: "The spawned server's error envelopes go to stdout, which is discarded, so the server log that `open` points to never holds why the server failed"
    fix: "In `spawnServer` set `cmd.Stdout = log` beside `cmd.Stderr = log`, so the envelopes of the pre-run (config load, cwd resolution) and of `serveCmd` (register, bind, state write) reach the server log, and update the function's doc comment. A failure before `Run` takes the lock leaves the previous server's pid line first in the log, so also reword `runOpen`'s timeout refusal to tell the operator to read the log for the server's error before ending the pid it opens with, keeping the substrings `open_test.go` asserts."
    origin: lens:code-correctness
  - id: F4
    severity: MEDIUM
    class: design
    location: internal/boardserve/write.go:145
    summary: "The page's edit and promote discard the board's decision-record warning, so the page says Saved for a body edit the run will never read"
    fix: "Have `applyWrite` return the `RecordWarning` of `UpsertTaskReporting` (create and edit) and of `PromoteTo` beside its error, have `serveWrite` add it as `warning` to the 200 answer when non-empty, and have `board.html` show `answer.warning` as the entry's action message (in place of `Saved.` in the edit handler, and after a promote in `actionsFor`) through `textContent`. Add a `TestServer` assertion that editing the body of an entry with a stored decision record answers the warning."
    origin: lens:code-correctness
  - id: F5
    severity: MEDIUM
    class: design
    location: .gitattributes
    summary: "The new go:embed target board.html is not pinned to LF, so a CRLF checkout builds a different committed render output and fails the CSP test"
    fix: "Add `internal/boardengine/board.html text eol=lf` to `.gitattributes`, beside the `internal/boardengine/template.yaml` line."
    origin: lens:code-correctness
  - id: F6
    severity: MEDIUM
    class: consistency
    location: internal/boardserve/server_test.go#TestServer
    summary: "No test sends the server's own Origin, so a wrong Origin comparison would refuse every browser write with all tests passing"
    fix: "Add an assertion in `TestServer` that a write with the header `Origin: http://127.0.0.1:4242` answers 200 and is saved."
    origin: lens:code-tests
  - id: F7
    severity: MEDIUM
    class: consistency
    location: internal/boardserve/server_test.go#TestServer
    summary: "No row pins that a stale promote is refused, so promoting on the board without the expected revision would pass"
    fix: "Add a `StalePromote` row to `WriteRefusalsChangeNothing`: `opPromote` on `idea` with the `older` revision, want 409, the changed-since-the-page-read-it message for `idea` and the current entry."
    origin: lens:code-tests
  - id: F8
    severity: MEDIUM
    class: consistency
    location: internal/boardserve/run_test.go#fakeClock.After
    summary: "The watch timer's 1s base, doubling, 8s ceiling and reset on change have no test, since the fake clock drops the duration"
    fix: "Have `fakeClock.After` record each requested duration where the test can read it with the armed timer, and add a `TestRun` subtest that fires unchanged wakes and asserts 1s, 2s, 4s, 8s, 8s, then writes the board, fires, and asserts 1s again."
    origin: lens:code-tests
  - id: F9
    severity: MEDIUM
    class: consistency
    location: internal/boardcli/cli.go#Command
    summary: "The verbs' wiring is untested: the runproc registration, the strand-only opener cap, the server log after a real spawn, and an orch strand proceeding"
    fix: "In `TestBoardServeScenario`, assert `runproc.List(fabricengine.RunProcDir(hub.Path), runproc.HubOwner)` holds a `RoleBoardServer` record with the server's pid, and that the first line of `paths.Log` is `lym board serve pid <pid>`. Add a row to `TestServeOpenRefusals` with the strand `ly:some-task:orch` expecting the `--board-path` refusal. Move the cap choice in `openCmd` into a helper (`openerCap(dirs, strand)`: zero for an empty strand, else `shuttleengines.KeepWarm(dirs, strand).Cap`) and test both cases at tier0."
    origin: lens:code-tests
  - id: F10
    severity: LOW
    class: design
    location: internal/boardserve/write.go:166
    summary: "The create op accepts kind project, a write the decision record excludes from the page"
    fix: "In `applyWrite`, refuse a create whose `kind` field is present and is neither `boardengine.KindTask` nor `boardengine.KindNote`, with a message naming the two kinds and a way forward, and add the row to `WriteRefusalsChangeNothing`."
    origin: handler
  - id: F11
    severity: LOW
    class: design
    location: internal/boardcli/cli.go#Command
    summary: "serve passes a 30 second long-poll bound where the plan card states 50 seconds in production"
    fix: "Change `PollBound: 30 * time.Second` to `PollBound: 50 * time.Second` in `serveCmd`."
    origin: lens:code-scope
  - id: F12
    severity: LOW
    class: design
    location: internal/boardengine/board.html:372
    summary: "A write whose answer is lost or is a 5xx is resent, so the page can report the operator's own saved write as a stale or existing entry"
    fix: "Give `request` a flag that disables the retry and call it that way from `write`; on a failed write, show a message in the form saying the write may or may not have been saved and to compare the entry as the page next shows it, keeping the form's text. The read requests keep their retry and the `lym board open` line."
    origin: lens:code-correctness
  - id: F13
    severity: LOW
    class: design
    location: internal/boardcli/open.go:83
    summary: "open reads the lock once, so a server that exits before answering is never replaced and the refusal tells the operator to end a dead process"
    fix: "In `runOpen`'s loop, when `live` was true and a fresh `boardserve.Live` reads false, run the prime resolution and `deps.Spawn` once, set `live` to false (so the result reports `started`), and go on waiting within the same bound. Add a `TestRunOpen` row where the held lock is released during the wait."
    origin: lens:code-correctness
  - id: F14
    severity: LOW
    class: consistency
    location: internal/runproc/end.go:98
    summary: "The comment on subjectPassSpared says it spares the roles that serve the whole hub, but the new hub-wide board server role is deliberately not in it"
    fix: "Reword the comment to say it spares the dobby and the hub-wide roles that outlive a takeover, and that the board page server is ended with the subject's other processes."
    origin: lens:code-affected-set
  - id: F15
    severity: LOW
    class: consistency
    location: internal/boardserve/run_test.go#TestRun
    summary: "No test fails if Run tries the lock without waiting, or if Probe accepts a non-200 answer"
    fix: "In `ServesOverALeftover`, assert that `Probe(State{Port: server.Port, Token: \"wrong\"})` returns an error. Add a subtest that holds the lock, starts `Run` with `LockWait` set to `deadline`, asserts `Run` has not returned within a short `select` timeout, releases the lock and asserts the server then arms its timer."
    origin: lens:code-tests
  - id: F16
    severity: LOW
    class: consistency
    location: internal/boardserve/server_test.go#TestServer
    summary: "Several handler branches have no row: project slug on release, field on a field-less op, decision and project design files, 405, unknown route 404 and CSP CRLF normalisation"
    fix: "Add rows to the existing subtests: a project in the fixture whose release is refused with the takes-a-task message; a release carrying a field; `GET /file/` of a listed decision record and a project design file; a wrong method (405) and an unknown path (404); and `contentSecurityPolicy` of a CRLF page equalling that of the same page with LF."
    origin: lens:code-tests
  - id: F17
    severity: LOW
    class: consistency
    location: internal/boardengine/view_test.go#TestRenderBoardData
    summary: "No row covers an untyped note's Other section, a waits_on dependency the board does not hold, or a beam whose anchor cannot be read"
    fix: "Add to `viewTasks` an untyped note and a task depending on an absent slug, asserting section `Other` (the `otherNotesHeading` text) and the slug in `waits_on`. Add a `TestRegenerateHubWorkspace` row where a beam's anchor cannot be read and its file is written with no extra member; how to make `lymcwd.NamedWorktree` fail for a listed beam in a `hubforge` hub is unverified, since `NamedWorktree` was not read."
    origin: lens:code-tests
---

# Code review, round 1

The diff builds every decision of the record and adds no unrequested change.
It declares no PATTERN change and carries no commit trailer, and there is no `_lym/landing/summary.md` to check.
One constraint violation blocks it.
No build or test was run in this round.

### [BLOCKING] The watch loop has no one-second floor

**Location:** `internal/boardserve/run.go#watchBoard`

**Issue:** Each `board.json` event goes straight to a read and hash of the file, `Replaced()` and the idle check, so a burst of writes or a replay wakes the loop many times a second.
`PATTERN-daemon-wakeups` says an unbounded wait wakes at most once a second.

### [MEDIUM] An action unlocks a stale overwrite from a dirty form

**Location:** `internal/boardengine/board.html:576`

**Issue:** With an unsent edit made at one revision and another writer's change since, pressing an action (successful or refused) moves the form to the new revision.
Save then passes the server's check and overwrites the other change with no side-by-side view, against D8 and D10.

### [MEDIUM] The server's failures never reach its log

**Location:** `internal/boardcli/open.go#spawnServer`

**Issue:** `serve` reports failures as JSON envelopes on stdout, and the spawn redirects stderr alone.
`open` then refuses after its bound and points at a log that does not hold the cause.
A failure before the lock also leaves an earlier server's pid at the top of that log.

### [MEDIUM] The decision-record warning is dropped

**Location:** `internal/boardserve/write.go:145`

**Issue:** The CLI warns that a run reads the stored record and never the edited body.
The page's write discards that warning and shows `Saved.`.

### [MEDIUM] board.html is not pinned to LF

**Location:** `.gitattributes`

**Issue:** The file's own rule pins every `go:embed` target.
A CRLF checkout embeds CRLF bytes, so binaries rewrite `board.html` against each other, and `TestServer/Page` hashes the raw page while the server hashes the normalised one.

### [MEDIUM] The server's own Origin is never tested

**Location:** `internal/boardserve/server_test.go#TestServer`

**Issue:** A browser sends `Origin` on every page write, and only the foreign-origin refusal is covered.

### [MEDIUM] A stale promote is never tested

**Location:** `internal/boardserve/server_test.go#TestServer`

**Issue:** Stale rows exist for edit and release, none for promote, whose only revision check is the write section's.

### [MEDIUM] The watch back-off is untested

**Location:** `internal/boardserve/run_test.go#fakeClock.After`

**Issue:** A constant or sub-second computed interval passes every test, and the literal scan does not see computed ones.

### [MEDIUM] The verb wiring is untested

**Location:** `internal/boardcli/cli.go#Command`

**Issue:** A wrong runproc owner or role, a cap applied to the operator's call, a log without the pid line or a refused orch session would all pass.

### [LOW] Create accepts a project

**Location:** `internal/boardserve/write.go:166`

**Issue:** D10 creates a task or a note and the record's Scope Out excludes project creation, but the `kind` value is not checked.

### [LOW] Long-poll bound differs from the plan

**Location:** `internal/boardcli/cli.go#Command`

**Issue:** The plan states 50 seconds in production, the code passes 30, and nothing explains the difference.

### [LOW] Writes are retried like reads

**Location:** `internal/boardengine/board.html:372`

**Issue:** A resend after a saved write answers stale or already-exists for the operator's own write.

### [LOW] open does not replace a server that exits mid-wait

**Location:** `internal/boardcli/open.go:83`

**Issue:** The first lock read is kept for the whole wait, so no spawn follows when that server goes away.

### [LOW] Stale sparing comment

**Location:** `internal/runproc/end.go:98`

**Issue:** The comment now describes a hub-wide role as spared that is not.

### [LOW] Lock wait and probe status are unpinned

**Location:** `internal/boardserve/run_test.go#TestRun`

**Issue:** A non-blocking lock try, or a probe ignoring the status, passes.

### [LOW] Uncovered handler branches

**Location:** `internal/boardserve/server_test.go#TestServer`

**Issue:** The listed branches can break with the suite green.

### [LOW] Uncovered projection and workspace cases

**Location:** `internal/boardengine/view_test.go#TestRenderBoardData`

**Issue:** The listed cases can break with the suite green.

## Rejected

- Tests F2, second half (the write-section re-check of release, draft and undraft is unpinned): the view pre-check answers first, and reaching the re-check needs a concurrent writer between the two, for which the code has no seam.
- The record's carry-over item `page-busy-loops-on-absent-board-json`: an `after=` with an empty revision waits, since the server keys on `query.Has("after")`.
