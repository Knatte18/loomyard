---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: "internal/boardserve/run.go#watchBoard"
    summary: "The watch loop reads the board on every board.json event with no minimum spacing, so it can wake many times a second, against PATTERN-daemon-wakeups"
    fix: "In watchBoard, keep the time of the last revision read (opts.Now). When an event wakes the loop less than watchFloor after it, wait out the remainder through opts.After, still returning on ctx.Done, before reviseBoard runs. Add a TestRun row that sends two events in a row and asserts the second read waits for the floor. The FileWatchWakesWaitingPoll row relies on the injected timer never firing while its fake clock stands still, so update it to advance the clock past the floor."
    origin: "lens:code-correctness"
  - id: F2
    severity: BLOCKING
    class: design
    location: "internal/boardcli/open.go#startDetached"
    summary: "The opener is waited on but its exit is never logged; PATTERN-child-processes says a spawn logs its teardown wherever it waits for one"
    fix: "In startDetached's goroutine, take err := cmd.Wait(), log it through logger.Info (opener name and error), then send err on the exited channel."
    origin: handler
  - id: F3
    severity: BLOCKING
    class: consistency
    location: "internal/boardserve/run.go:27"
    summary: "boardserve repeats the literal board.json, which boardengine already declares as boardFile, and repeats the loopback host and token parameter as bare literals, against PATTERN-code-conventions' named-constant rule"
    fix: "In internal/boardengine/store.go declare an exported constant for the store file name (no identifier BoardFile or StoreFileName was found in use, StoreFileName unverified) and define boardFile from it; use it in run.go in place of boardFileName. In internal/boardserve declare one constant for 127.0.0.1, used by Server.host (server.go:180), serverURL (state.go:115) and listenAddress (run.go:29), and one for the token parameter t, used by Server.authorized (server.go:192) and WriteLauncher's #t= (state.go:122)."
    origin: handler
  - id: F4
    severity: MEDIUM
    class: design
    location: "internal/boardserve/server.go:223"
    summary: "serveBoard builds the view first and reads the revision afterwards, so a change in between pairs the old projection with the new revision and the page never sees that change until another write"
    fix: "In serveBoard, read revision := s.currentRevision() before s.board.View() and answer with that value. A revision older than the view only costs one extra poll."
    origin: "lens:code-correctness"
  - id: F5
    severity: MEDIUM
    class: design
    location: "internal/boardengine/board.html#adoptProjection"
    summary: "A live refresh keeps the first revision seen for every entry even with no unsent edit, so the first save or action on an entry another writer changed is refused as stale although the page shows the current entry"
    fix: "In adoptProjection, set state.revisions[slug] to the projection's revision whenever state.drafts[slug] is absent; keep the held revision only while a draft exists. Drop state.revisions for slugs the projection no longer holds and that have no draft."
    origin: "lens:code-correctness"
  - id: F6
    severity: MEDIUM
    class: design
    location: "internal/boardcli/open.go#spawnServer"
    summary: "Only the server's stderr goes to the log, while a config error or a Run failure is written to stdout and lost, so open's refusal points at a log with no cause"
    fix: "In spawnServer set cmd.Stdout = logFile beside cmd.Stderr, so the pre-run's and serveVerb's error envelopes land in the server log. Add an assertion that a server failing at startup leaves its error in the log."
    origin: "lens:code-correctness"
  - id: F7
    severity: MEDIUM
    class: design
    location: ".gitattributes"
    summary: "board.html is a go:embed target with no eol=lf pin; a CRLF checkout embeds CRLF, the CSP hashes then differ from what the browser hashes after newline normalisation, and the served page's script and style are blocked"
    fix: "Add the line `internal/boardengine/board.html text eol=lf` to .gitattributes beside the other embed pins."
    origin: "lens:code-correctness"
  - id: F8
    severity: MEDIUM
    class: design
    location: "internal/boardengine/board.html#pollBoard"
    summary: "With board.json absent the revision is empty, the page then omits after, the server answers at once and the page loops without any delay"
    fix: "Have the page send ?after=<revision> on every poll after the first answer, even when the revision is empty, and have serveBoard (server.go:218-219) hold the answer when the after parameter is present (r.URL.Query().Has) and equals the current revision, empty included. Add a long-poll row over a board with no board.json."
    origin: "lens:code-correctness"
  - id: F9
    severity: MEDIUM
    class: design
    location: "internal/boardengine/board.html#applyWriteAnswer"
    summary: "A create whose slug a project holds is answered with a null entry, which the page reads as a removal and shows as Removed entry, another write removed this entry"
    fix: "In applyWriteAnswer, when key is CREATE_KEY and the refusal's entry is null, only set the message: no removeEntry and no orphan. When a create is refused with an existing entry, also show its freshBox in createArea beside the unsent form, not only inside that entry's expanded row."
    origin: "lens:code-correctness"
  - id: F10
    severity: MEDIUM
    class: design
    location: "internal/boardengine/board.html#editDefaults"
    summary: "The edit form opens with depends_on empty and omits an empty value, so current dependencies are invisible, typing one replaces the whole list, and they cannot be cleared"
    fix: "Add DependsOn []string with JSON key depends_on to ViewEntry (view.go) filled from the task, prefill the field from it in editDefaults, and on a task edit always send depends_on, empty list included, in requestFields. Unverified: that ApplyPatch clears the list on an empty array, which was not read; check it and add a server row. Hide the Depends on field for a note create, whose typed value is dropped today."
    origin: "lens:code-correctness"
  - id: F11
    severity: MEDIUM
    class: design
    location: "internal/boardengine/board.html:275"
    summary: "A successful release, draft, undraft or promote deletes the entry's draft, silently discarding an unsent edit typed in its form"
    fix: "Pass the op into applyWriteAnswer and delete state.drafts[key] only on a successful create or edit."
    origin: "lens:code-correctness"
  - id: F12
    severity: MEDIUM
    class: design
    location: "internal/boardengine/board.html#renderAll"
    summary: "Every live refresh replaces the whole app tree, toolbar and forms included, so the operator loses focus and caret in the search box or an edit form whenever anything else writes the board"
    fix: "In renderAll, before replacing the children, record which control has focus (form key and control name, or the search box) with its selection range, and restore focus and selection on the rebuilt control; or keep the toolbar and open forms' DOM nodes across a refresh."
    origin: handler
  - id: F13
    severity: MEDIUM
    class: design
    location: "internal/boardserve/write.go:88"
    summary: "Card 4's refusal of an unknown top-level key was dropped under a Pattern-Departure naming PATTERN-tolerant-records, which covers Go-written JSON records and does not forbid refusing a key of the page's HTTP request"
    fix: "In serveWrite, also decode the body into map[string]json.RawMessage and refuse a key other than op, slug, revision and fields with a 400 that names the four keys. Do not use DisallowUnknownFields, which cmd/lym/tolerantrecords_test.go bans. Add a refusals row."
    origin: "lens:code-scope"
  - id: F14
    severity: MEDIUM
    class: scope
    location: "internal/boardserve/server_test.go"
    summary: "No row sends a write with the server's own Origin, a promote with an older revision, or a disallowed field on an edit or a no-field op, so breaking any of the three leaves the tests green"
    fix: "Add to TestServer: a write carrying Origin http://127.0.0.1:<port> that succeeds; a promote with an older revision answering 409 and changing nothing; an edit carrying status and a release carrying a field, each refused and changing nothing."
    origin: "lens:code-tests"
  - id: F15
    severity: MEDIUM
    class: scope
    location: "internal/boardserve/run_test.go:413"
    summary: "The watch timer's one-second start, doubling, eight-second ceiling and reset on change are unpinned because the fake clock's After discards the duration"
    fix: "Have fakeClock.After record each requested duration, and add a TestRun row asserting 1s, 2s, 4s, 8s, 8s while the board holds and 1s after a change."
    origin: "lens:code-tests"
  - id: F16
    severity: MEDIUM
    class: scope
    location: "internal/boardcli/open_test.go"
    summary: "Verb wiring is untested: a failing Probe, serve's runproc registration under HubOwner and RoleBoardServer, an orch strand proceeding, and the keep-warm cap chosen only for a strand caller"
    fix: "Add a TestRunOpen row whose Probe fails and expects the bound refusal; in serve_linux_integration_test.go assert the hub's run-process records hold the server's pid under HubOwner with RoleBoardServer; add an orch-strand row to TestServeOpenRefusals that reaches the --board-path refusal instead of the run-agent one; add a tier0 row over productionOpenDeps asserting OpenerCap is zero with an empty strand and non-zero with a strand name (unverified: that productionOpenDeps runs over a location built without a git hub; use the integration tier if not)."
    origin: "lens:code-tests"
  - id: F17
    severity: LOW
    class: scope
    location: "internal/boardserve/server_test.go:462"
    summary: "Further rows are missing: serving a decision file and a project's design file, the other CSP directives, the 405 and non-JSON 400 refusals, the waits_on slug fallback, project labels, a non-prime owner, and a beam with an unreadable anchor"
    fix: "Extend ServesListedFilesOnly with a decision file and a project design file; assert the whole CSP string's default-src, connect-src, base-uri, form-action and frame-ancestors directives; add 405 and 400 refusal rows; in view_test.go add a dependency with no handle, compare project labels and give one entry an owner other than the prime's; add a TestRegenerateHubWorkspace row for a beam whose anchor cannot be read."
    origin: "lens:code-tests"
  - id: F18
    severity: LOW
    class: scope
    location: "internal/boardcli/open.go:231"
    summary: "startOpener moved out of the platform files under a Pattern-Departure naming PATTERN-child-processes, which does not forbid the card's placement"
    fix: "Declare startOpener in opener_linux.go and opener_windows.go as card 6 places it, each importing internal/logger and logging its spawn, sharing the detach-and-wait code; remove the one in open.go."
    origin: "lens:code-scope"
  - id: F19
    severity: LOW
    class: consistency
    location: "internal/boardcli/serve.go:24"
    summary: "The lock wait is 3s and the long-poll bound 30s where cards 5 and 4 set five and 50 seconds, with no trailer explaining either"
    fix: "Set serveLockWait to 5 * time.Second and servePollBound to 50 * time.Second."
    origin: "lens:code-scope"
  - id: F20
    severity: LOW
    class: design
    location: "internal/boardengine/board.html#requestFields"
    summary: "Every save resends all fields, with labels reordered types first and body line endings normalised by the textarea, so a brief-only edit also rewrites labels and body"
    fix: "On an edit, send only the fields whose form value differs from the value editDefaults gives for the entry (compare body with CRLF normalised to LF, labels as the split list)."
    origin: "lens:code-correctness"
  - id: F21
    severity: LOW
    class: design
    location: "internal/boardserve/write.go:131"
    summary: "The RecordWarning of an edit or promote is discarded, so the page never says that a body edit of a discussed entry does not reach its run"
    fix: "Have runOp return the RecordWarning of UpsertTaskReporting and PromoteTo, add it to the success answer as warning, and show it as text in board.html."
    origin: "lens:code-correctness"
  - id: F22
    severity: LOW
    class: design
    location: "internal/boardserve/write.go:115"
    summary: "If BoardChanged or the fresh view fails after the write was saved, the answer is ok false, so the page reports a refusal for a write that happened"
    fix: "After a successful runOp, answer 200 ok true even when BoardChanged or freshEntry fails, with entry null and a warning saying the write was saved and to reload."
    origin: "lens:code-correctness"
  - id: F23
    severity: LOW
    class: design
    location: "internal/boardserve/write.go#create"
    summary: "The server accepts kind project on a create and edits a project slug, though the record limits the page to tasks and notes and puts project create and edit out of scope"
    fix: "In create, refuse a kind field other than task or note; in the edit path, refuse a slug whose entry is a project (Board.GetTask gives its kind). Each refusal names lym board upsert as the way forward. Add refusal rows."
    origin: handler
  - id: F24
    severity: LOW
    class: design
    location: "internal/boardengine/board.html#buildProject"
    summary: "A project's group shows neither its brief nor its labels, which D4 lists among the projection values the page renders"
    fix: "In buildProject, after the heading, append the project's brief and its labels as text elements when non-empty."
    origin: handler
  - id: F25
    severity: NIT
    class: consistency
    location: "pattern/PATTERN-daemon-wakeups.md:69"
    summary: "The new list item ends with a period in a list whose other items end with commas"
    fix: "Replace the period ending the board server's watch loop item with a comma."
    origin: "lens:code-affected-set"
---

Reviewed `e9204c57..HEAD` against the decision record and cards 1 to 9.
`GOOS=windows go vet ./internal/boardserve ./internal/boardcli` passes.
`lym gate test` over the changed board, vscode and runproc packages reused an earlier tier0 pass of this tree and ran nothing again.
The page's behaviour was judged by reading, since nothing ran it in a browser.
No `_lym/landing/summary.md` exists, so there was no change description to check.

### [BLOCKING] Watch loop has no one-second floor
**Location:** `internal/boardserve/run.go:206-227`
**Issue:** Each `board.json` event runs `reviseBoard` and the binary check at once. A burst of writes wakes the loop several times within a second. Two events close together also satisfy the replaced-binary check's two consecutive reads within milliseconds.

### [BLOCKING] Opener teardown is not logged
**Location:** `internal/boardcli/open.go:233-241`
**Issue:** `startDetached` logs the spawn and waits through `cmd.Wait`, but logs nothing when the wait returns. `PATTERN-child-processes` requires the teardown log wherever a spawn is waited on.

### [BLOCKING] Repeated literals for names that can go stale
**Location:** `internal/boardserve/run.go:27`, `server.go:180`, `server.go:192`, `state.go:115`, `state.go:122`
**Issue:** `board.json` is declared again beside `boardengine`'s `boardFile`. The loopback host and the token parameter are written out in more than one place.

### [MEDIUM] Projection and revision can disagree
**Location:** `internal/boardserve/server.go:223-228`
**Issue:** `currentRevision` is read after `View`. A write landing in between gives the page the new revision with the old entries, and its next poll waits on that revision.

### [MEDIUM] Live refresh leaves stale revisions
**Location:** `internal/boardengine/board.html:192-200`
**Issue:** `adoptProjection` never updates a revision it already holds, while the form and action buttons are built from the new entry.

### [MEDIUM] Server startup errors are discarded
**Location:** `internal/boardcli/open.go:219-222`, `internal/boardcli/serve.go:62-64`
**Issue:** The spawned server's stdout is not wired, and that is where its errors go. When the failure precedes the lock, the log also still opens with an earlier server's pid, which the refusal tells the operator to end.

### [MEDIUM] board.html is not pinned to LF
**Location:** `.gitattributes`, `internal/boardserve/csp.go:25`
**Issue:** The other embed targets are pinned and this one is not. On a CRLF checkout the policy hashes do not match what the browser computes.

### [MEDIUM] Page busy-loops with no board.json
**Location:** `internal/boardengine/board.html:228-243`
**Issue:** An empty revision is treated as no revision, so each answer triggers the next request immediately and a re-render.

### [MEDIUM] Create over a project slug shows a removal
**Location:** `internal/boardengine/board.html:286-296`, `internal/boardengine/board.go:134-147`
**Issue:** The projection's entries exclude projects, so the refusal carries `entry: null`, which the page treats as a removed entry.

### [MEDIUM] Dependencies cannot be edited safely
**Location:** `internal/boardengine/board.html:606-637`
**Issue:** D10 includes editing the slugs a task depends on. The form never shows them, replaces them wholesale and cannot clear them.

### [MEDIUM] An action discards the unsent edit
**Location:** `internal/boardengine/board.html:274-276`
**Issue:** Every successful op deletes `state.drafts[key]`, including ops that sent none of the draft.

### [MEDIUM] Live refresh drops focus
**Location:** `internal/boardengine/board.html:893-906`
**Issue:** `renderAll` runs on every board change and rebuilds the toolbar, the create form and every expanded form. The draft text survives, but typing is interrupted.

### [MEDIUM] Unknown top-level key accepted on an unsupported departure
**Location:** `internal/boardserve/write.go:87-91`
**Issue:** The entry named by commit `33a4724dd`'s trailer governs readers of Go-written records. A misspelled key in the page's request is silently ignored.

### [MEDIUM] Server request checks lack rows
**Location:** `internal/boardserve/server_test.go`
**Issue:** The only `Origin` row is the foreign one. No row sends a stale promote, and the field allowlist is tested for create alone.

### [MEDIUM] Watch timer backoff is untested
**Location:** `internal/boardserve/run_test.go:413`
**Issue:** `fakeClock.After` ignores its argument, so any delay schedule passes.

### [MEDIUM] Verb wiring is untested
**Location:** `internal/boardcli/open_test.go`, `internal/boardcli/serveopen_test.go`, `internal/boardcli/serve.go:51-53`
**Issue:** Every `Probe` stub returns nil, nothing reads the server's run-process record, and neither an orch strand nor the cap selection has a row.

### [LOW] Smaller coverage gaps
**Location:** `internal/boardserve/server_test.go`, `internal/boardengine/view_test.go`, `internal/fabricengine/hubworkspace_integration_test.go`
**Issue:** The behaviours the finding's summary lists have no distinguishing row.

### [LOW] Unsupported departure for the opener's placement
**Location:** `internal/boardcli/open.go:231-247`
**Issue:** A platform file that imports `internal/logger` satisfies the pattern and its guard, so the trailer does not justify leaving card 6's placement.

### [LOW] Server bounds differ from the plan
**Location:** `internal/boardcli/serve.go:22-29`
**Issue:** The values still satisfy the record's wording, but not the cards' figures.

### [LOW] A save rewrites untouched fields
**Location:** `internal/boardengine/board.html:606-637`
**Issue:** The store keeps the sent label order, which the form changes. The run lock compares label order, so the reorder counts as a scope change.

### [LOW] Record warnings are dropped
**Location:** `internal/boardserve/write.go:131`, `internal/boardserve/write.go:173`
**Issue:** The CLI surfaces this warning; the page's answer has no field for it.

### [LOW] Saved write reported as refused
**Location:** `internal/boardserve/write.go:115-121`
**Issue:** A failure after the save answers 500 with `ok: false`, and the page keeps the draft.

### [LOW] Project writes are reachable through the API
**Location:** `internal/boardserve/write.go:43-47`, `internal/boardserve/write.go:129-132`
**Issue:** `kind` is an allowed create field with no value check, and edit has no kind check. The page itself never offers either.

### [LOW] Project brief and labels are not rendered
**Location:** `internal/boardengine/board.html:759-794`
**Issue:** The group shows only handle, title, count and the design link.

### [NIT] List punctuation
**Location:** `pattern/PATTERN-daemon-wakeups.md:69`
**Issue:** The inserted item breaks the list's punctuation.

## Rejected

- `lens:code-affected-set` F4, the anchor change not ending the board server: D11 asks for the server to end on a hub takeover only, and its stated bound is that config is read once at server start. The lens also did not establish what the anchor change's role list covers.
