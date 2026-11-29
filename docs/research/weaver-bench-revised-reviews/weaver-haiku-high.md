---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: internal/boardengine/board.html#saveEdit
    summary: a live refresh moves an unsent edit onto the newer revision, so Save overwrites another writer's change instead of being refused as stale
    fix: "In board.html keep the revision an edit was started on. In onInput, when state.drafts[key] is first created for an `edit:<slug>` key, store `revision: knownEntry(slug).revision` in the draft. In saveEdit send the draft's revision when a draft exists, else entry.revision. In onAnswer, on a stale refusal with a fresh entry set `state.drafts[\"edit:\" + slug].revision = answer.entry.revision` so a resend after comparing goes through. On a successful action (draft, undraft, release, promote) set a kept draft's revision to the answered entry's revision only when the draft held the revision that action sent. A live refresh must never change a draft's revision."
    origin: lens:code-correctness
  - id: F2
    severity: BLOCKING
    class: design
    location: internal/boardserve/run.go#watchBoard
    summary: a file event wakes the watch loop with no one-second floor, so a burst of events reads the board many times a second (PATTERN-daemon-wakeups)
    fix: "In watchBoard keep the time of the last wake from opts.Now(). After an event wake that comes less than watchFloor after it, wait the remainder on opts.After (still returning on ctx.Done) before calling opts.Replaced and reading the revision, so no two wakes are closer than one second. This also keeps the two-sighting rule behind opts.Replaced from spanning milliseconds. In run_test.go, changeWakesWaitingPollThroughWatch relies on the injected timer never firing, so make it advance the fake clock past the floor or fire the floor timer, and assert that an event inside the floor does not read the board before the floor timer fires."
    origin: lens:code-correctness
  - id: F3
    severity: BLOCKING
    class: consistency
    location: internal/boardserve/write.go#draftStatus
    summary: "boardserve re-declares names and messages boardengine owns: the draft status, board.json and two stale-refusal formats (PATTERN-code-conventions, named constants)"
    fix: "In internal/boardserve/write.go delete draftStatus and use the exported boardengine.StatusDraft. In internal/boardserve/run.go delete boardFileName and pass the exported boardengine.BoardFileRel() to opts.Watch and into the watch error log line. Delete staleRemovedFormat, staleChangedFormat and the staleEntry type: export a constructor from internal/boardengine/expected.go that takes the slug and the fresh *ViewEntry (nil means removed) and returns the *StaleEntryError with the matching message, use it both in checkExpected's paths and in statusWrite, and drop the second errors.As branch in applyWrite."
    origin: lens:code-affected-set
  - id: F4
    severity: MEDIUM
    class: design
    location: internal/boardengine/board.html#poll
    summary: with no board.json the revision is empty, so the page re-requests with no delay and page and server busy-loop
    fix: "In poll, never call poll() again at once when the next request cannot long-poll: when the answer's revision is empty, schedule the next poll with a backoff (RETRY_FIRST_MS doubling to RETRY_LAST_MS). Take answer.revision as it is (drop the `|| state.revision` fallback), so a board.json removed after a first read does not leave a stale `after` that never matches."
    origin: lens:code-correctness
  - id: F5
    severity: MEDIUM
    class: design
    location: internal/boardengine/board.html#poll
    summary: one ok:false answer, such as a transient 500, ends the poll chain, so live refresh stops until a reload with no retry (D11)
    fix: "In poll, treat an ok:false answer like a failed request: retry with backoff for the bounded minute and show the lym board open line only when the bound is spent. The simplest way is to have the poll's fetch reject on ok:false inside fetchJSON's retried chain, while writes keep reading their ok:false answers."
    origin: lens:code-correctness
  - id: F6
    severity: MEDIUM
    class: design
    location: internal/boardengine/board.html#applyBoard
    summary: every live refresh rebuilds the create and edit forms, so the field the operator is typing in loses focus and caret
    fix: "In renderAll (or applyBoard), before rebuilding record document.activeElement's data-draft and data-field and its selectionStart and selectionEnd, and after rebuilding focus the matching control and restore the selection."
    origin: lens:code-correctness
  - id: F7
    severity: MEDIUM
    class: design
    location: .gitattributes
    summary: the new embedded board.html is not pinned to LF, so a CRLF checkout hashes CRLF text into the CSP and the browser blocks the page's script and style
    fix: "Add `internal/boardengine/board.html text eol=lf` to .gitattributes beside the other go:embed targets. That a browser hashes the newline-normalized text comes from the HTML specification and was not driven here."
    origin: lens:code-affected-set
  - id: F8
    severity: MEDIUM
    class: scope
    location: internal/boardserve/write.go#runWrite
    summary: the page's write API creates projects (create with kind project) and edits them, which D10 and Scope Out exclude
    fix: "In internal/boardserve/write.go refuse, before any write, a create whose fields[\"kind\"] is present and is neither boardengine.KindTask nor boardengine.KindNote, and an edit whose slug names a project (read it with the exported s.board.GetTask(request.Slug) and compare Task.Kind with boardengine.KindProject). Each refusal names a way forward. Add a row for each to the refused-writes table in server_test.go."
    origin: lens:code-scope
  - id: F9
    severity: MEDIUM
    class: design
    location: internal/boardcli/open.go#spawnServer
    summary: serve prints its start failures to stdout, which the spawn discards, so the server log open points to holds no reason
    fix: "In spawnServer set cmd.Stdout = logFile as well as cmd.Stderr, so the error envelope of PersistentPreRunE and serveVerb lands in the server log. A failure before startLog appends below the previous server's pid line, so reword serverSilent to tell the operator to read the log for the server's error first and to end the process named there only if it still runs and hangs (keep the log path and `way forward:`)."
    origin: lens:code-correctness
  - id: F10
    severity: MEDIUM
    class: design
    location: internal/fabricengine/hubworkspace.go:126
    summary: a hook member named lym.generated is refused only for a beam's file and is written into the hub's own file, against D6's acceptance criterion
    fix: "In workspaceMembers drop `&& beam != \"\"`, update its doc comment and the `# The hub workspace file` sentence in internal/fabricengine/doc.go that says the refusal is on a beam's file, and add a TestRegenerateHubWorkspace row whose hook returns lym.generated for the hub's file only, asserting the error and that no file changed."
    origin: lens:code-correctness
  - id: F11
    severity: MEDIUM
    class: design
    location: internal/boardserve/run_test.go#fakeClock.After
    summary: no test pins the watch loop's one-second start, doubling to eight seconds or reset on a change, since the fake timer discards the wait
    fix: "Have fakeClock.After record the duration it is given, and add a TestRun row that fires the timer repeatedly over an unchanged board and asserts the waits 1s, 2s, 4s, 8s, 8s, then changes board.json, fires once more and asserts the next wait is 1s."
    origin: lens:code-tests
  - id: F12
    severity: MEDIUM
    class: design
    location: internal/boardcli/open.go#openerCap
    summary: "the verb wiring is untested: the opener cap by strand name, an orch strand proceeding, and the server board's emptied strand name"
    fix: "Add tests in internal/boardcli: openerCap returns zero for an empty strand and the keep-warm cap for a strand name; refuseRunAgent returns nil for an orch strand name and for an empty one; and a server started with a run agent's or orch's strand in its config creates a task through the write API. For the last, extract the `serverConfig.StrandName = \"\"` step into a function serveVerb calls and the test reaches, or run the tier1 scenario's server with an orch LYM_STRAND_NAME. Whether a config layout for openerCap can be built in tier0 was not checked."
    origin: lens:code-tests
  - id: F13
    severity: MEDIUM
    class: design
    location: internal/boardserve/server_test.go#TestServer
    summary: no test sends a same-origin write or a stale promote, so a wrong server origin or a promote without Expecting passes
    fix: "In internal/boardserve/server_test.go add a row that sends a write with Origin `http://127.0.0.1:<the fixture's port>` and expects 200, and a conflict row that sends a promote carrying an older revision of a note and expects 409 with the fresh entry and board.json unchanged."
    origin: lens:code-tests
  - id: F14
    severity: MEDIUM
    class: design
    location: internal/boardengine/view_test.go#TestRenderBoardData
    summary: no test asserts an entry's title, brief or kind or a project's title, brief or labels in the projection
    fix: "In TestRenderBoardData's fixture give one task, one note and one project a Brief, and assert literal title, brief and kind for those entries and title, brief and labels for that project in the decoded board-data.js."
    origin: lens:code-tests
  - id: F15
    severity: LOW
    class: design
    location: internal/boardengine/board.html#saveEdit
    summary: Save re-sends labels as types then areas, rewriting their stored order and tripping the run lock on a save that changed no locked field
    fix: "In saveEdit set fields.labels only when the draft holds a labels value (state.drafts[key].labels !== undefined). An edited labels field still sends the order the operator typed."
    origin: lens:code-correctness
  - id: F16
    severity: LOW
    class: design
    location: internal/boardengine/board.html#fetchJSON
    summary: a POST whose answer is lost is sent again, so a saved write is reported as already existing or stale
    fix: "Do not retry writes in send: issue one fetch, and on a network failure or unreadable answer show a message that the write's outcome is unknown and to check the entry. Keep the backoff retry for the GET poll."
    origin: lens:code-correctness
  - id: F17
    severity: LOW
    class: design
    location: internal/boardengine/board.html#renderCreate
    summary: a successful create closes the form and its Saved message is drawn only while the form is open, so it never shows
    fix: "In renderCreate append messageNode(CREATE_KEY) whether or not state.createOpen is set."
    origin: lens:code-correctness
  - id: F18
    severity: LOW
    class: design
    location: internal/boardserve/write.go#upsert
    summary: the decision-record warning of an edit or promote is dropped, so the page reports Saved with no hint that the run will not see the change
    fix: "In upsert and promote keep the RecordWarning of the UpsertResult and PromoteResult, return it through runWrite to applyWrite, add it to the success envelope as `warning`, and show answer.warning as text beside the Saved message in board.html's onAnswer."
    origin: lens:code-correctness
  - id: F19
    severity: LOW
    class: design
    location: internal/boardserve/write.go#applyWrite
    summary: applyWrite and the watch loop can publish revisions out of order, leaving the server on an older revision until the next change
    fix: "Give Server one method that reads boardengine.BoardRevision and stores it, waking waiters only when it differs, all under one mutex that serializes callers; call it from applyWrite and from watchBoard in place of their separate read and BoardChanged. watchBoard's initial `known` should be the server's stored revision, so a change between NewServer and the loop's start is not missed."
    origin: lens:code-correctness
  - id: F20
    severity: LOW
    class: design
    location: internal/boardserve/state.go#Probe
    summary: a live server whose board does not load answers the probe with 500, so open reports a silent server and hides the board error
    fix: "Have Probe count any answer that passed the token check (200, or the 500 serveBoard writes for a View failure) as the live server, so the page opens and shows the board's error. Together with F5's change the page shows it."
    origin: lens:code-correctness
  - id: F21
    severity: LOW
    class: design
    location: internal/boardcli/open.go#awaitServer
    summary: the start bound counts only sleeps, not probes of up to two seconds each, so the stated 15s can run to about 45s
    fix: "In awaitServer compute a deadline once (time.Now().Add(deps.StartBound)) and give up when it has passed, instead of summing deps.Poll."
    origin: lens:code-correctness
  - id: F22
    severity: LOW
    class: design
    location: internal/boardserve/server_test.go#fileRoute
    summary: "untested behaviour: serving decision and project design files, the CSP's default-src and connect-src, a real opener's failure status, and a beam with an unreadable anchor"
    fix: "In fileRoute also serve a listed decision file and a project's design file. In pageServesTheEmbeddedPage assert `default-src 'none'` and `connect-src 'self'` as literals. In internal/boardcli add a test of launchOpener over a command that fails, asserting its channel carries the error, in a tier that may spawn. Add a TestRegenerateHubWorkspace row where a beam's anchor cannot be read, asserting its file is written with no tasks key."
    origin: lens:code-tests
  - id: F23
    severity: LOW
    class: consistency
    location: internal/boardserve/server_test.go#apiRequestRecordsItsTime
    summary: the test of the unexported lastAPIRequest duplicates TestRun/IdleBoundCountsFromTheLastAPIRequest
    fix: "Delete apiRequestRecordsItsTime and its t.Run line in TestServer."
    origin: lens:code-tests
  - id: F24
    severity: LOW
    class: consistency
    location: internal/boardengine/doc.go:349
    summary: the doc says a write checks the entry revision before it saves, but only a write on an Expecting copy does
    fix: "Replace `A write checks that revision before it saves.` with `A write made through Board.Expecting checks that revision before it saves; the CLI's verbs carry none.`"
    origin: lens:code-affected-set
  - id: F25
    severity: LOW
    class: consistency
    location: docs/overview.md:464
    summary: the board module's entry says nothing of lym board open, lym board serve, the viewer page or the two new render outputs
    fix: "Add to the board bullet in docs/overview.md: every write also renders board-data.js and board.html; `lym board open` opens the viewer page, served on loopback by `lym board serve`, which edits the board with a per-entry stale-write check."
    origin: lens:code-affected-set
  - id: F26
    severity: NIT
    class: consistency
    location: internal/ideengine/spawn.go:34
    summary: the LymBinary comment says the path is stamped only into a worktree's .vscode config, but the workspace files now carry it too
    fix: "Reword the comment to `LymBinary resolves the absolute lym path stamped into a worktree's .vscode/ config and into the hub's and beams' workspace files.`"
    origin: lens:code-affected-set
---

The diff builds the decisions D1 to D13, but the page defeats the stale-write refusal the task is built around (F1).
The watch loop breaks `PATTERN-daemon-wakeups` (F2), and `boardserve` repeats names `boardengine` owns (F3).
I judged these from reading the code; I ran no build or test and drove no browser.
No constraint conflicted with the prompt, and the directive declares no PATTERN change.

### [BLOCKING] A live refresh disarms the stale-write refusal

**Location:** `internal/boardengine/board.html`, `saveEdit` and `applyBoard`

**Issue:** The long poll replaces `state.board` while a draft is open, and `saveEdit` sends the entry's current revision with the old draft text.
Another writer's change to a drafted field is overwritten with no refusal, against the Goal and D8.

### [BLOCKING] The watch loop has no one-second floor on events

**Location:** `internal/boardserve/run.go`, `watchBoard`

**Issue:** An event wake goes straight to `opts.Replaced()` and `BoardRevision`.
`PATTERN-daemon-wakeups` requires wakes at least a second apart.

### [BLOCKING] boardserve repeats names boardengine owns

**Location:** `internal/boardserve/write.go`, `internal/boardserve/run.go`

**Issue:** `draftStatus` repeats `boardengine.StatusDraft`, `boardFileName` repeats what `boardengine.BoardFileRel()` returns, and two refusal formats are copied from `expected.go`.
`PATTERN-code-conventions` asks for one named constant referenced everywhere.

### [MEDIUM] The page busy-loops with no board.json

**Location:** `internal/boardengine/board.html`, `poll`

**Issue:** An empty revision sends no `after`, the server answers at once, and `poll` calls itself with no delay.

### [MEDIUM] One refused poll ends live refresh

**Location:** `internal/boardengine/board.html`, `poll`

**Issue:** On `ok:false` the function shows the error and returns without scheduling another request.

### [MEDIUM] A live refresh takes focus from the form being typed in

**Location:** `internal/boardengine/board.html`, `applyBoard` and `renderAll`

**Issue:** The forms are destroyed and recreated on every board change; draft text survives, focus and caret do not.

### [MEDIUM] board.html is embedded without an LF pin

**Location:** `.gitattributes`, `internal/boardengine/viewer.go`

**Issue:** The CSP hashes the embedded bytes, which a CRLF checkout changes.
Machines with different checkouts would also rewrite the file in the board repository back and forth.

### [MEDIUM] The write API creates and edits projects

**Location:** `internal/boardserve/write.go`, `opFields`, `upsert`

**Issue:** `kind` is passed through unchecked, `normalizeTask` accepts `project`, and `edit` never looks at the target's kind.

### [MEDIUM] Server start failures never reach the log

**Location:** `internal/boardcli/open.go`, `spawnServer`; `serve.go`, `serveVerb`

**Issue:** Only stderr goes to the log, while `outputError` writes to stdout.
The refusal then sends the operator to a log that is empty or still holds an earlier server's pid.

### [MEDIUM] The lym.generated refusal skips the hub's file

**Location:** `internal/fabricengine/hubworkspace.go`, `workspaceMembers`

**Issue:** The refusal is conditioned on `beam != ""`; D6, its acceptance criterion and card 8 state it without condition.

### [MEDIUM] The watch loop's backoff is untested

**Location:** `internal/boardserve/run_test.go`, `fakeClock.After`

**Issue:** The duration is discarded, so a constant or zero wait passes every test.

### [MEDIUM] Verb wiring is untested

**Location:** `internal/boardcli/open.go`, `serve.go`

**Issue:** `TestRunOpen` injects the cap, and the scenario runs with an empty strand name, so neither the cap selection nor the emptied strand name is pinned.

### [MEDIUM] Same-origin writes and stale promotes are untested

**Location:** `internal/boardserve/server_test.go`

**Issue:** Only a foreign `Origin` is sent, and the conflict rows cover edit, create and release.

### [MEDIUM] Projection fields are unasserted

**Location:** `internal/boardengine/view_test.go`

**Issue:** The fixture sets no brief, and no assertion reads a title, brief or entry kind that D1 lists.

### [LOW] Save reorders labels

**Location:** `internal/boardengine/board.html`, `saveEdit`

**Issue:** Labels are always sent as types then areas, and `scopeChanged` compares them in order.

### [LOW] Writes are retried

**Location:** `internal/boardengine/board.html`, `fetchJSON`

**Issue:** `send` uses the retrying fetch for a non-idempotent POST.

### [LOW] The create confirmation never shows

**Location:** `internal/boardengine/board.html`, `renderCreate`

**Issue:** `onAnswer` closes the form that the message is drawn inside.

### [LOW] The record warning is dropped

**Location:** `internal/boardserve/write.go`, `upsert` and `promote`

**Issue:** Both discard the result that carries `RecordWarning`, which the CLI prints.

### [LOW] Revisions can be published out of order

**Location:** `internal/boardserve/write.go`, `applyWrite`

**Issue:** The read and the store are not one step, so an older revision can overwrite the watcher's newer one while the watcher records the newer as known.

### [LOW] The probe hides a board that does not load

**Location:** `internal/boardserve/state.go`, `Probe`

**Issue:** Only a 200 counts, so a `View` failure reads as no answer.

### [LOW] The start bound overruns

**Location:** `internal/boardcli/open.go`, `awaitServer`

**Issue:** `waited` ignores the time each probe takes.

### [LOW] Smaller coverage gaps

**Location:** `internal/boardserve/server_test.go` and the sites the fix names

**Issue:** Each listed behaviour can break with every test passing.

### [LOW] A per-helper test duplicates the public-surface one

**Location:** `internal/boardserve/server_test.go`, `apiRequestRecordsItsTime`

**Issue:** `TestRun/IdleBoundCountsFromTheLastAPIRequest` covers the same behaviour.

### [LOW] The doc overstates the revision check

**Location:** `internal/boardengine/doc.go`

**Issue:** The sentence contradicts the file's Concurrency section and D8.

### [LOW] The overview omits the viewer

**Location:** `docs/overview.md`, the board module entry

**Issue:** The user-facing description of the board does not mention the new verbs or outputs.

### [NIT] Stale LymBinary comment

**Location:** `internal/ideengine/spawn.go`

**Issue:** The comment names only the worktree config as the destination of the path.
