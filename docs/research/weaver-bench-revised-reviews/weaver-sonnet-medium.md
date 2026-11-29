---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: consistency
    location: internal/vscode/workspace.go:83
    summary: "WorkspaceTasks repeats the literals `lym` and `2.0.0` that config.go already spells, against PATTERN-code-conventions' one named constant rule"
    fix: "In internal/vscode (package vscode) declare unexported constants for the bare binary name `lym` and the tasks schema version `2.0.0`, and use them at both sites of each: `WriteConfig` and `writeWorktreeTasks` in config.go, and `WorkspaceTasks` in workspace.go. Tests keep their literals."
    origin: handler
  - id: F2
    severity: MEDIUM
    class: design
    location: internal/boardengine/board.html:306
    summary: "An edit form silently drops a typed depends_on list when the replace box is unchecked, reports success and clears the field"
    fix: "In `makeEditor`, in the `!creating` branch, add an `input` listener on `inputs.dependsOn` that sets `inputs.replaceDependencies.checked = inputs.dependsOn.value.trim() !== ''`. Clearing every dependency stays possible by ticking the box by hand."
    origin: handler
  - id: F3
    severity: MEDIUM
    class: design
    location: internal/boardengine/board.html:344
    summary: "A dirty form whose selected project leaves the project list reads as the root, so Save silently moves the entry there"
    fix: "In `editor.offerProjects`, after the options are built and before `inputs.project.value = chosen`, add an option for `chosen` whenever no option holds that value: labelled `(unchanged)` for `keepProject`, else with the slug itself. This replaces the current `keepProject`-only branch."
    origin: lens:code-correctness
  - id: F4
    severity: MEDIUM
    class: design
    location: internal/boardengine/board.html:475
    summary: "A successful row action hands an already stale dirty form the newest revision, so its next Save overwrites another writer's change with no stale refusal"
    fix: "In `runAction`, advance `editor.revision` on a successful answer only when `editor.revision === entry.revision` before the update, where `entry` is the argument the action was sent with. A form already behind keeps its old revision, so its Save is refused and shows the fresh entry. Leave the refused-answer branch as it is."
    origin: lens:code-correctness
  - id: F5
    severity: MEDIUM
    class: design
    location: internal/boardcli/open.go:184
    summary: "A spawned server that fails before Run loses its error, since only stderr is captured, and open's refusal points at an empty log or an earlier server's pid"
    fix: "In `spawnServer` set `cmd.Stdout = logFile` beside `cmd.Stderr`, so the pre-run's and the verb's JSON error lines reach the log. In `awaitServer` reword the refusal to say to read the log for the server's error, and to end the pid it opens with only if that process still runs and hangs. Keep `did not answer`, the log path and `way forward:`, which TestRunOpen asserts."
    origin: lens:code-correctness
  - id: F6
    severity: MEDIUM
    class: design
    location: internal/boardserve/server_test.go:398
    summary: "No test sends a stale promote, so dropping Expecting from the promote write would pass every test"
    fix: "In the `Stale` subtest of TestServer add a promote row: take the revision of the note `idea`, change `idea` through `f.board.UpsertTaskReporting` before `before` is read, then send `opPromote` with the old revision. Want 409, the changed-entry message naming `idea`, and the fresh entry."
    origin: lens:code-tests
  - id: F7
    severity: MEDIUM
    class: design
    location: internal/boardcli/serve_linux_integration_test.go:95
    summary: "Nothing tests that lym board serve registers itself in runproc as RoleBoardServer under HubOwner"
    fix: "In TestBoardServeScenario, after the first open, read the records of `runproc.HubOwner` in `fabricengine.RunProcDir(hub.Path)` through runproc's `List` (its exact signature is unverified; I read only its doc line in record.go) and assert one has the server state's PID and role `runproc.RoleBoardServer`."
    origin: lens:code-tests
  - id: F8
    severity: MEDIUM
    class: design
    location: internal/boardengine/view_test.go:222
    summary: "No test sees a decision_file for an existing record, or serves a decision file or a project's design file"
    fix: "In the `Projection` subtest of TestRenderBoardData assert the `sketched` entry's DecisionFile is `decision-sketched.md`. In the `File` subtest of TestServer give the fixture directory a discussed entry with its decision file and a project with a body, and assert both files are served with their content."
    origin: lens:code-tests
  - id: F9
    severity: LOW
    class: design
    location: internal/boardserve/write.go:67
    summary: "A page edit or promote of a Sketch discards the board's RecordWarning, so the operator is not told the stored decision record is behind the body"
    fix: "Make `applyWrite` return the `RecordWarning` of `UpsertTaskReporting` and `PromoteTo` beside its error, add it as `warning` to serveWrite's 200 answer when non-empty, and have board.html show `answer.warning` through `showNotice` in the submit handler and `runAction`. Add one server_test row for the warning."
    origin: handler
  - id: F10
    severity: LOW
    class: design
    location: internal/boardserve/run.go:100
    summary: "A hand-run lym board serve empties server.log and writes its pid to the terminal, leaving the lock holder's log without the pid D11 and open's refusal rely on"
    fix: "In `Run`, write the pid line to the file at `opts.Paths.Log`, opened with O_APPEND, O_CREATE and O_WRONLY, in place of the `fmt.Fprintf(opts.Log, ...)` call. A spawned server's stderr is that same file, so it still gets the line once. TestRun's `Serves` and `LockHeld` assertions hold."
    origin: lens:code-correctness
  - id: F11
    severity: LOW
    class: design
    location: internal/boardengine/expected_test.go:99
    summary: "Nothing fails if View or checkExpected takes revisions over the record-stripped copy of a discussed entry with a missing record"
    fix: "Add a TestExpectingRevision row seeding `boardJSON` with a discussed entry that has no decision file: an edit at the revision `View` gives is saved. Also assert that revision equals `EntryRevision` of the stored, still discussed entry."
    origin: lens:code-tests
  - id: F12
    severity: LOW
    class: design
    location: internal/boardcli/open_test.go:268
    summary: "Nothing tests that productionOpenDeps sets the opener cap for a strand name and none without"
    fix: "Add a tier0 case in package boardcli calling `productionOpenDeps` with a `&lymcwd.Location{HubPath: t.TempDir(), WorktreeName: \"x\", AnchorRel: \".\"}`: strand `ly:orch` gives a non-zero OpenerCap (KeepWarm answers its fallback cap rather than an error), and an empty strand gives zero. That the call runs over such a bare location is unverified by a run."
    origin: lens:code-tests
  - id: F13
    severity: LOW
    class: design
    location: internal/boardengine/view_test.go:184
    summary: "No literal assertion covers an entry's brief or body, or a project's title, brief or labels, in the projection"
    fix: "In the `Projection` subtest assert `base`'s Body is the fixture's string, give an entry a brief and assert it, and assert project `alpha`'s Title `Alpha`, Brief `The first.` and Labels `[enhancement]`."
    origin: lens:code-tests
  - id: F14
    severity: LOW
    class: design
    location: internal/boardserve/server_test.go:456
    summary: "No long-poll row sends an after that is already stale and requires an immediate answer"
    fix: "In the `LongPoll` table add a row whose `after` is not the current revision, with no wake: it waits zero time in the synctest bubble and answers the board with `unchanged` false."
    origin: lens:code-tests
  - id: F15
    severity: LOW
    class: consistency
    location: internal/runproc/end.go:98
    summary: "The subjectPassSpared comment says it spares the roles that serve the whole hub, but the hub-level board server is deliberately not spared"
    fix: "Reword the comment to name which hub-wide roles are spared and to state that the board server is left out, so a takeover ends it."
    origin: lens:code-affected-set
  - id: F16
    severity: LOW
    class: consistency
    location: docs/overview.md:464
    summary: "The board module bullet says nothing of board open, board serve, the viewer page or its two render outputs"
    fix: "Add to the **board** bullet a short passage: every write also renders `board-data.js` and `board.html`; `lym board open` opens the viewer page served by the hub's loopback server `lym board serve`, which edits the board with a stale-write check; both verbs refuse a run agent."
    origin: lens:code-affected-set
  - id: F17
    severity: NIT
    class: consistency
    location: internal/runproc/doc.go:10
    summary: "The role list now names three hub roles, yet the next sentence still calls RoleAdopt a third"
    fix: "Change `RoleAdopt` is a third to `RoleAdopt` is a fourth."
    origin: lens:code-affected-set
  - id: F18
    severity: NIT
    class: consistency
    location: internal/boardserve/state.go:116
    summary: "The comment says the token is at no time readable by others, which does not hold on Windows before hardenFile runs"
    fix: "Limit the comment in `WriteLauncher` to file systems that honor permission bits, saying Windows restricts the file only once `hardenFile` returns. In `writeState` and `WriteLauncher` remove the written file when `hardenFile` fails."
    origin: lens:code-correctness
  - id: F19
    severity: NIT
    class: design
    location: internal/boardserve/server.go:262
    summary: "After a saved write, a failed View reads as a refusal, and an entry removed meanwhile answers ok with a null entry the page cannot handle"
    fix: "In `serveWrite`, word the 500 message to say the write was saved and the board could not be read back. In board.html's submit handler and `runAction`, treat an ok answer with a null entry as a removal (`dropEntry`) before reading `answer.entry.revision`."
    origin: lens:code-correctness
  - id: F20
    severity: NIT
    class: design
    location: internal/boardengine/board.html:517
    summary: "The server-does-not-answer line is never hidden after the server answers again"
    fix: "In `send`, remember that it showed the does-not-answer line, and on a later accepted answer hide the notice only when that line is the one showing."
    origin: lens:code-correctness
  - id: F21
    severity: NIT
    class: design
    location: internal/boardserve/run_test.go:408
    summary: "No test shows that a request outside /api leaves the idle clock alone"
    fix: "Add to `ARequestPostponesTheIdleExit`, or a sibling row of TestRun, a `GET /` before the bound and assert the idle exit still happens at the bound measured from the start. Note `send` waits for a clock read that a non-API request does not make, so use a plain HTTP get."
    origin: lens:code-tests
  - id: F22
    severity: NIT
    class: design
    location: internal/boardengine/expected_test.go:97
    summary: "The nil Fresh of a refusal on a project slug has no test"
    fix: "Add a TestExpectingRevision row that creates a project and then writes through `Expecting(thatSlug, \"\")`: a *StaleEntryError with the already-exists message and a nil Fresh."
    origin: lens:code-tests
  - id: F23
    severity: NIT
    class: design
    location: internal/fabricengine/hubworkspace_integration_test.go:188
    summary: "The path that builds a beam's file with no hook members when its anchor cannot be read has no test"
    fix: "Add a TestRegenerateHubWorkspace row in which one beam's anchor cannot be read: the regeneration succeeds, that beam's file carries no extra member and the hub file does. How to make `lymcwd.NamedWorktree` fail on a hub fixture is unverified; I did not read `anchorRelOrRoot`."
    origin: lens:code-tests
---

The diff builds the decisions of the record: the scope lens traced every change to one and found none missing.
The verdict rests on one constraint violation (F1).
The weightiest functional defects are in the viewer page's edit forms (F2 to F4) and in the lost error of a failing spawned server (F5).
I ran no build or test; every finding comes from reading the code.

### [BLOCKING] Repeated name and version literals in the VS Code task writers

**Location:** `internal/vscode/workspace.go:83`, `internal/vscode/workspace.go:86`, `internal/vscode/config.go:72`, `internal/vscode/config.go:200`

**Issue:** `PATTERN-code-conventions` asks for one named constant for a name that can go stale, never a repeated literal.
The diff's `WorkspaceTasks` spells the bare binary name `lym` and the tasks schema version `2.0.0` a second time.

### [MEDIUM] A typed dependency list is dropped without a word

**Location:** `internal/boardengine/board.html:306`, `internal/boardengine/board.html:400`

**Issue:** `fieldsToSend` sends `depends_on` only when the replace box is ticked.
An operator who types a list and saves gets a successful write without it, and `fill` then clears the field.

### [MEDIUM] A vanished project moves the entry to the root

**Location:** `internal/boardengine/board.html:344`

**Issue:** When another writer marks the selected project done, `offerProjects` rebuilds the options without it.
The select then reads empty, which differs from the form's base, so Save sends `project: ""` at an unchanged entry revision.

### [MEDIUM] A row action defeats the stale-write refusal

**Location:** `internal/boardengine/board.html:475`

**Issue:** A dirty form correctly keeps revision R0 when another writer makes R1.
A `draft` or `release` from the row then succeeds from R1, and `runAction` gives the form the new revision while its inputs still show R0.
The next Save overwrites the other writer's change to any field the operator also edited.

### [MEDIUM] A failing spawned server leaves no cause

**Location:** `internal/boardcli/open.go:184`

**Issue:** `spawnServer` captures stderr only, while the board pre-run and the verb's refusals print to stdout.
A server that fails before `Run` never truncates the log, so `open` names a log that is empty or opens with an earlier pid, and tells the operator to end that process.

### [MEDIUM] Stale promote is untested

**Location:** `internal/boardserve/server_test.go:398`

**Issue:** The `Stale` rows are edit, release, release of a removed entry and create.
Nothing fails if promote loses its revision check.

### [MEDIUM] The server's process registration is untested

**Location:** `internal/boardcli/serve_linux_integration_test.go:95`, `internal/boardcli/serve.go:51`

**Issue:** `TestRun` fakes `Register`, the runproc test writes its record by hand, and the scenario never reads the registry.
A takeover depends on this record to end the server.

### [MEDIUM] Decision files and project design files are untested

**Location:** `internal/boardengine/view_test.go:222`, `internal/boardserve/server_test.go:438`

**Issue:** Only the empty `decision_file` case is asserted, and the file route is exercised with an entry's design file alone.

### [LOW] The Sketch record warning is lost on page writes

**Location:** `internal/boardserve/write.go:67`

**Issue:** The CLI's upsert and promote print `RecordWarning`; `applyWrite` discards it.
A page promote releases the raddle run in the same write, so the operator gets no chance to learn the record is behind.

### [LOW] A hand-run server leaves its log empty

**Location:** `internal/boardserve/run.go:100`

**Issue:** `Run` truncates the file but writes the pid line to `opts.Log`, which is the terminal for a hand-run `serve`.

### [LOW] Revision over the stored entry is pinned for the file render only

**Location:** `internal/boardengine/expected_test.go:99`

**Issue:** `View` and `checkExpected` have no case with a discussed entry whose decision file is missing.

### [LOW] The opener cap's wiring is untested

**Location:** `internal/boardcli/open_test.go:268`

**Issue:** `TestRunOpen` injects `OpenerCap`, so inverting the strand-name condition in `productionOpenDeps` passes.

### [LOW] Projection text fields are unasserted

**Location:** `internal/boardengine/view_test.go:184`

**Issue:** Brief and body of entries, and title, brief and labels of projects, have no literal assertion.

### [LOW] An already stale long poll is untested

**Location:** `internal/boardserve/server_test.go:456`

**Issue:** Every long-poll case sends the current revision.

### [LOW] The spared-roles comment is now false

**Location:** `internal/runproc/end.go:98`

**Issue:** The board server serves the whole hub and is not in `subjectPassSpared`.
A reader following the comment could add it, against D11.

### [LOW] The board module's overview omits the viewer

**Location:** `docs/overview.md:464`

**Issue:** The bullet that describes the module's verbs and rendered files was not updated.

### [NIT] Stale ordinal in the runproc package doc

**Location:** `internal/runproc/doc.go:10`

**Issue:** Three roles precede the sentence that calls `RoleAdopt` a third.

### [NIT] Overstated token-file comment

**Location:** `internal/boardserve/state.go:116`

**Issue:** Windows ignores the 0600 mode, so the file carries the inherited ACL until `hardenFile` runs, and stays so if it fails.

### [NIT] Odd answers after a saved write

**Location:** `internal/boardserve/server.go:262`

**Issue:** A failed `View` answers `ok:false` for a saved write; a concurrently removed entry answers `ok:true` with `entry: null`.

### [NIT] The unreachable-server line stays up

**Location:** `internal/boardengine/board.html:517`

**Issue:** Nothing hides the notice once requests succeed again.

### [NIT] Idle clock and non-API requests

**Location:** `internal/boardserve/run_test.go:408`

**Issue:** Only an `/api` request is exercised against the idle bound.

### [NIT] Refusal on a project slug

**Location:** `internal/boardengine/expected_test.go:97`

**Issue:** The documented nil `Fresh` for a project has no row.

### [NIT] Unreadable beam anchor

**Location:** `internal/fabricengine/hubworkspace_integration_test.go:188`

**Issue:** The warn-and-continue branch has no row.

## Rejected

- code-correctness 8, a lost POST response is resent: the plan requires a failed request to be retried, and the resulting refusal carries the fresh entry, which shows that the write landed.
