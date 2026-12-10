---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: "lens:affected-set"
    location: "_lym/plan/05-usage-wiring.md:29"
    summary: "Card 5 misses webstercli's hub runner, which spawns the recovery agents, verify fixers and plan fixers of a tapestry run, so D12's every-session usage record and D13's tapestry cells undercount"
    fix: "In card 5, add `internal/webstercli#websterCLI.wireHub` under **Edit:** and `internal/webstercli/doc.go` under **Uses:**, and extend the Intent's runner list with a bullet: `websterCLI.wireHub`, beside `SetNotifier`, installs `runner.SetSessionEnd(shedadapters.UsageRecorder(loc, shuttleengines.RecordReaders()))`, so the sessions `lym webster recover-batch`, `fix-verify` and `fix-plan` start (websterengine/recoverbatch.go:339, planfixer.go:158, verifyfixer.go:213) write their usage files. Also correct the claim that Webster's master and its forks cover Webster. Checked with lym loom validate-plan --overlay: no new blocking finding."
  - id: F2
    severity: BLOCKING
    class: design
    origin: "lens:repo-invariants"
    location: "_lym/plan/23-raddle-recipe.md:20"
    summary: "Cards 23, 18, 25 and 6 add seams to shedrecipe.Env or its nested deps but leave the shared seam fixtures untargeted, so the reflective seam tests fail at each card's own gate"
    fix: "Card 23: move `internal/loomcli#TestWire_EverySeamFilled`, `internal/battencli#TestWire_EverySeamFilled`, `internal/loomcli#TestWire_BeamRecipe`, `#TestWire_DarnRecipe`, `#TestWire_SamplerRecipe` and the five `internal/testkit/envkit` tests from **Uses:** to **Edit:**, and add `internal/testkit/envkit#FullEnv` and `internal/battencli#intentionallyNil` under **Edit:**. Its Intent then names the `//lym:seam` lines for `shedrecipe#RaddleWriteEnv`, `loomshed#RaddleWriteDeps`, `loomshed#RaddleCheck` and `loomshed#RaddleFileDeps` on those tests, the `FullEnv` fill of both fields, and batten's `intentionallyNil` rows for the loom-only `RaddleWrite.*` and `RaddleFile.*` paths. Card 18: add `internal/testkit/envkit#FullEnv` under **Edit:** for `RecordWrite.ReadStored`, and drop the eight seam tests from its **Uses:**. Card 6: add `internal/testkit/envkit#nilLegal` under **Edit:** for `Landing.RecordLandedSize`, and drop the same eight tests from its **Uses:**. Without both drops the gate raises uses-later-target against card 23. Card 25: add `internal/testkit/envkit#FullEnv` (for `Pawl.HandOff` and `Paths.HandOffMarker`) and `internal/battencli#intentionallyNil` (for `Pawl.HandOff`) under **Edit:**. Checked with lym loom validate-plan --overlay: no new blocking finding. Unverified: whether batten's `intentionallyNil` lists the new loom-only paths per field or per struct; envkit.go and wire_seams_test.go were not read past the fork's cited lines."
  - id: F3
    severity: BLOCKING
    class: design
    origin: "lens:repo-invariants"
    location: "_lym/plan/21-raddle-write-producer.md:31"
    summary: "Card 21 maps the raddle role in roleOpeningStencils, but its stencil carries neither the parent nor the edit directive marker, which breaks PATTERN-parent-directive and fails TestStencils_OpeningStencilsRenderParentDirective and ...RenderEditDirective"
    fix: "In card 21's Intent, add to the stencil's bullet list that `raddle-template-agent.md` carries the `{{.parent_directive}}` and `{{.edit_directive}}` markers, as every role's opening stencil does (contracts/stencils/parentdirective_test.go:110-131). `RaddleTable` fills both values the way the other opening-stencil seat tables do. Unverified: the site that fills those values for the discussion lead seat, since `internal/loomengine/discussiontable.go` holds no `parent_directive` literal; the fixer finds that fill and names it in the Intent."
  - id: F4
    severity: MEDIUM
    class: decision
    origin: "lens:guard-reach"
    location: "_lym/plan/16-board-raddle-writes.md:31"
    summary: "The step-3 done marker keys on created and hash, so a Raddle-File reached after step 3 with a changed approved proposal files a second set of entries and overwrites the store, dropping the first filing's slugs from the no-reuse rule"
    fix: "The parent rules, since D9's marker text and D2's own-stamp pass set this behaviour. The two paths that reach it: a halt after step 3 followed by `lym loom goto Raddle-Write` and a changed approval (card 21 takes a goto as a fresh entry); and a fresh start after `lym batten cancel`, which card 24 passes for an entry the store holds under its own `created` (startguard.go:195 judges only a start with no status file). Choice 1: accept the double filing as an operator-driven edge. Choice 2: record an Added after Discussion entry that makes a store directory carrying the run entry's `created` mark step 3 done whatever its hash. Cards 16 and 22 then refuse a filing whose hash differs, naming the earlier filing and `lym board raddle <sketch>`, and card 24 refuses, rather than passes, a fresh start whose own Sketch record the store already holds."
  - id: F5
    severity: MEDIUM
    class: consistency
    origin: "lens:affected-set"
    location: "_lym/plan/23-raddle-recipe.md:48"
    summary: "arbiterRecipeDescription describes every recipe with no Finalize row as a task's Discussion, so a raddle run's arbiter prompt misdescribes it, and no card edits it"
    fix: "In card 23, add `internal/loomcli#arbiterRecipeDescription` under **Edit:**. The Intent states that a recipe with a `RaddleFile` row is described as a raddle run, which proposes how a Sketch splits and files the approved proposal on the board, with no landing; the branch is checked before the no-Finalize branch (internal/loomcli/arbiterprompt.go:38). `TestRecipeKeyedWiring`'s raddle row, already a target, asserts that description. Checked with lym loom validate-plan --overlay: no new blocking finding."
  - id: F6
    severity: MEDIUM
    class: consistency
    origin: handler
    location: "_lym/plan/01-shuttle-usage-split.md:15"
    summary: "Card 1 lists parsedTranscript.tokens under Uses and says Claude.SessionUsage fills the four counts from the totals it sums today, but tokens returns only fresh and cacheRead, so its results must change"
    fix: "In card 1, move `internal/shuttleengine/claudeengine#parsedTranscript.tokens` from **Uses:** to **Edit:** with the re-sign arrow `-> func (p parsedTranscript) tokens() (input, cacheWrite, cacheRead, output int)`. Reword the Intent: `tokens` returns the four sums apart, and `Claude.SessionUsage` fills the four from them and derives `Fresh` as input plus cache-write plus output. Evidence: internal/shuttleengine/claudeengine/usage.go:499-507, whose only caller is `Claude.SessionUsage` (usage.go:294,304). Checked with lym loom validate-plan --overlay: no new blocking finding."
  - id: F7
    severity: MEDIUM
    class: design
    origin: handler
    location: "_lym/plan/01-shuttle-usage-split.md:25"
    summary: "No card that creates or widens a tier0 test states the seconds it adds, so the plan cannot show it stays within the 60-second plan tier0 budget"
    fix: "In each card whose Intent creates or widens a tier0 test, add one sentence to the Intent giving the seconds the test adds to one tier0 run. Those cards are 1, 2, 3, 4, 5, 6 (TestRunUsageRecord and the Finalize rows), 7 to 14, and 16 to 26; card 20's TestRaddleBoardContext and card 6's TestFabric_DiffSize are tier1 and take none. Keep the estimates' sum within 60 seconds. A test that cannot fit moves to tier1 or joins an existing test."
  - id: F8
    severity: MEDIUM
    class: decision
    origin: handler
    location: "_lym/plan/16-board-raddle-writes.md:30"
    summary: "The decision record's PATTERN-pair-parent Constraint has filed entries take the Sketch's parent level through hubgeom's one parent read, but the filing-level shared decision copies the Sketch's own project field and reads no hubgeom parent, a departure no Added after Discussion entry records"
    fix: "The parent rules. Choice 1: accept the plan's reading, under which copying the Sketch's `project` field keeps every filed entry's `ParentBeam` equal to the Sketch's, and record an Added after Discussion entry restating the Constraint that way. Choice 2: have cards 16, 22 and 23 read the filing level through `hubgeom.ParentOf`, which answers the nearest beam and so skips a grouping project; D9's own Sketch-level wording then needs restating."
  - id: F9
    severity: LOW
    class: design
    origin: handler
    location: "_lym/plan/04-usage-record-writer.md:76"
    summary: "Card 4 leaves the teardown lock's shared takers for the implementer to grep, with a rule to keep the old PATTERN-slug-remote-order line on what it finds"
    fix: "In card 4, replace the sentence on line 76 with the researched fact: only fabricengine's detached push holding a teardown slug (internal/fabricengine/teardownlock.go:81) and `PushPairAnchored` (internal/fabricengine/pushanchored.go:164) take the teardown lock shared, both pair pushes, so the prescribed `PATTERN-slug-remote-order` line applies as written."
  - id: F10
    severity: LOW
    class: consistency
    origin: handler
    location: "_lym/plan/03-shuttle-session-end-hook.md:30"
    summary: "Card 3 asserts the hook in the done, stuck and died rows of TestRun_Finalize_ReportsUsageAndTimes, but shuttle has no stuck outcome and the test has no such row"
    fix: "In card 3's Intent, replace `done, stuck and died rows` with the outcomes shuttle has (done, died, timeout or api-error; internal/shuttleengine/engine.go:22-35). The rows card 1 leaves, done and died, plus one timeout row if the hook's non-done path needs a second outcome."
  - id: F11
    severity: LOW
    class: design
    origin: "lens:guard-reach"
    location: "_lym/plan/13-board-promote-raddle.md:35"
    summary: "checkDiscussedPromotion runs only in boardCriticalSection, and the Bolt replayer applies another machine's entry changes through validateWrite alone, so a promotion replayed from a machine without the rule lands unjudged with no stated bound"
    fix: "In card 13's Intent, add a Bound sentence: the Bolt replayer adds and changes entries through `validateWrite` alone, so a discussed note promoted with another recipe on a machine running an older binary lands on origin unjudged. Batten's start guard (card 24) meets such an entry only when its recipe is `raddle`; any other recipe runs it from its stored record (D3)."
  - id: F12
    severity: LOW
    class: consistency
    origin: "lens:affected-set"
    location: "_lym/plan/27-raddle-docs.md:5"
    summary: "contracts/orchrole/orch-role.md lists the recipes batten drives as tapestry, motif, darn or sampler, which card 23 makes stale"
    fix: "In card 27, add `contracts/orchrole/orch-role.md` under **Prosa:**. The Intent names `raddle` in the list at orch-role.md:42 (the batten run drives the task's run as the board entry's `recipe` says). Checked with lym loom validate-plan --overlay: no new blocking finding."
  - id: F13
    severity: LOW
    class: consistency
    origin: "lens:repo-invariants"
    location: "_lym/plan/14-raddle-store-slug-rule.md:24"
    summary: "The slugrule.go file header says the rule applies the pair slug rule through a seam alone, which card 14's raddle store refusal makes false"
    fix: "In card 14's Intent, add a sentence that the `slugrule.go` file header (internal/boardengine/slugrule.go:1) names the raddle store refusal beside the pair slug rule. Leave the targets as they are: listing the file beside its members trips redundant-file-target."
  - id: F14
    severity: NIT
    class: consistency
    origin: "lens:repo-invariants"
    location: "_lym/plan/02-codex-usage-reader.md:26"
    summary: "The rollout.go file header lists interruption and context size as what the file answers, and card 2 adds the session usage read there without naming the header"
    fix: "In card 2's Intent, add that the `rollout.go` file header (internal/shuttleengine/codexengine/rollout.go:1-2) names the session usage reading beside interruption and context size."
---

### [BLOCKING] Card 5 misses webstercli's runner

**Location:** `_lym/plan/05-usage-wiring.md:29`
**Issue:** D12 records every agent session a run spawns. In a tapestry run, Webster's Master runs `lym webster recover-batch`, `fix-verify` and `fix-plan` as separate processes. Those verbs start recovery agents, verify fixers and plan fixers through webstercli's own hub runner (`internal/webstercli/wiring.go:205`, wired through `setRunner` at 403-406). Card 5 wires loom, the stop watchdog, gatecli and batten, but not that runner. Its Intent claims Webster's sessions are covered through the master's transcript. These are separate sessions, not forks of the master, so they write no usage file. D13's tapestry and darn cells then undercount.

### [BLOCKING] The seam fixtures are untargeted

**Location:** `_lym/plan/23-raddle-recipe.md:20`
**Issue:** `shedrecipe.Env` gains `RaddleWrite` and `RaddleFile` (card 23). `RecordWriteDeps` gains `ReadStored` (card 18), `pawlengine.Deps` and `Paths` gain `HandOff` and `HandOffMarker` (card 25), and `landingshed.Deps` gains `RecordLandedSize` (card 6). Four things must move with them: the `//lym:seam` markers on every test that reaches `envkit.NilSeams`, `envkit.FullEnv`'s field-by-field fill (envkit.go:486-490 fills `RecordWrite` per field), `envkit`'s `nilLegal`, and battencli's `intentionallyNil`. The cards list the tests under Uses only and name none of the fixtures, so each card fails its own gate. PATTERN-test-speed's background refuses a test reaching `envkit.NilSeams` whose markers miss a struct of the `Env` set.

### [BLOCKING] Card 21's stencil lacks the directive markers

**Location:** `_lym/plan/21-raddle-write-producer.md:31`
**Issue:** Card 21 registers the `raddle` role in `roleOpeningStencils`. `TestStencils_OpeningStencilsRenderParentDirective` and `TestStencils_OpeningStencilsRenderEditDirective` (contracts/stencils/parentdirective_test.go:110-131) fail for any opening stencil without both markers. The stencil card 21 specifies names neither, and `RaddleTable`'s value list fills neither. This breaks PATTERN-parent-directive.

### [MEDIUM] Step 3's marker can let a second filing through

**Location:** `_lym/plan/16-board-raddle-writes.md:31`
**Issue:** `FileRaddle` and `StoreDone` treat step 3 as done only when the store holds the run entry's `created` and the approved hash. A goto into Raddle-Write after a halt past step 3 changes the approved hash. So does a fresh start after a cancel, which card 24 passes for an entry with its own `created`. Either way the new hash files a second set of parts and overwrites the store directory, which drops the first filing's slugs from the no-reuse rule. D9 and D2 set this marker and this pass, so the parent rules.

### [MEDIUM] The arbiter misdescribes a raddle run

**Location:** `_lym/plan/23-raddle-recipe.md:48`
**Issue:** `arbiterRecipeDescription` (internal/loomcli/arbiterprompt.go:38) describes any recipe without a Finalize row as a task's Discussion whose record is stored on the board entry. A raddle run has no Finalize row, so its arbiter prompt would misdescribe it. Card 23 handles the parallel `finishesAsSketch` key but not this one.

### [MEDIUM] Card 1 must re-sign parsedTranscript.tokens

**Location:** `_lym/plan/01-shuttle-usage-split.md:15`
**Issue:** `parsedTranscript.tokens` (internal/shuttleengine/claudeengine/usage.go:499) returns only `fresh` and `cacheRead`. The four-way split card 1 promises therefore needs that function's results changed, yet card 1 lists it under Uses. Its Intent's "the same per-transcript totals it sums today" is false.

### [MEDIUM] No tier0 seconds estimates

**Location:** `_lym/plan/01-shuttle-usage-split.md:25`
**Issue:** The hub's tiers carry a 60-second plan tier0 budget, and the plan-writer stencil (loom-block-plan-cards.md:84) asks each card that creates or widens a tier0 test to state the seconds it adds. No card does. The plan adds or widens tier0 tests in nearly every card, so whether it stays within the budget is unknown.

### [MEDIUM] The filing level departs from the pair-parent Constraint

**Location:** `_lym/plan/16-board-raddle-writes.md:30`
**Issue:** The Constraint says filed entries take the Sketch's parent level through hubgeom's one parent read. The overview's `filing-level` decision copies the Sketch's `project` field instead, and argues that `hubgeom.ParentOf` would skip a grouping project. The argument is sound, but no Added after Discussion entry records the change, so the Constraint as written is not carried.

### [LOW] Card 4 defers a fact to the implementer

**Location:** `_lym/plan/04-usage-record-writer.md:76`
**Issue:** Card 4 tells the implementer to grep the teardown lock's takers and fall back to the old line on what it finds, a research step carried into a card. The search answers it: only the two pair pushes take the lock shared, so the prescribed line stands.

### [LOW] Card 3 names a stuck outcome shuttle does not have

**Location:** `_lym/plan/03-shuttle-session-end-hook.md:30`
**Issue:** Shuttle's outcomes are done, died, timeout and api-error (engine.go:22-35), and `TestRun_Finalize_ReportsUsageAndTimes` has rows for a done run, a died run and an engine without the capability. A "stuck row" names neither an outcome nor a row.

### [LOW] No bound for the replay path of the promotion rule

**Location:** `_lym/plan/13-board-promote-raddle.md:35`
**Issue:** `checkDiscussedPromotion` runs only under `boardCriticalSection`. Card 14 already states that the Bolt replayer applies entries through `validateWrite` alone, and card 13 states no bound for the same path.

### [LOW] The orch role's recipe list goes stale

**Location:** `_lym/plan/27-raddle-docs.md:5`
**Issue:** `contracts/orchrole/orch-role.md:42` names tapestry, motif, darn or sampler as what the batten run drives. After card 23, raddle is one of them.

### [LOW] The slugrule.go header goes stale

**Location:** `_lym/plan/14-raddle-store-slug-rule.md:24`
**Issue:** The file header describes the rule as the pair slug rule through a seam. Card 14 adds the raddle store refusal and targets only the members.

### [NIT] The rollout.go header goes stale

**Location:** `_lym/plan/02-codex-usage-reader.md:26`
**Issue:** The `rollout.go` header lists interruption and context size, and card 2 adds the session usage read to the same file.

## Rejected

- guard-reach finding 2 (card 14's exemption for the run's own Sketch is unreachable): D10 requires the exemption verbatim. It is also reachable: after a cancel, an operator write can make the run's entry a note again, and a later `lym board promote --recipe raddle` makes that slug anew with the same `created` (internal/boardengine/slugrule.go:30 counts a note made a task as a made slug).
