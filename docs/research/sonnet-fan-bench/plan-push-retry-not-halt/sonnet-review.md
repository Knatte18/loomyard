---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:guard-reach
    location: _lym/plan/09-records-hold.md:29
    summary: "The records hold lives only in `PushRun`, but `lym fabric push` in a task pair calls `fabricengine.PushPairAnchored` directly (internal/fabriccli/weft_verbs.go:314), so it sends the held records commit and every later one while the landing entry stands or past a drop, against D1 and D5."
    fix: "In card 9, add `internal/fabriccli#addWeftVerbs` under **Edit:** and `internal/fabriccli/doc.go` under **Uses:**. Extend the Intent: the ordinary branch of `lym fabric push` reads `pushledger.HeldRecordsCommit` for the pair's slug and passes it as `PairPush.RecordsHold`, so the verb pushes the records only up to the hold's first parent. A task pair holding no commit pushes whole, as today. Replace the Bound line with: `lym fabric push` pushes a pair whole only while no landing entry or `HeldRecords` holds the run's records; a beam's own landing on the prime holds its records like any run's. Add a row to `TestPushRun_StopsShortOfAHeldRecordsCommit`, or a tier1 row in fabriccli's push test, that runs `lym fabric push` in a pair with a standing landing and asserts origin's records branch lacks the held commit. Overlay-checked together with F7, F8 and F11's target changes: no new blocking finding."
  - id: F2
    severity: BLOCKING
    class: design
    origin: lens:guard-reach
    location: _lym/plan/09-records-hold.md:32
    summary: "Card 11 step 5 pushes a beam parent through `PushRun` with the judged tip as its code ceiling, but `RunPush` (internal/pairteardown/handover.go:22-37) gets no ceiling field, and card 9 has `PushRun` derive `CodeCeiling` as the first parent of the oldest landing. The parent pusher's own push therefore never sends a landing commit, and every beam-parent landing stays owed for good."
    fix: "In card 9, add `internal/pairteardown#RunPush` under **Edit:**. It gains `CodeCeiling`, which `PushRun` copies into `PairPush.CodeCeiling`. Only when that field is empty and the beam's target holds landings does `PushRun` derive the ceiling as the first parent of the oldest landing's tip. Rewrite card 11 step 5 to say the beam parent's `PushTip` calls `PushRun` with `RunPush.CodeCeiling` set to the newest tip not held back. Add a `TestParentPush` or `TestPushRun_StopsShortOfAHeldRecordsCommit` row: a beam pair holding a landing, pushed with an explicit ceiling at the landing tip, puts the landing tip on origin. Overlay-checked with F1."
  - id: F3
    severity: BLOCKING
    class: design
    origin: lens:guard-reach
    location: _lym/plan/19-teardown-hands-to-dobby.md:68
    summary: "`lym batten cancel` reaches card 19's `EndForCancel` check only after `ExemptGate`, `TakeMarker`, and `WriteIntent` plus `CommitRecord` with its push spawned (internal/battencli/cancel.go:317-393). Its earlier reached-parent refusal reads origin alone (`childParentHolds`, internal/battencli/cancelcmd.go:473-483), so it misses a run that landed locally with its push owed. D13 requires every teardown to refuse before any mutation."
    fix: "In card 19, add `internal/battencli#childParentHolds` under **Edit:**. Extend the Intent: with pushes on, `childParentHolds` reads the work as on the parent when origin's parent holds it, and also when a landing entry of the run stands (`pushledger.HeldRecordsCommit` reads held) and the local parent holds it, as card 15 reads past the merge. The cancel then refuses at its reached-parent check (cancel.go:341), before any mutation. Keep the `EndForCancel` check as the composite's guard for other callers. Add a row to the cancel's existing tests: a run whose landing entry stands is refused before `TakeMarker` and `WriteIntent`. Overlay-checked with F1."
  - id: F4
    severity: BLOCKING
    class: design
    origin: handler
    location: _lym/plan/05-pusher-interval.md:53
    summary: "A pair whose records branch is ahead only by a held commit never reads level. Card 9 pushes to `<hold>^`, and `RunCommitsAhead` still reads it ahead, so the pusher re-pushes every base interval. Card 5's and card 6's level removal is never reached, and the ledger entry stands until `lym fabric remove` after a drop. D3's period, summary and all-clear stay open, against D3's rule that the all-clear waits only until every landing is settled or dropped."
    fix: "In card 5, define the pair target's `Ahead` as ahead past the held commit. When `pushledger.HeldRecordsCommit` reads the run held, the records side counts as level once origin holds the hold's first parent, and the code side is read as today. A target ahead only by held commits then reads level: the pass ends with no push, and the entry is dropped unless it holds landings. Carry `HeldRecords` outside the owed ledger, for example as a field the summary and `SyncStatus` skip, so D3's all-clear and D4's minutes ignore it. Say the same in card 6's starter and card 20's period rule. Add `TestRun` rows: a pair ahead only by its held commit pushes nothing and reads level, and an entry holding only `HeldRecords` keeps no owed period open in `TestPushSummary`."
  - id: F5
    severity: BLOCKING
    class: design
    origin: handler
    location: _lym/plan/04-push-ledger.md:41
    summary: "No card says who writes an entry's `Worktree` and `Slug`. Card 5's pass and card 6's starter write an entry with only `FirstOwed` and `IntervalS`, and card 11's `RecordLanding` names neither. Card 6's `PruneLedger` removes an entry whose `Worktree` no longer stands, so an entry with an empty `Worktree` (the board's, or a landing-key entry) can be pruned with its landings. `HeldRecordsCommit` finds `HeldRecords` by `Slug`, so an entry with no `Slug` loses the hold after a drop."
    fix: "In card 4, state that `Update`'s callers set `Worktree` and `Slug` on every write: the target's code worktree and run slug for a pair, the prime's code worktree for the prime's records and landing targets, and empty for the board. In cards 5, 6 and 11, state that the pass, the starter, `RecordLanding` and the drop's `HeldRecords` move each write both from the `Target` (a drop onto an absent pair entry creates it with the pair's worktree and slug). In card 6, state that `PruneLedger` skips an entry with an empty `Worktree` and never removes an entry holding landings. Add a `TestPruneLedger` row for a board entry and a landing entry that stay."
  - id: F6
    severity: BLOCKING
    class: design
    origin: handler
    location: _lym/plan/11-parent-pusher.md:71
    summary: "PATTERN-test-stand-ins: card 11's `TestParentPush` drives fake `ParentDeps` that production fills from `fabricengine`, `boardengine` and `pairteardown` (`PushPrimeCodeTip`, `PullBolt`, the `done` write, `HandOverOwnedElsewhere`). Card 17's `TestPushOwedForCatchUp` fakes `pairteardown.PushRun` returning `fabricengine.ErrPushLockBusy`, and card 19 fakes `landingStands`, which `pushledger` fills. Each is a hand-written stand-in for another repository module, and the D5 and D8 criteria they claim are reached only through those fakes."
    fix: "In card 11, make `TestParentPush` a tier1 test over a hub fixture (`hubforge`) whose seams `pusherDeps` fills for real. Origin's states (owned elsewhere, holds the tip, holds the work under another commit, unreachable) are built through the real Bolt, board and git writers, and only the clock is injected. Restate its tier and seconds. In card 17, drive `pushOwedForCatchUp` over a hub fixture whose push lock is held through `internal/lock`, so `ErrPushLockBusy` comes from the real `PushRun`, and keep `Start` as a recording wrapper only. In card 19, feed `TestTeardown_CallSequence`'s refusal rows a landing entry written through `pushledger.Update` under `t.TempDir()`, not a fake read. Unverified: whether a held push lock in a tier1 fixture provokes `ErrPushLockBusy` within `StatusPushLockWait` without a long wait."
  - id: F7
    severity: BLOCKING
    class: design
    origin: lens:repo-invariants
    location: _lym/plan/04-push-ledger.md:3
    summary: "The new package `internal/pushledger` gets `ledger_test.go`, and `TestSyncStatus` from card 21, but no `TestMain`. PATTERN-test-isolation requires one calling `gitkit.HermeticGitEnv()` and `tmuxkit.Main` (pattern/PATTERN-test-isolation.md:7,16-17), and cmd/lym/hermeticenv_test.go enforces it, so card 4 cannot pass its own gate."
    fix: "In card 4, add `internal/pushledger/testmain_test.go` under **Create:**. Add an Intent line before the `ledger_test.go` line: `internal/pushledger/testmain_test.go` is untagged and holds the package's `TestMain`, which calls `gitkit.HermeticGitEnv()` and then `tmuxkit.Main`, as `internal/runpusher/testmain_test.go` does. Overlay-checked with F1."
  - id: F8
    severity: BLOCKING
    class: consistency
    origin: lens:affected-set
    location: _lym/plan/12-finalize-local-landing.md:21
    summary: "Card 12 deletes `loomcli#parentMergeArchiver`, the only production caller of `fabricengine.ArchiveParentMerge` (internal/loomcli/landingdeps.go:928). That leaves the function reachable only from internal/fabricengine/archiveparent_integration_test.go, against PATTERN-test-only-code, and internal/fabricengine/doc.go:162 still names it."
    fix: "In card 12, add `internal/fabricengine#ArchiveParentMerge` and `internal/fabricengine_test#TestArchiveParentMerge` under **Delete:**, and `internal/fabricengine/doc.go` under **Edit:**, with an Intent line dropping the doc clause that names the parent-merge archive. Drop `internal/fabricengine/doc.go` from the **Uses:** of cards 8, 9 and 10, which run before card 12, as `uses-later-target` requires; card 8's then-empty **Uses:** heading goes. Overlay-checked with F1, F7 and F11: no new blocking finding."
  - id: F9
    severity: MEDIUM
    class: consistency
    origin: lens:guard-reach
    location: _lym/plan/11-parent-pusher.md:60
    summary: "Step 2 removes a dropped landing's entry, but its landing commit keeps the `Lym-Landing` trailer, so step 4's check for a landing commit no entry records matches it on the next pass. That refuses the same tip with `lym loom resume`, which cannot record a landing whose work origin already holds (card 12 records only while origin lacks it). Two refusals of one tip name conflicting ways forward, one of them dead."
    fix: "In card 11, have step 4 skip a landing commit whose run step 2 dropped, read from the run's pair entry `HeldRecords` or a dropped-run list the drop writes to the parent entry. That tip keeps only step 2's rebase refusal. Add a `TestParentPush` row: a dropped landing with a newer landing on it refuses once, naming the rebase and not `lym loom resume`."
  - id: F10
    severity: MEDIUM
    class: consistency
    origin: lens:affected-set
    location: _lym/plan/07-spawns-start-the-pusher.md:43
    summary: "Card 7 stops setting `PauseSlug`, `TeardownSlug` and `ParentLocked` and deletes `parentLockHeldBy`. The existing subtests that assert them break: `PrimePushesRecordsOnlyUnderTheGateSlug`, `PairWhoseSlugHoldsAParentLockSpawnsParentLocked` and `UnreadableParentLockRecordsLeaveItUnmarkedAndWarn` (internal/fabricengine/spawn_status_integration_test.go:50,89-104,109). The card dispositions none of them."
    fix: "In card 7's Tests paragraph, name those three subtests of `TestSpawnStatusPush`. The two parent-lock subtests go with `parentLockHeldBy`. `PrimePushesRecordsOnlyUnderTheGateSlug` and `TaskPairPushesBothSidesUnderItsOwnSlug` keep asserting the request's worktree and slug, and assert the pusher command line in place of the dropped fields. Unverified: that the rewritten subtests still fail once `pushSpawnCommand` is broken."
  - id: F11
    severity: MEDIUM
    class: design
    origin: lens:repo-invariants
    location: _lym/plan/19-teardown-hands-to-dobby.md:36
    summary: "The cards list the package docs their Intents falsify only under Uses. Examples: internal/pairteardown/doc.go:130,140,168-180 (`PushRun` serves the teardown; no `ErrLandingStands`, no records hold), internal/loomcli/doc.go:225,241-242 (the pusher verb's flags; the landing's pushes), and internal/dobbyengine/doc.go:39,114-126 (the tick's notices miss the push summary and the waiting run)."
    fix: "Move `internal/pairteardown/doc.go` to **Edit:** in card 19 and drop it from the **Uses:** of cards 5, 9 and 15. Move `internal/loomcli/doc.go` to **Edit:** in cards 6 and 12 and drop it from the **Uses:** of cards 3, 5 and 11. Move `internal/dobbyengine/doc.go` to **Edit:** in card 20 and drop it from card 3's **Uses:**. Each editing card's Intent names the paragraphs listed in the summary and what they now say. Overlay-checked together with F1, F7 and F8: the combined run reports no blocking finding."
  - id: F12
    severity: LOW
    class: consistency
    origin: lens:repo-invariants
    location: _lym/plan/02-driver-network-wait.md:59
    summary: "Card 2's Intent rewrites the network-wait paragraph of internal/sheddriver/doc.go but leaves the rule row at doc.go:42, which hands a failure past the cap back with a notice, standing against the removed hand-back."
    fix: "In card 2's Intent, add that the rule row at internal/sheddriver/doc.go:42 is rewritten: a network-class failure is re-stepped with waits for as long as it stays network-class."
  - id: F13
    severity: LOW
    class: scope
    origin: lens:affected-set
    location: _lym/plan/07-spawns-start-the-pusher.md:34
    summary: "Once `spawnSync` launches `loom pusher --board`, nothing passes the hidden `--deferrable` flag (`boardengine.DeferrableSyncFlag`, internal/boardengine/spawn.go:18-20), and card 7 neither removes nor keeps that path on purpose."
    fix: "In card 7, state whether `lym board sync --deferrable` and `DeferrableSyncFlag` stay for operators or go. If they go, list `internal/boardengine#DeferrableSyncFlag` and the flag's handling under **Delete:**/**Edit:** with the `boardengine/doc.go` line."
  - id: F14
    severity: LOW
    class: consistency
    origin: handler
    location: _lym/plan/19-teardown-hands-to-dobby.md:80
    summary: "Card 19 widens tier0 `TestEndForCancel` and creates tier0 `TestWorktreeTeardown_AFalseLevelEndsDoneWithThePairStanding` without an estimate of the seconds either adds, which the plan tier0 budget requires."
    fix: "In card 19's Tests paragraph, add a seconds estimate to the `TestEndForCancel` row and to `TestWorktreeTeardown_AFalseLevelEndsDoneWithThePairStanding`, such as under a second to one tier0 run."
  - id: F15
    severity: LOW
    class: consistency
    origin: handler
    location: _lym/plan/00-overview.md:66
    summary: "Under Shared Decisions, the landing-trailer decision carries two `Applies to:` lines, and the landing-entry decision above it carries none. The second line (cards 4, 9, 11, 12, 15, 16, 17 and 19) belongs to the landing-entry decision."
    fix: "In 00-overview.md, move the line `- **Applies to:** cards 4, 9, 11, 12, 15, 16, 17 and 19` to the end of the `### Decision: a landing entry is the hold and the pending done write` block, after its Rationale. If the gate refuses edits to the overview outside its Card Index, defer the finding, naming that constraint."
---

The plan carries D1 to D13 card by card, and the decision record's added entries are traced into cards 10, 11, 12, 13 and 19.
It fails where the ledger, the records hold and the parent target meet.
The hold misses one push verb, the beam parent's push cannot pass its own ceiling, a held pair never reads level, and the entry fields the prune and the hold read have no stated writer.

### [BLOCKING] `lym fabric push` bypasses the records hold

**Location:** `_lym/plan/09-records-hold.md:29`

**Issue:** Card 9 binds the hold through `PushRun`, and its Bound exempts `lym fabric push` only in a beam's worktree.
The verb's ordinary branch in `internal/fabriccli/weft_verbs.go:314` calls `PushPairAnchored` with no `RecordsHold` in every pair.
D7 names that verb as the way forward in the task worktree, so a run with a standing landing reaches it and sends the held records commit.
D1 says no synchronous push of a run's pair records sends it, and D5 binds the hold to every such push.

### [BLOCKING] The beam parent's push has no way to pass its ceiling

**Location:** `_lym/plan/09-records-hold.md:32`

**Issue:** `RunPush` (`internal/pairteardown/handover.go:22-37`) carries no ceiling, and card 9 has `PushRun` derive one below the oldest landing whenever the beam target holds landings.
Card 11 step 5's "with that tip as its code ceiling" has no channel, so the parent pusher never puts a landing tip on origin's beam branch.
Step 1 never settles, and each run's hold and D13 refusal last for good.

### [BLOCKING] Batten cancel mutates before the landing check

**Location:** `_lym/plan/19-teardown-hands-to-dobby.md:68`

**Issue:** `internal/battencli/cancel.go:317-393` exempts the gate, takes the marker, writes the cancel intent and commits it with its push spawned before `EndForCancel` runs.
Its reached-parent refusal reads `OriginParentHoldsTaskWork` alone (`internal/battencli/cancelcmd.go:479-482`), which is false exactly while the landing push is owed.
D13 asks that every teardown refuse before any mutation.

### [BLOCKING] A held pair never reads level

**Location:** `_lym/plan/05-pusher-interval.md:53`

**Issue:** Card 9 stops the records push at `<hold>^`, and `RunCommitsAhead` keeps reading the branch ahead by the held commit.
The pusher re-pushes every base interval, since each stop-short push reads as landed.
The "level, removes the entry unless it holds landings or `HeldRecords`" branch of cards 5 and 6 is never reached.
After a drop the entry stays until `lym fabric remove`, so D3's all-clear never posts, though D3 says it waits only until every landing is settled or dropped.

### [BLOCKING] No writer of an entry's `Worktree` and `Slug`

**Location:** `_lym/plan/04-push-ledger.md:41`

**Issue:** Card 4 declares `Worktree` and `Slug`.
`PruneLedger` (card 6) keys on `Worktree`, and `HeldRecordsCommit` keys a dropped landing's hold on `Slug`.
Cards 5, 6 and 11 write entries without naming either field.
An empty `Worktree` is then pruned with any landings it holds, and a pair entry with no `Slug` drops the hold after a drop.

### [BLOCKING] New tests stand in for other repository modules

**Location:** `_lym/plan/11-parent-pusher.md:71`

**Issue:** PATTERN-test-stand-ins forbids a fake that simulates another module, an interface the module under test declares included.
`TestParentPush` fakes every `ParentDeps` seam that `fabricengine`, `boardengine` and `pairteardown` fill, and carries most of D5's criteria.
Card 17's catch-up test fakes `PushRun`'s lock error, and card 19 fakes the ledger's landing read.

### [BLOCKING] `internal/pushledger` has no `TestMain`

**Location:** `_lym/plan/04-push-ledger.md:3`

**Issue:** PATTERN-test-isolation requires every test package to have a `TestMain` calling `gitkit.HermeticGitEnv()` and `tmuxkit.Main`, enforced by `cmd/lym/hermeticenv_test.go`.
Card 4 creates a test file in a new package without one.

### [BLOCKING] `ArchiveParentMerge` is left test-only

**Location:** `_lym/plan/12-finalize-local-landing.md:21`

**Issue:** Card 12 deletes `internal/loomcli/landingdeps.go:928`'s `parentMergeArchiver`, the function's only production caller.
That leaves `fabricengine.ArchiveParentMerge` reachable only from its integration test, against PATTERN-test-only-code.

### [MEDIUM] A dropped landing's commit meets the unrecorded-landing refusal

**Location:** `_lym/plan/11-parent-pusher.md:60`

**Issue:** The trailer outlives the dropped entry, so step 4 refuses the dropped commit again, naming `lym loom resume`, which cannot record a landing that origin already holds.

### [MEDIUM] `TestSpawnStatusPush` subtests that assert dropped fields

**Location:** `_lym/plan/07-spawns-start-the-pusher.md:43`

**Issue:** Three subtests of `internal/fabricengine/spawn_status_integration_test.go` assert fields and a helper that card 7 removes, and the card dispositions none of them.

### [MEDIUM] Package docs the cards falsify are listed only under Uses

**Location:** `_lym/plan/19-teardown-hands-to-dobby.md:36`

**Issue:** `pairteardown/doc.go`, `loomcli/doc.go` and `dobbyengine/doc.go` describe behaviour that cards 6, 9, 12, 19 and 20 change, and no card edits the stale paragraphs.
The fix moves each doc to the last card that falsifies it and drops it from earlier cards' Uses, which `uses-later-target` requires.

### [LOW] The hand-back rule row in `sheddriver/doc.go` stays

**Location:** `_lym/plan/02-driver-network-wait.md:59`

**Issue:** Card 2 leaves the rule row at `internal/sheddriver/doc.go:42` describing the removed hand-back.

### [LOW] `--deferrable` left without a caller

**Location:** `_lym/plan/07-spawns-start-the-pusher.md:34`

**Issue:** No spawn passes `boardengine.DeferrableSyncFlag` any more, and card 7 does not say whether the flag stays.

### [LOW] Tier0 estimates missing on card 19

**Location:** `_lym/plan/19-teardown-hands-to-dobby.md:80`

**Issue:** Two tier0 tests that card 19 creates or widens state no seconds estimate; the plan's other estimates sum to about 20 seconds, well inside the 60 s budget.

### [LOW] An `Applies to:` line sits under the wrong Shared Decision

**Location:** `_lym/plan/00-overview.md:66`

**Issue:** The trailer decision has two `Applies to:` lines, and the landing-entry decision has none.

## Rejected

- guard-reach finding 4 (MEDIUM, held pair never level) is merged into F4, raised to BLOCKING because it breaks D3's all-clear after a drop.
- repo-invariants F6 duplicates affected-set finding 1 and is merged into F8.
- repo-invariants F2, F3 and F4 are one recurring gap in how cards list falsified docs, filed once as F11.

## Focus departures

- "D6 waiting run, cards 2, 3 and 12: trace the driver lock, wait record and halt note across a step run by the Go driver, a step run by hand while a driver holds the lock, a killed driver and a driver restart." I traced the Go-driver step, the killed driver and the restart through cards 2 and 3. I did not trace a step run by hand while a driver holds the lock, so whether `failedHalt` then wrongly suppresses that step's note is unsettled.
- "Acceptance criteria one by one against the tests the cards name." I settled the D5 criteria that `TestParentPush` and the catch-up test carry (F6). I did not walk D11's list or D1's three spawn verbs criterion by criterion through `landLocally` and `pusherDeps`.
- "Attack surface and reachability: for each new verb, flag, request field and refusal." The guard-reach lens covered the refusals and the request fields. I did not check that each introducing card's Intent states the bound of `sync-status`, the pusher's `--board`, `--landing` and `--push-now` flags, or `SingleAttempt`.
- "Repository-wide claims: search for every detached push spawn, every synchronous push, every pull of the prime." I searched the spawns and every `PushRun` and `PushPairAnchored` call (F1). I did not search every pull of the prime against card 16.
