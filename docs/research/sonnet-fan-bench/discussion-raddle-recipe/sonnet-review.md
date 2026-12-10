---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:interactions
    location: _lym/discussion/decision-record.md:106
    summary: "D9 skips each step whose result exists, so after a D8 return and a new approval the rerun keeps the old stored proposal and the old part records and files them onto the revised split"
    fix: "In D9, key the skip of steps 1 and 2 on the approved proposal's hash (store the hash beside the stored proposal and the part records; a step whose stored hash differs from the current approval's is redone, and part records of slugs the new proposal no longer files are removed). Rewrite the D9 acceptance criterion 'repeats none' to 'repeats none for the same approval, and redoes steps 1 and 2 after a D8 return with a new approval', and add a D8 criterion: after a return and a revised approval, the store, the part records and the filed entries all match the revised proposal."
  - id: F2
    severity: MEDIUM
    class: design
    origin: lens:walkthrough
    location: _lym/discussion/decision-record.md:93
    summary: "D8's Stuck return starts a new Raddle-Write session while the previous session's output file (proposal or approval record) is still on disk; shuttle refuses a spec whose output file exists, and a kept approval would end the new session at once"
    fix: "In D8, state what the return does before the new session: the approval record is archived (moved out of the session's output path) so a new approval is required, and the proposal file is moved to an input path the new session reads and revises; name the output file the new session ends on in each mode. Add to the D8 acceptance criterion: after a return the new session starts, is not ended by the old approval, and filing needs a new approval. Evidence: internal/shuttleengine/spec.go:196-202 refuses existing output files; done is file existence."
  - id: F3
    severity: MEDIUM
    class: design
    origin: lens:existing-paths
    location: _lym/discussion/decision-record.md:33
    summary: "D2's promoted entry and D9's filed tasks are said to be released in one write, but the board's draft rule makes every new or promoted task draft after the mutation"
    fix: "In D2 and D9 step 3, state the release as a second write that sets status null on each filed or promoted task (as fronttask's Release does with SetStatus(slug, nil)), name what D9's crash-retry does when it finds the entries filed but still draft, and change the D2 acceptance criterion from 'a released task ... in one write' to name the two writes. Evidence: internal/boardengine/doc.go:272-273."
  - id: F4
    severity: MEDIUM
    class: design
    origin: lens:walkthrough
    location: _lym/discussion/decision-record.md:112
    summary: "D9 step 2 stores part records before step 3 creates the entries, but StoreDecisionRecord refuses an absent entry and is the only writer of the discussed flag, so released parts can start with no stored record"
    fix: "In D9, make step 2 prepare each part record's content only, and have step 3's one boardengine write create each entry with its discussed flag and its decision-<slug>.md file together, before the release write of F3; state that a part is released only after its record is stored. Evidence: internal/boardengine/decision.go:38-60."
  - id: F5
    severity: MEDIUM
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md:114
    summary: "D9 step 3 names no marker for 'already done', so a crash retry that reruns D8's re-check first fails on its own just-filed slugs and returns to Raddle-Write, filing the parts twice"
    fix: "In D9 step 3, name the done marker (the row's state records the board write, or every filed slug exists and the Sketch entry is done) and state that the skip check runs before D8's re-check."
  - id: F6
    severity: MEDIUM
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md:90
    summary: "D7 reads raddle_auto_approve live, so a worktree-layer flip between approval and Raddle-File skips the hash match and files an unapproved edit; the bound states nothing about when the mode is read"
    fix: "In D7, record the mode in the run's state when Raddle-Write first starts, and state that Raddle-File, the verbs and every D8 return read that record, never the live key; add to D7's Bound that a key change mid-run has no effect on the run. Add a D7 acceptance criterion: a key flipped on after an approval does not let Raddle-File file a proposal whose hash differs from the approval."
  - id: F7
    severity: MEDIUM
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md:98
    summary: "D8 judges 'created after that point' and changes by Created and revised dates, but a promote keeps a note's dates, so a note promoted after the check passes the re-check unseen"
    fix: "In D8, take a snapshot of the board's task and project slugs, kinds and module labels at each passing check (stored with the proposal), and fail the re-check on any task or project not in that snapshot or not in board_checked that carries a Sketch module label, and on a weighed entry whose kind changed. Evidence: internal/boardengine/dates.go:20-24 (a promote keeps the note's dates)."
  - id: F8
    severity: MEDIUM
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md:104
    summary: "D8 treats an entry gone from the board as landed and drops depends_on on it, but removal and rename are not landing, and the record states no bound for what this relaxed guard and the done pass let through"
    fix: "In D8, count only an entry that was done at the last passing check, or is now done, as landed; a weighed entry gone without that evidence fails the re-check and is named. Add to D8 a Bound sentence stating what the done or landed pass lets through (code landed after the proposal was written, which each part's own Plan reads afresh) and what it refuses. Evidence: internal/boardengine/runlock.go:170-183 already tells removed done entries apart."
  - id: F9
    severity: MEDIUM
    class: consistency
    origin: lens:interactions
    location: _lym/discussion/decision-record.md:64
    summary: "D6's check that depends_on names only parts or entries on the board runs at raddle-approve and refuses a weighed dependency that landed and was pruned, which D8 says passes and is dropped"
    fix: "In D6's depends_on bullet, admit an entry that D8 counts as landed, and state that D8 drops it at filing."
  - id: F10
    severity: MEDIUM
    class: consistency
    origin: lens:interactions
    location: _lym/discussion/decision-record.md:78
    summary: "With auto-approve on, no raddle-propose runs, so no cold proposal exists, yet D9 step 1 stores it and D14 compares approved against cold"
    fix: "In D7's On bullet, name the cold proposal in auto mode (the first gate-passing proposal of the run, stored once), or state that D9 and D14 record and report its absence; extend the D7 key-on acceptance criterion to match."
  - id: F11
    severity: MEDIUM
    class: design
    origin: lens:walkthrough
    location: _lym/discussion/decision-record.md:145
    summary: "D13 reads the usage records of landed runs but names no source once the pair is torn down and its weft branch archived, names no commit of the session files, and leaves record-only runs (no Finalize, no diff size) undefined"
    fix: "In D12, state which writer commits each session file under _lym/usage/ (batten's run commit pathspec in internal/battencli/commitstatus.go:81-97 is a closed list without it). In D13, name the source it reads after teardown (the archived weft refs, as internal/reportengine/archivedrecords.go reads, or a copy taken at Land) and state how a recipe with no Finalize row is reported (fixed cost only, or excluded). Add the D13 acceptance criterion's case for a torn-down run and a record-only run."
  - id: F12
    severity: MEDIUM
    class: design
    origin: handler
    location: _lym/discussion/decision-record.md:183
    summary: "The Codex cache-write Open risk defers a provider fact the repository already pins: the rollout token_count carries input_tokens, cached_input_tokens, output_tokens and total_tokens, with cached input inside input_tokens; and D12 never says the Codex engine, which has no UsageReader today, gains one"
    fix: "Drop the third Open risks line. Add a Constraints fact: a Codex rollout token_count event carries input_tokens, cached_input_tokens, output_tokens and total_tokens and no cache-write count, and total_tokens equals input_tokens plus output_tokens, so cached_input_tokens is part of input_tokens (internal/shuttleengine/codexengine/rollout_test.go:23 and :109, this tree). In D12, state that the Codex engine gains a UsageReader reading the session's last total_token_usage, recording input as input_tokens minus cached_input_tokens, cache-read as cached_input_tokens, output as output_tokens, and cache-write as zero. Unverified: that total_token_usage is cumulative per session and that OpenAI bills no cache write; the writer researches both from the Codex source or OpenAI's prompt-caching docs at the version lym drives and records the source."
  - id: F13
    severity: MEDIUM
    class: consistency
    origin: handler
    location: _lym/discussion/decision-record.md:212
    summary: "The PATTERN-run-usage-record text says one file per session and cost reports read only those, but D12 also has Seed and Finalize write run-level records under _lym/usage and the Notes have D13 take active hours from reportengine's timing"
    fix: "Reword the PATTERN-run-usage-record bullet so it matches D12 and D13, within the PATTERN rule-text cap, e.g. 'Recording a run's agent tokens and cost inputs: only shed's one usage writer, one file per session plus one run file under a run's _lym/usage; cost reports read tokens only from those.' Alternatively, move the recipe, profile and diff-size record out of _lym/usage in D12."
  - id: F14
    severity: LOW
    class: consistency
    origin: lens:interactions
    location: _lym/discussion/decision-record.md:137
    summary: "D12's 'its forks included, as one JSON file per session id' is ambiguous against the support log's reason that forks would need a lock, which reads as forks writing files of their own and would double-count fork tokens the Claude reader already sums into the parent"
    fix: "In D12, state that a fork's tokens are counted only inside its parent session's file and that a fork writes no usage file of its own; reword the support log's rejected alternative to name gate fixers and other concurrent sessions, not forks."
  - id: F15
    severity: LOW
    class: design
    origin: lens:interactions
    location: _lym/discussion/decision-record.md:90
    summary: "D7 says Raddle-File files only a proposal whose hash matches the approval but states no outcome on a mismatch"
    fix: "In D7, state the mismatch outcome: Stuck back to Raddle-Write counted against D8's 2 returns, naming the edit, or a halt for the parent; make the D7 acceptance criterion name that outcome."
  - id: F16
    severity: LOW
    class: design
    origin: lens:walkthrough
    location: _lym/discussion/decision-record.md:84
    summary: "raddle-propose posts the waiting notice only on the first passing call per run, so after a D8 return the parent gets no notice that a revised proposal waits for approval"
    fix: "In D7's Off bullet, post the waiting notice on the first passing raddle-propose of each Raddle-Write session, keeping the cold proposal stored once per run; update the D7 acceptance criterion's 'first pass only' to match."
  - id: F17
    severity: LOW
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md:36
    summary: "D2's Bound 'only a raddle run turns a Sketch into tasks' breaks in two writes: promote with recipe raddle, then an upsert that drops the sketch label and sets another recipe"
    fix: "In D2, refuse a write that changes the recipe of a task carrying the sketch label unless it also clears the stored record and discussed flag, or narrow the Bound to the single write the rule refuses."
  - id: F18
    severity: LOW
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md:125
    summary: "D6 checks a new slug is free only on the board, so a slug filed and pruned once can be filed again, and lym board raddle and D14 then match two proposals"
    fix: "In D6, also require a new slug to be absent from every proposal in the raddle store, or state in D10 which proposal a lookup by a filed slug returns."
  - id: F19
    severity: LOW
    class: design
    origin: lens:bound-breaker
    location: _lym/discussion/decision-record.md:131
    summary: "D11's sent-marker lives in one pawl run's state, so a later pawl run on the same project mails again, and the record does not say the marker is set only when NotifyOrchAt reports posted"
    fix: "In D11, set the marker only when NotifyOrchAt returns posted true (internal/orchcli/notify.go:68), and either keep it where a later pawl run reads it (the raddle store entry for the project) or narrow the claim to a re-invoked BeamUp."
  - id: F20
    severity: LOW
    class: consistency
    origin: handler
    location: _lym/discussion/decision-record.md:181
    summary: "The first Open risks line carries a stencil requirement (the agent says so in its cost lines on too few runs) that D4 and its Review criterion do not hold"
    fix: "Add to D4 that the stencil has the agent state a 'too few runs' cell in its cost lines instead of a guessed figure, extend the D4 Review criterion to check it, and cut that clause from the Open risks line, keeping only the risk."
  - id: F21
    severity: LOW
    class: consistency
    origin: handler
    location: _lym/discussion/decision-record.md:123
    summary: "D9's Bound rests on the run lock admitting a status change, on later status writes skipping a done entry and on OpenHub carrying no strand name, but no Constraints fact cites the code that shows them"
    fix: "Add one Constraints fact: the run lock compares no Status (internal/boardengine/runlock.go scopeChanged), SetRunStatus and MakeSketch write nothing on a done entry (internal/boardengine/board.go, internal/boardengine/sketch.go), teardown's claim keeps an entry with no run status (internal/pairteardown/claim.go settleClaim), and OpenHub sets no StrandName (internal/boardengine/config.go), which D9 rests on."
---

The round judged the discussion pair against the rubric.
`lym board get raddle-recipe` returns `task: null` on this hub, so the board entry could not be read; the review holds the record to the rubric and the code in this tree.
Every D-id is named by an acceptance criterion, and the attack-surface bounds of D2, D7 and D9 are stated, though several fail under the paths below.

### [BLOCKING] D9's skip-if-present makes a D8 return file stale records

**Location:** `_lym/discussion/decision-record.md:106`
**Issue:** D8's re-check runs inside step 3, after step 1 stored the approved proposal and step 2 wrote the part records.
After a return and a new approval, D9 skips steps 1 and 2 because their results exist, so the store keeps the old proposal and the filed entries get the old split's records.
That corrupts the part records the filed runs build from, and D10, D11 and D14 read the wrong proposal.
The D9 criterion "repeats none" pins the wrong behaviour.

### [MEDIUM] D8's return meets the previous session's output files

**Location:** `_lym/discussion/decision-record.md:93`
**Issue:** Shuttle refuses a spec whose output file already exists (`internal/shuttleengine/spec.go:196-202`), and done is file existence.
After a return the proposal file or the approval record is still on disk, so the new session fails to spawn, or a kept approval ends it at once.
The interactions, walkthrough and bound-breaker lenses each found this.

### [MEDIUM] Filed and promoted tasks cannot be released in the creating write

**Location:** `_lym/discussion/decision-record.md:33`
**Issue:** The board's draft rule sets `draft` on every new or promoted task after the mutation (`internal/boardengine/doc.go:272-273`), so "released" in one write is impossible as stated.

### [MEDIUM] Part records are stored before their entries exist

**Location:** `_lym/discussion/decision-record.md:112`
**Issue:** `StoreDecisionRecord` refuses an absent entry and is the one writer of the `discussed` flag (`internal/boardengine/decision.go:38-60`).
D9 step 2 precedes step 3's filing, and a released part with no stored record builds from its body, which defeats D3.

### [MEDIUM] Step 3's crash retry has no done marker ahead of the re-check

**Location:** `_lym/discussion/decision-record.md:114`
**Issue:** A retry that reruns D8's re-check before it sees its own write fails "every new slug is still free" on its own slugs, returns, and files the parts twice.

### [MEDIUM] The approval mode is read live

**Location:** `_lym/discussion/decision-record.md:90`
**Issue:** `loom` is not a hub-wide module, so its worktree layer can change mid-run, and Raddle-File's hash match applies only "when the key is off".
The handler and the bound-breaker lens found this independently.

### [MEDIUM] D8's "created after that point" misses promoted notes

**Location:** `_lym/discussion/decision-record.md:98`
**Issue:** A promote keeps the note's Created and revised dates (`internal/boardengine/dates.go:20-24`), so neither D8 bullet sees a note promoted after the check.

### [MEDIUM] D8's landed rule is false for removed or renamed entries, and states no bound

**Location:** `_lym/discussion/decision-record.md:104`
**Issue:** `lym board remove` and `lym board rename` leave an entry gone without landing, and D8 drops the dependency on it.
The reason a done entry may pass sits only in the support log, so the record gives the relaxed guard no bound.

### [MEDIUM] D6 refuses what D8 passes

**Location:** `_lym/discussion/decision-record.md:64`
**Issue:** `raddle-approve` runs D6's checks, so a pruned weighed dependency fails approval although D8 passes it.

### [MEDIUM] No cold proposal in auto mode

**Location:** `_lym/discussion/decision-record.md:78`
**Issue:** D9 step 1 and D14 assume a cold proposal that only key-off `raddle-propose` stores.

### [MEDIUM] Usage records have no committer, no post-teardown source, and no rule for record-only runs

**Location:** `_lym/discussion/decision-record.md:145`
**Issue:** Batten's commit pathspec does not hold `_lym/usage/`, and D13 never names where it reads a torn-down run's files.
Motif and raddle runs write no diff size, so their cells are undefined.

### [MEDIUM] The Codex token split is a fact the tree already pins

**Location:** `_lym/discussion/decision-record.md:183`
**Issue:** The record leaves as a risk whether a Codex rollout splits cache-write from input.
The repository's own fixture (`internal/shuttleengine/codexengine/rollout_test.go:23`, `:109`) shows a `token_count` with `input_tokens`, `cached_input_tokens`, `output_tokens` and `total_tokens`, and a total of input plus output, so cached input sits inside `input_tokens`.
Without that recorded, an implementer can add cached input to `input_tokens` and double-count it, which would push cost up, not down as the risk says.
`codexengine` implements no `UsageReader` today, and D12 does not say it gains one.
This is the rubric's deferred research question and unpinned tool fact, and it answers the round's first focus question.

### [MEDIUM] The PATTERN-run-usage-record text disagrees with D12 and D13

**Location:** `_lym/discussion/decision-record.md:212`
**Issue:** The PATTERN bullet says "one file per session" and "cost reports read only those".
D12 also writes run-level Seed and Finalize records into `_lym/usage/`, and the Notes have D13's hours come from `reportengine`'s timing.

### [LOW] Fork tokens: one file or two

**Location:** `_lym/discussion/decision-record.md:137`
**Issue:** The support log says forks would need a lock, which implies forks write files of their own.
That contradicts the Claude reader, which already sums forks into the parent's reading.

### [LOW] Hash mismatch has no stated outcome

**Location:** `_lym/discussion/decision-record.md:90`
**Issue:** D7 refuses a mismatched proposal but never says whether that returns, halts or counts against D8's returns.

### [LOW] No waiting notice after a return

**Location:** `_lym/discussion/decision-record.md:84`
**Issue:** The notice fires on the first passing call per run only, so nobody is told that a revised proposal needs approval.

### [LOW] D2's bound breaks in two operator writes

**Location:** `_lym/discussion/decision-record.md:36`
**Issue:** After a promote, the entry is a task and not a Sketch, so a later upsert that drops the label and changes the recipe passes every rule D2 states.

### [LOW] Filed slugs can repeat across the raddle store

**Location:** `_lym/discussion/decision-record.md:125`
**Issue:** D6 checks only the board, so `lym board raddle <slug>` and D14 can match two proposals.

### [LOW] D11's sent-marker is per pawl run and unconditional

**Location:** `_lym/discussion/decision-record.md:131`
**Issue:** A later pawl run on the project mails the hand-off again, and the record never says a post that found no orch strand is left unmarked.

### [LOW] An Open risks line carries a stencil requirement

**Location:** `_lym/discussion/decision-record.md:181`
**Issue:** The plan writer needs "the agent says so in its cost lines", but D4 and its Review criterion do not hold it.
The relocation test keeps the requirement and moves it into D4.

### [LOW] D9's bound rests on code facts no Constraint cites

**Location:** `_lym/discussion/decision-record.md:123`
**Issue:** The round's second focus question: both facts hold in this tree (`runlock.go` `scopeChanged` ignores Status, and `SetRunStatus` and `MakeSketch` skip a done entry).
Teardown's `settleClaim` also keeps an entry with no run status, and `OpenHub` sets no strand name.
The record states these facts without citing them.

## Rejected

- existing-paths 4 (cancel and teardown write through `SetStatus` onto the done Sketch): `settleClaim` keeps any entry whose status is not a run status (`internal/pairteardown/claim.go:36-41`), and cancel's claim clear acts only on a run status, so the done Sketch survives both.
- The rubric's task-filing bullet applied to D9 and D2: Raddle-File files the operator-approved split, not a follow-up, and `lym board promote` stays an operator verb.
  The stated bound holds, since `OpenHub` carries no strand name (`internal/boardengine/config.go:249-258`) and `checkTaskCreation` still refuses the raddle agent's own task writes (`internal/boardengine/taskguard.go:20-37`).
- The `_lym/usage/run.json` already in this worktree: no code in this tree writes it, and the installed binary is not a build of this tree, so it supports no finding.
