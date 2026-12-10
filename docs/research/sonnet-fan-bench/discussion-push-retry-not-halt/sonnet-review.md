---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:existing-paths
    location: _lym/discussion/decision-record.md#D5
    summary: "D5 says the landing target pushes the board `done` only after the parent push lands, but today `done` is written and pushed synchronously by `board.SetStatusPushed` (internal/loomcli/landingdeps.go:235-244), and no Decision says who commits `done`, when, or which pusher carries it; D1 makes the board branch its own target and keeps the owner write synchronous, so any board push can carry `done` ahead of the parent."
    fix: "In D5, state where `done` is committed and which target pushes it. For example, Finalize records the landing as owed and commits no `done`; the landing target, once its parent push lands, writes `done` on the board branch and pushes it. Then state that no board push, by the board target or a synchronous one D1 keeps, can carry `done` before the parent push lands. Name the crash path: a landing target that restarts after the parent push and before `done` writes `done` on its next pass. Add `MarkTaskDone`'s synchronous push to D5's list of what Finalize no longer does, and extend the D5 criterion `pushes the board done only after the parent push landed` to cover a concurrent board push from another run."
  - id: F2
    severity: BLOCKING
    class: design
    origin: lens:walkthrough
    location: _lym/discussion/decision-record.md#D5
    summary: "The Goal and the D5 criterion say a local landing returns done while origin is unreachable, but Finalize's owner check runs the run-scope origin reconcile (finalize_owner.go:46-54), which D6 turns into an uncapped `git-transport` wait, and `syncParent` fetches through `ReadParentTips(true)` (finalize.go:612), whose failure is an unclassed error, so the landing never reaches its merge offline."
    fix: "Settle in D5 which origin reads a local landing makes before its merge, and what each does offline. Either keep the owner check and the parent-tip fetch and change the Goal and the D5 criterion to say that a local landing with origin unreachable before its merge waits as a `git-transport` stop and lands once origin answers, and that only the pushes after the merge are owed. Or state how the owner verdict PATTERN-owner-machine requires is reached offline. Either way, say that the `ReadParentTips(true)` fetch failure is marked `git-transport`, so D6 waits it out instead of the loop's tackler path."
  - id: F3
    severity: BLOCKING
    class: design
    origin: lens:interactions
    location: _lym/discussion/decision-record.md#D5
    summary: "While one landing's parent push is owed, the local parent is ahead of origin's, and the next local landing on that parent hits `syncParent`'s `ParentAhead` Stuck halt (finalize.go:617-620); D5 names only the lagging and diverged parent, so an outage stops every later landing on that parent, against the Goal and D5's own `Other runs keep committing locally`."
    fix: "Add to D5 the ahead case. A local parent ahead of origin's only by landing commits the landing target records as owed is merged onto as it stands, and the landing target pushes the newest recorded tip. A parent ahead by any other commit stays the Stuck halt it is today. Add to the D5 criteria a test where two local landings on one parent both return done while the first's parent push is owed, and the landing target then pushes the second tip."
  - id: F4
    severity: BLOCKING
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md#D9
    summary: "D9 deletes files that the first parent's ignore rules, read from the first parent's tree, ignore, but git has no read that evaluates ignore rules from a tree: `git check-ignore` takes only `--index`/`--no-index` (git 2.53.0), and in a throwaway repository a commit that deletes `proj/.gitignore` with the project leaves `proj/bin/x` reported as untracked, not ignored, so the #242 case is the one the stated mechanism misses, and the behaviour is unpinned."
    fix: "In D9, name the mechanism that evaluates the first parent's rules, and record the observed git result it rests on with its pin. Examples are matching the first parent's `.gitignore` blobs, every nested one under the deleted directory included, with a gitignore matcher, or materialising them and passing them through `git ls-files --others --ignored --exclude-from`. Pin it either as a recorded command and its output or in the D9 test. State whether `.git/info/exclude` and `core.excludesFile` count. Extend the D9 red-first criterion to a deleted directory whose own nested `.gitignore` the merge deleted."
  - id: F5
    severity: MEDIUM
    class: design
    origin: lens:interactions
    location: _lym/discussion/decision-record.md#D3
    summary: "A refused target leaves the ledger and nothing writes it back, since `Start` refuses while a refused-push record stands (runpusher/start.go:126-129), so the all-clear says every branch is pushed and the bar reads `sync: 0m` while the refused branch is still only local; D5's past-the-merge read, which reads the local parent only while the landing target owes, also flips back to origin's parent for a refused landing push and re-drives Finalize into the `ParentAhead` halt."
    fix: "In D3, keep a refused target in the ledger with a refused mark, set and cleared with its failed-push record. Have the all-clear wait until no entry remains, refused ones included. In D4, count a refused target in the minutes. In D5, have the past-the-merge read take the local parent while the landing target owes or is refused a parent push. Extend the D3 criterion `a refused target leaves the ledger` to say it stays marked refused, and that no all-clear is posted while it stands."
  - id: F6
    severity: MEDIUM
    class: design
    origin: lens:existing-paths
    location: _lym/discussion/decision-record.md#D5
    summary: "`pushParent` today handles a rejected parent push three ways: a protected-branch refusal with its own way forward, `archiveHeldParentMerge` for an adopter-first landing, and the adopter-first repair note (finalize.go:816-836, 960-986; finalize_owner.go:179-200). Once the push moves to the landing target after Finalize returns done, D5 does not say who keeps those cases or who ends a refused landing push."
    fix: "In D5, state for each of the three cases what the landing target does on a refused parent push, and what the failed-push record's way forward names. The case of origin's parent already holding the task's work needs an answer, either the archive done by the landing target or a refusal naming the archive by hand. Also state that a refused landing push is ended by the operator acting on that record's way forward, since no Finalize step remains."
  - id: F7
    severity: MEDIUM
    class: design
    origin: lens:interactions
    location: _lym/discussion/decision-record.md#D2
    summary: "D2 keeps each target's last push attempt and interval in its ledger entry, so a pusher started within the interval waits out the rest, but D3 removes the entry when the push lands, so the next commit finds no last attempt and pushes at once, which undoes `at most once per interval` and the D2 criterion's `60 s after a landed push`."
    fix: "In D3, keep a target's last attempt and interval after its push lands, in a timing record apart from the owed entry or in an entry marked not owed. D4 and the summary then count only owed entries. Removal, hand-over, cancel and the gone-worktree tick still drop the record. State this in D2 and D3."
  - id: F8
    severity: MEDIUM
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md#D7
    summary: "D7's bound, that a commit reachable from a local branch or the code branch's reflog is lym's, rests on unpinned git behaviour and breaks both ways: in a throwaway repository a `git pull --ff-only` of a commit made elsewhere puts it in the branch reflog, so a hand commit an agent pulled and reset away still counts as lym's; and after reflog expiry lym's own dropped commits read as hand commits."
    fix: "In D7, state the reflog behaviour the rule rests on, with its pin. That a fetch writes only remote-tracking reflogs and that a pull or merge writes the branch reflog can be pinned as a recorded command and output or in the D7 test. Then either narrow the rule to reflog entries lym's own commits and transitions write, or state that a hand commit pulled into a local branch counts as accepted, and that an expired reflog makes a reset refuse and name the commit, which D7 then accepts as it accepts the takeover stop."
  - id: F9
    severity: MEDIUM
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md#D9
    summary: "D9's bound lets through more than build output: an ignored nested git repository under a directory the merge emptied counts as an ignored untracked file and its uncommitted work is removed; and `again on every resume` does not say how a resume finds the merge commit once fixer commits sit on top of it or after a second merge-in."
    fix: "In D9, exclude any path holding a `.git` entry from the removal and halt on it with today's reason. Name how a resume finds the merge-in commit, for example from the Finalize record of the merge it made, rather than from HEAD's first parent. Add both to the D9 bound."
  - id: F10
    severity: MEDIUM
    class: design
    origin: handler
    location: _lym/discussion/decision-record.md#D1
    summary: "D1's keep-synchronous list names `the board pushes of internal/hubreconcile/walk.go and internal/tendercli/deps.go` as pushes whose result a caller reads, but both are detached spawns (`boardengine.SpawnSync`, `SpawnPairPush`, `SpawnStatusPush`; walk.go:231-233 says the walk never waits on that push), so the list rests on a false premise and contradicts D1's own rule that those spawns wake the pusher."
    fix: "Drop the hubreconcile and tender board pushes from D1's keep-synchronous list. They reach the pusher through the spawns D1 already moves. Keep only the board owner write and webster reset's records push there."
  - id: F11
    severity: MEDIUM
    class: design
    origin: handler
    location: _lym/discussion/decision-record.md#Acceptance criteria
    summary: "The change must make the backgrounds of PATTERN-pair-remote, PATTERN-run-fsm, PATTERN-landing and PATTERN-daemon-wakeups true: PATTERN-pair-remote's background still says the detached `lym fabric sync` and `add` pushes stay, and that Worktree-Teardown pushes the pair to completion. Yet only a Notes hint names them, and no `Review:` criterion names the doc statements, so the check is left to the reviewer to infer."
    fix: "Add a `Review:` acceptance bullet per background. Each names the statement the background must make: in PATTERN-pair-remote, no detached push outside the pusher and Worktree-Teardown handing an unpushed pair to the dobby; in PATTERN-landing, the parent push leaving Finalize for the landing target; in PATTERN-run-fsm, the pusher's targets; in PATTERN-daemon-wakeups, the pusher's and the driver's waits under `fabric.push_ceiling_s`. Keep the Notes line or drop it as redundant."
  - id: F12
    severity: MEDIUM
    class: consistency
    origin: lens:interactions
    location: _lym/discussion/decision-record.md#Constraints
    summary: "The Constraints line and the declared PATTERN-pair-remote text say the records side goes before code for every target D1 adds, while D5's landing target pushes the parent, a code branch, first and the board `done`, a records commit, after."
    fix: "In the Constraints line, scope the records-before-code order to pair targets, and state that the landing target pushes the parent before the board `done`. Word the PATTERN changes bullet to match, keeping the rule text within the cap."
  - id: F13
    severity: LOW
    class: design
    origin: lens:walkthrough
    location: _lym/discussion/decision-record.md#D1
    summary: "D1 defines owed as `ahead of its origin tracking ref`, which has no value for a branch with no tracking ref yet, such as a never-pushed pair branch, so the ahead check and the ledger have no rule for it."
    fix: "In D1, state that a branch lym owns with no origin tracking ref and at least one commit is owed."
  - id: F14
    severity: LOW
    class: consistency
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md#D7
    summary: "D7 binds `each path the change description of pr-modes-no-agent names`, a set the plan writer cannot read from the record, and `lym board get` returns no task for `pr-modes-no-agent` on this hub."
    fix: "In D7, name the push paths that reset or force an origin branch by function or file, in place of a reference to another entry's change description."
---

### [BLOCKING] The board `done` has no writer or pusher that keeps D5's order

**Location:** `_lym/discussion/decision-record.md#D5`
**Issue:** Today `MarkTaskDone` pushes `done` synchronously through `board.SetStatusPushed`, after the parent and records pushes (`internal/loomcli/landingdeps.go:235-244`).
D5 moves the parent push to the landing target and promises origin never reads `done` first.
It never says who commits `done` or when.
D1 makes the board branch a target of its own and keeps the owner write synchronous.
So a locally committed `done` rides the next board push, while a synchronous `done` fails offline.
Three lenses raised it.

### [BLOCKING] A local landing cannot return done offline under the record's own rules

**Location:** `_lym/discussion/decision-record.md#D5`
**Issue:** Before the merge, Finalize runs the owner check's origin reconcile (`internal/landingshed/finalize_owner.go:46-54`), which D6 turns into an uncapped `git-transport` wait.
It also fetches the parent tips (`internal/landingshed/finalize.go:612`), and that failure has no transient class.
The Goal and the D5 criterion claim the landing returns done while origin is unreachable; it waits or fails instead.

### [BLOCKING] A second landing on a parent whose landing push is owed halts Stuck

**Location:** `_lym/discussion/decision-record.md#D5`
**Issue:** An owed landing push leaves the local parent ahead of origin's.
`syncParent` refuses `ParentAhead` with a Stuck halt (`internal/landingshed/finalize.go:617-620`).
D5 settles only the lagging and diverged parent.

### [BLOCKING] D9's ignore evaluation from a tree has no git read and is unpinned

**Location:** `_lym/discussion/decision-record.md#D9`
**Issue:** The removal deletes files, and it rests on git evaluating ignore rules from the first parent's tree.
`git check-ignore -h` on git 2.53.0 offers no tree source.
The bound-breaker lens's throwaway repository showed the #242 case fails: once the merge deletes a nested `.gitignore`, its build output reads as untracked.
The rubric's unpinned-tool-fact rule applies, and the motivating case fails.

### [MEDIUM] A refused target drops out of the ledger, the all-clear and the bar

**Location:** `_lym/discussion/decision-record.md#D3`
**Issue:** D3 removes a refused target from the ledger, and the ahead check writes entries only when it starts a pusher, which `Start` refuses while a refused record stands (`internal/runpusher/start.go`).
The all-clear and `sync: 0m` then hide work that is still local.
D5's past-the-merge read, keyed on an owed push, flips back to origin's parent for a refused landing push.

### [MEDIUM] The rejected-parent-push cases of `pushParent` have no owner after D5

**Location:** `_lym/discussion/decision-record.md#D5`
**Issue:** The protected-branch way forward, `archiveHeldParentMerge` and the adopter-first repair live in Finalize's `pushParent` (`internal/landingshed/finalize.go:816-836, 960-986`).
Once the push leaves Finalize, no Decision says who handles them or who ends a refused landing push.

### [MEDIUM] D3 drops the timing D2 keeps in the same entry

**Location:** `_lym/discussion/decision-record.md#D2`
**Issue:** D2 stores the last attempt and interval in the ledger entry, and D3 removes that entry when the push lands.
So the interval is lost exactly when D2's criterion needs it.

### [MEDIUM] D7's reachability bound is unpinned and leaks both ways

**Location:** `_lym/discussion/decision-record.md#D7`
**Issue:** A pull of a hand commit writes the branch reflog, which the bound-breaker lens pinned in a throwaway repository, so a pulled-then-dropped hand commit counts as lym's.
Reflog expiry makes lym's own commits read as hand commits.
The git behaviour the rule rests on is stated without a pin.

### [MEDIUM] D9's bound reaches nested repositories and leaves the resume's merge lookup open

**Location:** `_lym/discussion/decision-record.md#D9`
**Issue:** An ignored nested repository under the emptied directory falls inside the bound.
The rule also does not say how a resume finds the merge commit once commits sit on top of it.

### [MEDIUM] D1 keeps two pushes synchronous that are detached spawns

**Location:** `_lym/discussion/decision-record.md#D1`
**Issue:** `internal/hubreconcile/walk.go:231-233` says the walk never waits on its board push, which is a `boardengine.SpawnSync`.
`internal/tendercli/deps.go:140-155` spawns `SpawnPairPush`, `SpawnStatusPush` and `SpawnSync`.
No caller reads their result, so the keep list's stated reason is false.

### [MEDIUM] The PATTERN background edits the change needs are not acceptance criteria

**Location:** `_lym/discussion/decision-record.md#Acceptance criteria`
**Issue:** `pattern/PATTERN-pair-remote.md` still says the detached `lym fabric sync` and `add` pushes stay, and that Worktree-Teardown pushes the pair to completion.
Only the Notes name the four backgrounds; no `Review:` bullet names the statements, against the spec's acceptance rule and the rubric's check-left-to-infer bullet.

### [MEDIUM] The order constraint contradicts the landing target's order

**Location:** `_lym/discussion/decision-record.md#Constraints`
**Issue:** The Constraint and the declared PATTERN-pair-remote text put records before code for every target.
D5's landing target pushes the parent, a code branch, before the board `done`, a records commit.

### [LOW] D1's owed rule has no case for a branch without a tracking ref

**Location:** `_lym/discussion/decision-record.md#D1`
**Issue:** A never-pushed branch has no origin tracking ref, so "ahead of its origin tracking ref" is undefined for it.

### [LOW] D7 binds a path set the record does not name

**Location:** `_lym/discussion/decision-record.md#D7`
**Issue:** The guard's reach depends on another entry's change description, which the plan writer does not read and which `lym board get` does not resolve on this hub.

## Rejected

- Walkthrough lens, D1: the record never names `fabricengine.RunCommitsAhead` as the read to change. Rejected as call-site enumeration, which the rubric's Do-not-flag list leaves to the plan writer; D1 states the rule and its criterion pins it.
- Bound-breaker lens, D6 classification focus: the lens held the bound, since rate limits read non-transient and an auth failure is a refusal; no finding.

## Focus departures

- "Premises and board fit: check the root-cause statements in Constraints and the claims in D10 and D12 against the code and issues, check the board for entries or decision notes that overlap or contradict (`fabric-core-push-origin`, `pr-modes-no-agent` among them) ..."
  Partly driven. `lym board get` returns `task: null` for `push-retry-not-halt`, `fabric-core-push-origin` and `pr-modes-no-agent` on this hub, and no `Decision for push-retry-not-halt:` note is listed.
  So the board-fit check against those entries could not be run.
  The root-cause statements and D12 were checked against the code; D10's gate-package claim was not checked.
- "Open risks: for each line, settle whether it is a question only the parent can answer or a choice the writer can make, and check the entry on the board against Scope Out and D3/D4."
  The classification was done: the hub-versus-machine scope and the catch-up fetch line are parent questions about the entry's words, and the third line is a stated consequence, not a question.
  The check against the board entry could not be run, since the entry does not resolve on this hub.
